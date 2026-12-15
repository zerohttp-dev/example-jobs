package jobs

import (
	"context"
	"errors"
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
