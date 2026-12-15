package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"go.zerohttp.dev/zerohttp/v2/zhtest"

	"go.zerohttp.dev/example-jobs/internal/config"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	mr := miniredis.RunT(t)
	cfg := config.Default()
	cfg.Server.Addr = "localhost:0"
	cfg.Metrics.Enabled = false
	cfg.Redis.Addr = mr.Addr()
	return cfg
}

type fakeServer struct {
	startErr    error
	shutdownErr error
	started     chan struct{}
	release     chan struct{}
	shutdowns   chan struct{}
	once        sync.Once
}

func newFakeServer(startErr, shutdownErr error) *fakeServer {
	return &fakeServer{
		startErr:    startErr,
		shutdownErr: shutdownErr,
		started:     make(chan struct{}),
		release:     make(chan struct{}),
		shutdowns:   make(chan struct{}),
	}
}

func (f *fakeServer) Start(context.Context) error {
	close(f.started)
	if f.startErr != nil {
		return f.startErr
	}
	<-f.release
	return nil
}

func (f *fakeServer) Shutdown(context.Context) error {
	f.once.Do(func() {
		close(f.shutdowns)
		close(f.release)
	})
	return f.shutdownErr
}

func TestNewDependencies(t *testing.T) {
	cfg := testConfig(t)

	opts, closeDeps, err := newDependencies(context.Background(), cfg)
	zhtest.AssertNoError(t, err)
	zhtest.AssertNotNil(t, opts.Jobs)
	zhtest.AssertNil(t, opts.MetricsRegistry)
	zhtest.AssertNotNil(t, closeDeps)
	zhtest.AssertNoError(t, closeDeps())
}

func TestNewDependenciesWithMetrics(t *testing.T) {
	cfg := testConfig(t)
	cfg.Metrics.Enabled = true

	opts, closeDeps, err := newDependencies(context.Background(), cfg)
	zhtest.AssertNoError(t, err)
	zhtest.AssertNotNil(t, opts.Jobs)
	zhtest.AssertNotNil(t, opts.MetricsRegistry)
	zhtest.AssertNoError(t, closeDeps())
}

func TestNewDependenciesRedisError(t *testing.T) {
	cfg := testConfig(t)
	cfg.Redis.Addr = "127.0.0.1:1"

	_, closeDeps, err := newDependencies(context.Background(), cfg)
	if err == nil {
		t.Fatal("expected Redis connection error")
	}
	zhtest.AssertNil(t, closeDeps)
}

func TestNewDependenciesTracerError(t *testing.T) {
	cfg := testConfig(t)
	cfg.Tracer.Enabled = true
	cfg.Tracer.ServiceName = ""

	_, closeDeps, err := newDependencies(context.Background(), cfg)
	if err == nil {
		t.Fatal("expected tracer configuration error")
	}
	zhtest.AssertNil(t, closeDeps)
}

func TestNewDependenciesTracerEnabled(t *testing.T) {
	cfg := testConfig(t)
	cfg.Tracer.Enabled = true
	cfg.Tracer.Endpoint = "127.0.0.1:1"

	opts, closeDeps, err := newDependencies(context.Background(), cfg)
	zhtest.AssertNoError(t, err)
	zhtest.AssertNotNil(t, opts.Jobs)
	zhtest.AssertNotNil(t, opts.Tracer)
	zhtest.AssertNotNil(t, closeDeps)
	zhtest.AssertNoError(t, closeDeps())
}

func TestNewApp(t *testing.T) {
	cfg := testConfig(t)

	app, closeDeps, err := newApp(context.Background(), cfg)
	zhtest.AssertNoError(t, err)
	zhtest.AssertNotNil(t, app)
	zhtest.AssertNotNil(t, closeDeps)
	t.Cleanup(func() {
		if err := closeDeps(); err != nil {
			t.Errorf("close dependencies: %v", err)
		}
	})

	for _, path := range []string{"/livez", "/readyz", "/startupz"} {
		w := zhtest.Serve(app, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		zhtest.AssertWith(t, w).IsSuccess()
	}

	w := zhtest.Serve(app, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/openapi.json", nil))
	zhtest.AssertWith(t, w).
		IsSuccess().
		JSONPathExists("openapi")

	w = zhtest.Serve(app, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/jobs", nil))
	zhtest.AssertWith(t, w).IsSuccess()
}

func TestNewAppPprofEnabled(t *testing.T) {
	cfg := testConfig(t)
	cfg.Pprof.Enabled = true
	cfg.Pprof.Username = "admin"
	cfg.Pprof.Password = "secret"

	app, closeDeps, err := newApp(context.Background(), cfg)
	zhtest.AssertNoError(t, err)
	t.Cleanup(func() { _ = closeDeps() })

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/debug/pprof/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	w := zhtest.Serve(app, req)
	zhtest.AssertWith(t, w).Status(http.StatusUnauthorized)

	req = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/debug/pprof/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.SetBasicAuth("admin", "secret")
	w = zhtest.Serve(app, req)
	zhtest.AssertWith(t, w).IsSuccess()
}

func TestNewAppDependencyError(t *testing.T) {
	cfg := testConfig(t)
	cfg.Tracer.Enabled = true
	cfg.Tracer.ServiceName = ""

	_, closeDeps, err := newApp(context.Background(), cfg)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "dependencies:") {
		t.Fatalf("error %q does not name the dependency stage", err)
	}
	zhtest.AssertNil(t, closeDeps)
}

func TestServeStartError(t *testing.T) {
	wantErr := errors.New("listen failed")
	closeErr := errors.New("close failed")
	app := newFakeServer(wantErr, nil)

	err := serve(context.Background(), app, func() error { return closeErr }, time.Second)

	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if !errors.Is(err, closeErr) {
		t.Fatalf("expected %v, got %v", closeErr, err)
	}
}

func TestServeShutdownOnContextCancel(t *testing.T) {
	app := newFakeServer(nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	closeCalls := 0
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, app, func() error {
			closeCalls++
			return nil
		}, time.Second)
	}()

	<-app.started
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not return after cancellation")
	}

	select {
	case <-app.shutdowns:
	default:
		t.Fatal("server was not shut down")
	}
	if closeCalls != 1 {
		t.Fatalf("closeDeps calls = %d, want 1", closeCalls)
	}
}

func TestServeShutdownError(t *testing.T) {
	wantErr := errors.New("shutdown failed")
	app := newFakeServer(nil, wantErr)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- serve(ctx, app, nil, time.Second) }()

	<-app.started
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, wantErr) {
			t.Fatalf("expected %v, got %v", wantErr, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not return after cancellation")
	}
}
