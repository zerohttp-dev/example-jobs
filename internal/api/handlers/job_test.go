package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	zh "go.zerohttp.dev/zerohttp/v2"

	jobservice "go.zerohttp.dev/example-jobs/internal/jobs"
	"go.zerohttp.dev/example-jobs/internal/models"
	"go.zerohttp.dev/example-jobs/internal/store"
)

func TestJobHandlerList(t *testing.T) {
	fake := &fakeJobs{
		listFn: func(_ context.Context, limit int) ([]store.Job, error) {
			if limit != 2 {
				t.Errorf("List limit = %d, want 2", limit)
			}
			return []store.Job{
				{ID: "job_1", Name: "one", Status: store.StatusRunning, Steps: 3},
				{ID: "job_2", Name: "two", Status: store.StatusQueued, Steps: 5},
			}, nil
		},
	}
	h := NewJobHandler(fake)
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs", nil)
	w := httptest.NewRecorder()

	limit := 2
	resp, err := h.List(w, r, &models.JobsListRequest{Limit: &limit})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(resp.Jobs) != 2 {
		t.Fatalf("List returned %d jobs, want 2", len(resp.Jobs))
	}
	if resp.Jobs[0].ID != "job_1" || resp.Jobs[0].Status != string(store.StatusRunning) {
		t.Fatalf("List first job = %+v, want job_1 running", resp.Jobs[0])
	}
}

func TestJobHandlerListDefaultLimit(t *testing.T) {
	fake := &fakeJobs{
		listFn: func(_ context.Context, limit int) ([]store.Job, error) {
			if limit != 0 {
				t.Errorf("List limit = %d, want 0 for an absent parameter", limit)
			}
			return nil, nil
		},
	}
	h := NewJobHandler(fake)

	resp, err := h.List(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs", nil), &models.JobsListRequest{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(resp.Jobs) != 0 {
		t.Fatalf("List returned %d jobs, want 0", len(resp.Jobs))
	}
}

func TestJobHandlerCreateDefaults(t *testing.T) {
	var gotName string
	var gotSteps, gotFailAt int
	fake := &fakeJobs{
		createFn: func(_ context.Context, name string, steps, failAt int) (store.Job, error) {
			gotName, gotSteps, gotFailAt = name, steps, failAt
			return store.Job{ID: "job_1", Name: name, Status: store.StatusQueued, Steps: steps}, nil
		},
	}
	h := NewJobHandler(fake)

	resp, err := h.Create(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs", nil),
		&models.JobCreateRequest{Name: "build"},
	)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if resp.ID != "job_1" || resp.Name != "build" {
		t.Fatalf("Create = %+v, want job_1/build", resp)
	}
	if gotName != "build" || gotSteps != 5 || gotFailAt != 0 {
		t.Fatalf("Create args = %q/%d/%d, want build/5/0", gotName, gotSteps, gotFailAt)
	}
}

func TestJobHandlerCreateExplicitSteps(t *testing.T) {
	fake := &fakeJobs{
		createFn: func(_ context.Context, name string, steps, failAt int) (store.Job, error) {
			if steps != 2 || failAt != 1 {
				t.Errorf("Create args = %d/%d, want 2/1", steps, failAt)
			}
			return store.Job{ID: "job_1", Name: name, Status: store.StatusQueued, Steps: steps}, nil
		},
	}
	h := NewJobHandler(fake)

	steps, failAt := 2, 1
	if _, err := h.Create(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs", nil),
		&models.JobCreateRequest{Name: "build", Steps: &steps, FailAt: &failAt},
	); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

func TestJobHandlerCreateRejectsFailAtPastSteps(t *testing.T) {
	fake := &fakeJobs{
		createFn: func(context.Context, string, int, int) (store.Job, error) {
			t.Fatal("Create called for an invalid fail_at")
			return store.Job{}, nil
		},
	}
	h := NewJobHandler(fake)

	steps, failAt := 2, 3
	_, err := h.Create(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs", nil),
		&models.JobCreateRequest{Name: "build", Steps: &steps, FailAt: &failAt},
	)
	assertProblem(t, err, http.StatusBadRequest)
}

func TestJobHandlerCreateStoreFailure(t *testing.T) {
	boom := errors.New("redis unavailable")
	h := NewJobHandler(&fakeJobs{
		createFn: func(context.Context, string, int, int) (store.Job, error) {
			return store.Job{}, boom
		},
	})

	_, err := h.Create(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs", nil),
		&models.JobCreateRequest{Name: "build"},
	)
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want %v", err, boom)
	}
}

