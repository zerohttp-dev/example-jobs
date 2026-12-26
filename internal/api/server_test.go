package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.zerohttp.dev/zerohttp/v2/metrics"
	"go.zerohttp.dev/zerohttp/v2/zhtest"

	"go.zerohttp.dev/example-jobs/internal/api"
	"go.zerohttp.dev/example-jobs/internal/api/handlers"
	"go.zerohttp.dev/example-jobs/internal/config"
	"go.zerohttp.dev/example-jobs/internal/store"
)

// stubJobs satisfies handlers.Jobs for server-level tests that never call the
// job endpoints.
type stubJobs struct{}

func (stubJobs) Ping(context.Context) error { return nil }

func (stubJobs) Create(context.Context, string, int, int) (store.Job, error) {
	return store.Job{}, nil
}

func (stubJobs) Get(context.Context, string) (store.Job, error) {
	return store.Job{}, store.ErrNotFound
}

func (stubJobs) List(context.Context, int) ([]store.Job, error) { return nil, nil }

func (stubJobs) Cancel(context.Context, string) (store.Job, error) {
	return store.Job{}, store.ErrNotFound
}

func (stubJobs) Stream(http.ResponseWriter, *http.Request, string) error { return nil }

func testConfig() config.Config {
	cfg := config.Default()
	cfg.Server.BindAddr = "localhost:0"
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

func TestRequestBodySizeLimitIsConfigurable(t *testing.T) {
	body := map[string]string{"name": "demo"}

	cfg := testConfig()
	cfg.Server.MaxRequestBodyBytes = 8
	w := serve(t, newServer(t, cfg, stubJobs{}), http.MethodPost, "/api/jobs", body)
	if w.Code != http.StatusBadRequest && w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status with 8-byte limit = %d, want 400 or 413", w.Code)
	}

	cfg = testConfig()
	cfg.Server.MaxRequestBodyBytes = 1024
	w = serve(t, newServer(t, cfg, stubJobs{}), http.MethodPost, "/api/jobs", body)
	if w.Code != http.StatusCreated {
		t.Errorf("status with 1 KiB limit = %d, want 201", w.Code)
	}
}

func TestOpenAPIAndUI(t *testing.T) {
	h := newServer(t, testConfig(), stubJobs{})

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
	h := newServer(t, cfg, stubJobs{})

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

func TestNewWithObservabilityOptions(t *testing.T) {
	cfg := testConfig()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	h, err := api.New(cfg, api.Options{
		Jobs:   stubJobs{},
		Logger: logger,
	})
	zhtest.AssertNoError(t, err)

	w := serve(t, h, http.MethodGet, "/api/jobs", nil)
	zhtest.AssertEqual(t, http.StatusOK, w.Code)
}

func TestNewWithMetricsRegistry(t *testing.T) {
	cfg := testConfig()

	h, err := api.New(cfg, api.Options{
		Jobs:            stubJobs{},
		MetricsRegistry: metrics.NewRegistry(),
	})
	zhtest.AssertNoError(t, err)

	w := serve(t, h, http.MethodGet, "/metrics", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET /metrics status = %d, want 404", w.Code)
	}
}

func TestPprofGeneratedPassword(t *testing.T) {
	cfg := testConfig()
	cfg.Pprof.Enabled = true
	h := newServer(t, cfg, stubJobs{})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/debug/pprof/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	zhtest.AssertEqual(t, http.StatusUnauthorized, rec.Code)
}

func TestNewRejectsIncompletePprofCredentials(t *testing.T) {
	tests := []struct {
		name     string
		username string
		password string
	}{
		{name: "username only", username: "pprof"},
		{name: "password only", password: "secret"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Pprof.Enabled = true
			cfg.Pprof.Username = tc.username
			cfg.Pprof.Password = tc.password

			if _, err := api.New(cfg, api.Options{Jobs: stubJobs{}}); err == nil {
				t.Fatal("api.New accepted incomplete pprof credentials")
			}
		})
	}
}

func TestReadinessReportsRedisFailure(t *testing.T) {
	cfg := testConfig()
	h := newServer(t, cfg, unavailableJobs{})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	zhtest.AssertEqual(t, http.StatusServiceUnavailable, rec.Code)
}

// unavailableJobs fails readiness pings.
type unavailableJobs struct {
	stubJobs
}

func (unavailableJobs) Ping(context.Context) error {
	return errors.New("redis unavailable")
}
