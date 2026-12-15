package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.zerohttp.dev/zerohttp/v2/metrics"
	"go.zerohttp.dev/zerohttp/v2/zhtest"

	"go.zerohttp.dev/example-jobs/internal/api"
	"go.zerohttp.dev/example-jobs/internal/api/handlers"
	"go.zerohttp.dev/example-jobs/internal/config"
	"go.zerohttp.dev/example-jobs/internal/jobs"
	"go.zerohttp.dev/example-jobs/internal/models"
	"go.zerohttp.dev/example-jobs/internal/store"
)

// fakeJobs is an in-memory handlers.Jobs for handler tests.
type fakeJobs struct {
	mu   sync.Mutex
	jobs map[string]store.Job
	ids  []string
}

func newFakeJobs() *fakeJobs {
	return &fakeJobs{jobs: make(map[string]store.Job)}
}

func (f *fakeJobs) Ping(context.Context) error { return nil }

func (f *fakeJobs) Create(_ context.Context, name string, steps, _ int) (store.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	job := store.Job{
		ID:        store.NewID(),
		Name:      name,
		Status:    store.StatusQueued,
		Steps:     steps,
		CreatedAt: time.Now().UTC(),
	}
	f.jobs[job.ID] = job
	f.ids = append([]string{job.ID}, f.ids...)
	return job, nil
}

func (f *fakeJobs) Get(_ context.Context, id string) (store.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	job, ok := f.jobs[id]
	if !ok {
		return store.Job{}, store.ErrNotFound
	}
	return job, nil
}

func (f *fakeJobs) List(context.Context, int) ([]store.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.Job, 0, len(f.ids))
	for _, id := range f.ids {
		out = append(out, f.jobs[id])
	}
	return out, nil
}

func (f *fakeJobs) Cancel(_ context.Context, id string) (store.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	job, ok := f.jobs[id]
	if !ok {
		return store.Job{}, store.ErrNotFound
	}
	if job.Status.Terminal() {
		return job, jobs.ErrFinished
	}
	return job, nil
}

func (f *fakeJobs) Stream(_ http.ResponseWriter, _ *http.Request, id string) error {
	if _, err := f.Get(context.Background(), id); err != nil {
		return err
	}
	return nil
}

func testConfig() config.Config {
	cfg := config.Default()
	cfg.Server.Addr = "localhost:0"
	cfg.Metrics.Enabled = false
	return cfg
}

func newServer(t *testing.T, cfg config.Config, jobService handlers.Jobs) http.Handler {
	t.Helper()
	h, err := api.New(cfg, api.Options{Jobs: jobService})
	if err != nil {
		t.Fatalf("api.New: %v", err)
	}
	return h
}

func serve(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()

	req := zhtest.NewRequest(method, path)
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		req = req.WithBytes(raw).WithHeader("Content-Type", "application/json")
	}
	return zhtest.Serve(h, req.Build())
}