func TestJobHandlerGet(t *testing.T) {
	h := NewJobHandler(&fakeJobs{
		getFn: func(_ context.Context, id string) (store.Job, error) {
			if id != "job_1" {
				t.Errorf("Get id = %q, want job_1", id)
			}
			return store.Job{ID: id, Name: "build", Status: store.StatusSucceeded, Steps: 3, CurrentStep: 3}, nil
		},
	})

	resp, err := h.Get(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs/job_1", nil),
		&models.JobPathRequest{ID: "job_1"},
	)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if resp.ID != "job_1" || resp.Status != string(store.StatusSucceeded) {
		t.Fatalf("Get = %+v, want job_1 succeeded", resp)
	}
}

func TestJobHandlerErrors(t *testing.T) {
	boom := errors.New("redis unavailable")

	tests := []struct {
		name      string
		fake      *fakeJobs
		call      func(*JobHandler) error
		wantErrIs error
		want      int
	}{
		{
			name: "get not found",
			fake: &fakeJobs{
				getFn: func(context.Context, string) (store.Job, error) { return store.Job{}, store.ErrNotFound },
			},
			call: func(h *JobHandler) error {
				_, err := h.Get(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs/job_1", nil), &models.JobPathRequest{ID: "job_1"})
				return err
			},
			want: http.StatusNotFound,
		},
		{
			name: "get store failure",
			fake: &fakeJobs{
				getFn: func(context.Context, string) (store.Job, error) { return store.Job{}, boom },
			},
			call: func(h *JobHandler) error {
				_, err := h.Get(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs/job_1", nil), &models.JobPathRequest{ID: "job_1"})
				return err
			},
			wantErrIs: boom,
		},
		{
			name: "list store failure",
			fake: &fakeJobs{
				listFn: func(context.Context, int) ([]store.Job, error) { return nil, boom },
			},
			call: func(h *JobHandler) error {
				_, err := h.List(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs", nil), &models.JobsListRequest{})
				return err
			},
			wantErrIs: boom,
		},
		{
			name: "cancel not found",
			fake: &fakeJobs{
				cancelFn: func(context.Context, string) (store.Job, error) { return store.Job{}, store.ErrNotFound },
			},
			call: func(h *JobHandler) error {
				_, err := h.Cancel(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs/job_1/cancel", nil), &models.JobPathRequest{ID: "job_1"})
				return err
			},
			want: http.StatusNotFound,
		},
		{
			name: "cancel finished",
			fake: &fakeJobs{
				cancelFn: func(context.Context, string) (store.Job, error) { return store.Job{}, jobservice.ErrFinished },
			},
			call: func(h *JobHandler) error {
				_, err := h.Cancel(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs/job_1/cancel", nil), &models.JobPathRequest{ID: "job_1"})
				return err
			},
			want: http.StatusConflict,
		},
		{
			name: "cancel store failure",
			fake: &fakeJobs{
				cancelFn: func(context.Context, string) (store.Job, error) { return store.Job{}, boom },
			},
			call: func(h *JobHandler) error {
				_, err := h.Cancel(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs/job_1/cancel", nil), &models.JobPathRequest{ID: "job_1"})
				return err
			},
			wantErrIs: boom,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call(NewJobHandler(tc.fake))
			if tc.wantErrIs != nil {
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("error = %v, want %v", err, tc.wantErrIs)
				}
				return
			}
			assertProblem(t, err, tc.want)
		})
	}
}

func TestJobHandlerCancel(t *testing.T) {
	h := NewJobHandler(&fakeJobs{
		cancelFn: func(_ context.Context, id string) (store.Job, error) {
			return store.Job{ID: id, Name: "build", Status: store.StatusCancelled, Steps: 3}, nil
		},
	})

	resp, err := h.Cancel(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/jobs/job_1/cancel", nil),
		&models.JobPathRequest{ID: "job_1"},
	)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if resp.Status != string(store.StatusCancelled) {
		t.Fatalf("Cancel status = %q, want cancelled", resp.Status)
	}
}

func TestJobHandlerStream(t *testing.T) {
	var gotID string
	fake := &fakeJobs{
		streamFn: func(_ http.ResponseWriter, _ *http.Request, id string) error {
			gotID = id
			return nil
		},
	}
	h := NewJobHandler(fake)

	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs/job_7/events", nil)
	r.SetPathValue("id", "job_7")
	if err := h.Stream(httptest.NewRecorder(), r); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if gotID != "job_7" {
		t.Fatalf("Stream id = %q, want job_7", gotID)
	}
}

func TestJobHandlerStreamErrors(t *testing.T) {
	boom := errors.New("redis unavailable")

	tests := []struct {
		name      string
		err       error
		wantErrIs error
		want      int
	}{
		{name: "not found", err: store.ErrNotFound, want: http.StatusNotFound},
		{name: "store failure", err: boom, wantErrIs: boom},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewJobHandler(&fakeJobs{
				streamFn: func(http.ResponseWriter, *http.Request, string) error { return tc.err },
			})

			err := h.Stream(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs/job_1/events", nil))
			if tc.wantErrIs != nil {
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("error = %v, want %v", err, tc.wantErrIs)
				}
				return
			}
			assertProblem(t, err, tc.want)
		})
	}
}

func TestJobHandlerRegisterRoutes(t *testing.T) {
	app := zh.New()
	h := NewJobHandler(&fakeJobs{})
	h.RegisterRoutes(app)
	h.RegisterStreamRoute(app)

	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/jobs"},
		{http.MethodPost, "/api/jobs"},
		{http.MethodGet, "/api/jobs/{id}"},
		{http.MethodPost, "/api/jobs/{id}/cancel"},
		{http.MethodGet, "/api/jobs/{id}/events"},
	} {
		if _, ok := app.RouteHandler(route.method, route.path); !ok {
			t.Errorf("%s %s is not registered", route.method, route.path)
		}
	}
}

func assertProblem(t *testing.T, err error, status int) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want a %d problem detail", status)
	}
	pd := (*zh.ProblemDetail)(nil)
	if !errors.As(err, &pd) {
		t.Fatalf("error = %T, want *ProblemDetail", err)
	}
	if pd.Status != status {
		t.Fatalf("problem status = %d, want %d", pd.Status, status)
	}
}

