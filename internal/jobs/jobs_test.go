package jobs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"go.zerohttp.dev/example-jobs/internal/store"
)

func newTestService(t *testing.T, stepDelay time.Duration) *Service {
	t.Helper()
	mr := miniredis.RunT(t)
	svc, err := New(context.Background(), Config{
		RedisAddr:     mr.Addr(),
		ChannelPrefix: "test:sse:",
		StreamKey:     "test:events",
		StreamMaxLen:  1000,
		StepDelay:     stepDelay,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func waitForStatus(t *testing.T, svc *Service, id string, want store.Status) store.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, err := svc.Get(context.Background(), id)
		if err == nil && job.Status == want {
			return job
		}
		time.Sleep(5 * time.Millisecond)
	}
	job, err := svc.Get(context.Background(), id)
	t.Fatalf("job %s did not reach %s: %+v, %v", id, want, job, err)
	return store.Job{}
}

func TestJobSucceeds(t *testing.T) {
	svc := newTestService(t, 10*time.Millisecond)

	job, err := svc.Create(context.Background(), "success", 3, 0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	done := waitForStatus(t, svc, job.ID, store.StatusSucceeded)
	if done.CurrentStep != 3 || done.StartedAt == nil || done.FinishedAt == nil {
		t.Errorf("finished job = %+v", done)
	}

	client := redis.NewClient(&redis.Options{Addr: svc.client.Options().Addr})
	t.Cleanup(func() { _ = client.Close() })
	length, err := client.XLen(context.Background(), svc.cfg.StreamKey).Result()
	if err != nil {
		t.Fatalf("XLEN: %v", err)
	}
	if length == 0 {
		t.Fatal("no events were stored in the stream")
	}

	messages, err := client.XRange(context.Background(), svc.cfg.StreamKey, "-", "+").Result()
	if err != nil {
		t.Fatalf("XRANGE: %v", err)
	}
	topic := svc.topic(job.ID)
	for _, message := range messages {
		if got := message.Values["topic"]; got != topic {
			t.Fatalf("event topic = %v, want %q", got, topic)
		}
		if _, ok := message.Values["event"]; !ok {
			t.Fatalf("event %s has no event field", message.ID)
		}
	}
}

func TestJobFailsAtStep(t *testing.T) {
	svc := newTestService(t, 5*time.Millisecond)

	job, err := svc.Create(context.Background(), "fail", 5, 2)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	done := waitForStatus(t, svc, job.ID, store.StatusFailed)
	if done.CurrentStep != 2 || !strings.Contains(done.Error, "simulated failure at step 2") {
		t.Errorf("failed job = %+v", done)
	}
}

func TestJobCancel(t *testing.T) {
	svc := newTestService(t, 100*time.Millisecond)

	job, err := svc.Create(context.Background(), "cancel", 20, 0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForStatus(t, svc, job.ID, store.StatusRunning)

	if _, err := svc.Cancel(context.Background(), job.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	done := waitForStatus(t, svc, job.ID, store.StatusCancelled)
	if !strings.Contains(done.Error, "cancelled") {
		t.Errorf("cancelled job = %+v", done)
	}

	if _, err := svc.Cancel(context.Background(), job.ID); !errors.Is(err, ErrFinished) {
		t.Errorf("Cancel finished job = %v, want ErrFinished", err)
	}
}

func TestRunStopsWhenCancelRequested(t *testing.T) {
	svc := newTestService(t, 10*time.Millisecond)

	job := store.Job{
		ID:     store.NewID(),
		Name:   "cancelled",
		Status: store.StatusQueued,
		Steps:  3,
	}
	if err := svc.store.CreateJob(context.Background(), job); err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if err := svc.store.RequestCancel(context.Background(), job.ID); err != nil {
		t.Fatalf("RequestCancel: %v", err)
	}

	svc.wg.Add(1)
	svc.run(job, 0)

	done, err := svc.Get(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if done.Status != store.StatusCancelled {
		t.Fatalf("status = %s, want cancelled", done.Status)
	}
	if !strings.Contains(done.Error, "cancelled") {
		t.Errorf("cancelled job = %+v", done)
	}
}

func TestCloseStopsRunningJob(t *testing.T) {
	mr := miniredis.RunT(t)
	svc, err := New(context.Background(), Config{
		RedisAddr:     mr.Addr(),
		ChannelPrefix: "close:sse:",
		StreamKey:     "close:events",
		StreamMaxLen:  1000,
		StepDelay:     time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	job, err := svc.Create(context.Background(), "close", 5, 0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForStatus(t, svc, job.ID, store.StatusRunning)

	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Close must wait for the worker to persist the terminal state.
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	raw, err := client.Get(context.Background(), "jobs:job:"+job.ID).Bytes()
	if err != nil {
		t.Fatalf("Get job after Close: %v", err)
	}
	if !strings.Contains(string(raw), `"failed"`) || !strings.Contains(string(raw), "worker stopped") {
		t.Fatalf("job after Close = %s", raw)
	}
}

func TestPing(t *testing.T) {
	svc := newTestService(t, 0)
	if err := svc.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}

func TestList(t *testing.T) {
	svc := newTestService(t, 0)

	job, err := svc.Create(context.Background(), "listed", 1, 0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	found := false
	list, err := svc.List(context.Background(), 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, listed := range list {
		if listed.ID == job.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("job %s not found in list %+v", job.ID, list)
	}
}

func TestReport(t *testing.T) {
	var got error
	svc := &Service{cfg: Config{OnError: func(err error) { got = err }}}

	svc.report(nil)
	if got != nil {
		t.Fatalf("report(nil) called OnError with %v", got)
	}

	boom := errors.New("redis unavailable")
	svc.report(boom)
	if !errors.Is(got, boom) {
		t.Fatalf("OnError got %v, want %v", got, boom)
	}
}

func TestNewFailsWhenRedisIsUnavailable(t *testing.T) {
	mr := miniredis.RunT(t)
	addr := mr.Addr()
	mr.Close()

	_, err := New(context.Background(), Config{RedisAddr: addr})
	if err == nil {
		t.Fatal("New succeeded with Redis stopped")
	}
}

func TestStreamMissingJob(t *testing.T) {
	svc := newTestService(t, 0)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs/job_missing/events", nil)
	err := svc.Stream(httptest.NewRecorder(), req, "job_missing")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Stream error = %v, want ErrNotFound", err)
	}
}

func TestEmitReportsMarshalError(t *testing.T) {
	var got error
	svc := &Service{cfg: Config{OnError: func(err error) { got = err }}}

	svc.emit("job_1", "log", make(chan int))
	if got == nil {
		t.Fatal("emit did not report the marshal failure")
	}
}

func TestServiceStoreErrors(t *testing.T) {
	boom := errors.New("redis unavailable")
	ctx := context.Background()

	t.Run("create", func(t *testing.T) {
		svc := &Service{store: failingStore{createErr: boom}, ctx: ctx}
		if _, err := svc.Create(ctx, "job", 1, 0); !errors.Is(err, boom) {
			t.Fatalf("Create error = %v, want %v", err, boom)
		}
	})

	t.Run("cancel lookup", func(t *testing.T) {
		svc := &Service{store: failingStore{jobErr: boom}, ctx: ctx}
		if _, err := svc.Cancel(ctx, "job_1"); !errors.Is(err, boom) {
			t.Fatalf("Cancel error = %v, want %v", err, boom)
		}
	})

	t.Run("cancel request", func(t *testing.T) {
		svc := &Service{store: failingStore{requestCancelErr: boom}, ctx: ctx}
		if _, err := svc.Cancel(ctx, "job_1"); !errors.Is(err, boom) {
			t.Fatalf("Cancel error = %v, want %v", err, boom)
		}
	})

	t.Run("save", func(t *testing.T) {
		var got error
		svc := &Service{
			store: failingStore{saveErr: boom},
			ctx:   ctx,
			cfg:   Config{OnError: func(err error) { got = err }},
		}
		svc.save(&store.Job{ID: "job_1"})
		if !errors.Is(got, boom) {
			t.Fatalf("OnError got %v, want %v", got, boom)
		}
	})

	t.Run("wait", func(t *testing.T) {
		reported := 0
		svc := &Service{
			store: failingStore{cancelCheckErr: boom},
			ctx:   ctx,
			cfg:   Config{OnError: func(error) { reported++ }},
		}
		if !svc.wait("job_1", 0) {
			t.Fatal("wait returned false for a zero duration")
		}
		if reported != 1 {
			t.Fatalf("wait reported %d errors, want 1", reported)
		}
	})

	t.Run("finish", func(t *testing.T) {
		svc := newTestService(t, 0)
		var got []error
		svc.cfg.OnError = func(err error) { got = append(got, err) }
		svc.store = failingStore{saveErr: boom, clearErr: boom}

		job := store.Job{ID: store.NewID(), Status: store.StatusRunning}
		svc.finish(&job, store.StatusFailed, "failed")
		if len(got) != 2 {
			t.Fatalf("finish reported %d errors, want 2: %v", len(got), got)
		}
		for _, err := range got {
			if !errors.Is(err, boom) {
				t.Fatalf("reported error = %v, want %v", err, boom)
			}
		}
	})
}

// failingStore implements store.Store with configurable failures.
type failingStore struct {
	createErr        error
	saveErr          error
	jobErr           error
	listErr          error
	requestCancelErr error
	cancelCheckErr   error
	clearErr         error
	pingErr          error
}

func (f failingStore) Ping(context.Context) error { return f.pingErr }

func (f failingStore) CreateJob(context.Context, store.Job) error { return f.createErr }

func (f failingStore) SaveJob(context.Context, store.Job) error { return f.saveErr }

func (f failingStore) JobByID(context.Context, string) (store.Job, error) {
	return store.Job{}, f.jobErr
}

func (f failingStore) ListJobs(context.Context, int) ([]store.Job, error) {
	return nil, f.listErr
}

func (f failingStore) RequestCancel(context.Context, string) error { return f.requestCancelErr }

func (f failingStore) CancelRequested(context.Context, string) (bool, error) {
	return false, f.cancelCheckErr
}

func (f failingStore) ClearCancel(context.Context, string) error { return f.clearErr }