func TestJobLifecycle(t *testing.T) {
	h := newServer(t, testConfig(), newFakeJobs())

	w := serve(t, h, http.MethodPost, "/api/jobs", map[string]any{"name": "first", "steps": 3})
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", w.Code, w.Body.String())
	}

	var created models.JobResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.ID == "" || created.Name != "first" || created.Steps != 3 {
		t.Fatalf("created = %+v", created)
	}

	w = serve(t, h, http.MethodGet, "/api/jobs", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d", w.Code)
	}
	var list struct {
		Jobs []models.JobResponse `json:"jobs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Jobs) != 1 || list.Jobs[0].ID != created.ID {
		t.Errorf("list = %+v", list.Jobs)
	}

	w = serve(t, h, http.MethodGet, "/api/jobs/"+created.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get status = %d", w.Code)
	}

	w = serve(t, h, http.MethodPost, "/api/jobs/"+created.ID+"/cancel", nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("cancel status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestJobErrors(t *testing.T) {
	h := newServer(t, testConfig(), newFakeJobs())

	if w := serve(t, h, http.MethodGet, "/api/jobs/job_missing", nil); w.Code != http.StatusNotFound {
		t.Errorf("missing job status = %d, want 404", w.Code)
	}
	if w := serve(t, h, http.MethodPost, "/api/jobs", map[string]any{
		"name": "invalid", "steps": 2, "fail_at": 3,
	}); w.Code != http.StatusBadRequest {
		t.Errorf("invalid fail_at status = %d, want 400", w.Code)
	}
	if w := serve(t, h, http.MethodPost, "/api/jobs", map[string]any{"name": ""}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("empty name status = %d, want 422", w.Code)
	}
	if w := serve(t, h, http.MethodGet, "/api/jobs/job_missing/events", nil); w.Code != http.StatusNotFound {
		t.Errorf("missing stream status = %d, want 404", w.Code)
	}
}

func TestCancelFinishedJob(t *testing.T) {
	fake := newFakeJobs()
	h := newServer(t, testConfig(), fake)
	w := serve(t, h, http.MethodPost, "/api/jobs", map[string]any{"name": "done", "steps": 1})
	var created models.JobResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}

	fake.mu.Lock()
	job := fake.jobs[created.ID]
	job.Status = store.StatusSucceeded
	fake.jobs[job.ID] = job
	fake.mu.Unlock()

	if w := serve(t, h, http.MethodPost, "/api/jobs/"+job.ID+"/cancel", nil); w.Code != http.StatusConflict {
		t.Fatalf("cancel finished status = %d, want 409", w.Code)
	}
}

func TestOpenAPIAndUI(t *testing.T) {
	h := newServer(t, testConfig(), newFakeJobs())

	w := serve(t, h, http.MethodGet, "/api/openapi.json", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("openapi status = %d", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, `"jobs"`) || !strings.Contains(body, config.AppName) {
		t.Errorf("openapi body does not mention jobs: %s", body)
	}

	w = serve(t, h, http.MethodGet, "/", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("ui status = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("ui content type = %q", ct)
	}
	body := w.Body.String()
	if !strings.Contains(body, "zerohttp jobs") {
		t.Errorf("ui body = %s", body)
	}
	if !strings.Contains(body, "/static/app.css") || !strings.Contains(body, "/static/app.js") {
		t.Errorf("ui does not load external assets: %s", body)
	}
	if strings.Contains(body, "<style>") || strings.Contains(body, "<script>") {
		t.Error("ui still contains inline style or script blocked by CSP")
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") ||
		strings.Contains(csp, "unsafe-inline") {
		t.Errorf("CSP = %q", csp)
	}

	w = serve(t, h, http.MethodGet, "/static/app.css", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("css status = %d, content type = %q", w.Code, w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Body.String(), "--bg") {
		t.Error("css body is empty or wrong")
	}

	w = serve(t, h, http.MethodGet, "/static/app.js", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("js status = %d, content type = %q", w.Code, w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Body.String(), "EventSource") {
		t.Error("js body is empty or wrong")
	}
}

func TestNewRequiresJobs(t *testing.T) {
	_, err := api.New(testConfig(), api.Options{})
	if err == nil {
		t.Fatal("expected missing Jobs error")
	}
}

func TestNewPprofEnabled(t *testing.T) {
	cfg := testConfig()
	cfg.Pprof.Enabled = true
	cfg.Pprof.Username = "admin"
	cfg.Pprof.Password = "secret"
	h := newServer(t, cfg, newFakeJobs())

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/debug/pprof/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	zhtest.AssertEqual(t, http.StatusUnauthorized, rec.Code)

	req = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/debug/pprof/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.SetBasicAuth("admin", "secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)
}

func TestNewWithMetricsRegistry(t *testing.T) {
	cfg := testConfig()
	cfg.Metrics.Enabled = true

	_, err := api.New(cfg, api.Options{
		Jobs:            newFakeJobs(),
		MetricsRegistry: metrics.NewRegistry(),
	})
	zhtest.AssertNoError(t, err)
}