// fakeJobs implements Jobs with per-test function hooks.
type fakeJobs struct {
	pingFn   func(context.Context) error
	createFn func(context.Context, string, int, int) (store.Job, error)
	getFn    func(context.Context, string) (store.Job, error)
	listFn   func(context.Context, int) ([]store.Job, error)
	cancelFn func(context.Context, string) (store.Job, error)
	streamFn func(http.ResponseWriter, *http.Request, string) error
}

func (f *fakeJobs) Ping(ctx context.Context) error {
	if f.pingFn != nil {
		return f.pingFn(ctx)
	}
	return nil
}

func (f *fakeJobs) Create(ctx context.Context, name string, steps, failAt int) (store.Job, error) {
	if f.createFn != nil {
		return f.createFn(ctx, name, steps, failAt)
	}
	return store.Job{}, nil
}

func (f *fakeJobs) Get(ctx context.Context, id string) (store.Job, error) {
	if f.getFn != nil {
		return f.getFn(ctx, id)
	}
	return store.Job{}, nil
}

func (f *fakeJobs) List(ctx context.Context, limit int) ([]store.Job, error) {
	if f.listFn != nil {
		return f.listFn(ctx, limit)
	}
	return nil, nil
}

func (f *fakeJobs) Cancel(ctx context.Context, id string) (store.Job, error) {
	if f.cancelFn != nil {
		return f.cancelFn(ctx, id)
	}
	return store.Job{}, nil
}

func (f *fakeJobs) Stream(w http.ResponseWriter, r *http.Request, id string) error {
	if f.streamFn != nil {
		return f.streamFn(w, r, id)
	}
	return nil
}
