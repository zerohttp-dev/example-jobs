package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	zh "go.zerohttp.dev/zerohttp/v2"
	"go.zerohttp.dev/zerohttp/v2/healthcheck"
	"go.zerohttp.dev/zerohttp/v2/metrics"
	"go.zerohttp.dev/zerohttp/v2/middleware/compress"
	"go.zerohttp.dev/zerohttp/v2/middleware/requestbodysize"
	"go.zerohttp.dev/zerohttp/v2/middleware/tracer"
	"go.zerohttp.dev/zerohttp/v2/openapi"
	"go.zerohttp.dev/zerohttp/v2/pprof"
	"go.zerohttp.dev/zerohttp/v2/trace"

	"go.zerohttp.dev/example-jobs/internal/api/handlers"
	"go.zerohttp.dev/example-jobs/internal/config"
)

// Options supplies dependencies. Jobs is required; it owns the Redis client,
// broadcaster, and workers used by the handlers.
type Options struct {
	Jobs handlers.Jobs

	// Logger is the structured application logger. Nil uses zerohttp's default.
	Logger *slog.Logger

	// MetricsObserver enables OpenTelemetry HTTP metrics when non-nil.
	MetricsObserver metrics.RequestObserver

	// MetricsRegistry, when set, is shared with the jobs broadcaster and
	// exposed to middleware through the request context for custom metrics.
	MetricsRegistry metrics.Registry

	// Tracer enables OpenTelemetry tracing when non-nil.
	Tracer trace.Tracer
}

// New builds the application server. It returns an error if the OpenAPI
// document cannot be collected from the registered routes.
func New(cfg config.Config, opts Options) (*zh.Server, error) {
	if opts.Jobs == nil {
		return nil, errors.New("api: Jobs is required")
	}
	if cfg.Pprof.Enabled && (cfg.Pprof.Username == "") != (cfg.Pprof.Password == "") {
		return nil, errors.New("api: pprof username and password must be set together")
	}

	// Metrics are observer-only: no Prometheus registry or /metrics server is
	// created, and the middleware is active only when an OTel observer is set.
	appCfg := zh.Config{
		HTTP: zh.HTTPConfig{Addr: cfg.Server.Addr},
		Metrics: metrics.Config{
			Enabled:       new(opts.MetricsObserver != nil),
			Observer:      opts.MetricsObserver,
			ExcludedPaths: []string{"/livez", "/readyz", "/startupz"},
		},
	}
	if opts.Logger != nil {
		appCfg.Logger = opts.Logger
	}
	if opts.Tracer != nil {
		appCfg.Tracer = tracer.Config{TracerField: opts.Tracer}
	}

	app := zh.New(appCfg)

	if opts.MetricsRegistry != nil {
		app.Use(withMetricsRegistry(opts.MetricsRegistry))
	}
	if cfg.Server.CompressEnabled {
		app.Use(compress.New())
	}
	// Cap request bodies before they reach a handler. JSON payloads in this
	// API are small; 1 MiB is the middleware default.
	app.Use(requestbodysize.New(requestbodysize.DefaultConfig()))

	h := handlers.NewJobHandler(opts.Jobs)
	h.RegisterRoutes(app)

	// Kubernetes-style probes. Readiness pings Redis so a rolling deploy does
	// not route traffic to an instance that cannot serve jobs or streams.
	healthcheck.New(app, healthcheck.Config{
		ReadinessHandler: func(w http.ResponseWriter, r *http.Request) error {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()

			if err := opts.Jobs.Ping(ctx); err != nil {
				return zh.NewProblemDetail(http.StatusServiceUnavailable, "Redis unavailable.")
			}
			return zh.Render.Text(w, http.StatusOK, "ok")
		},
	})

	// Optional runtime profiling. pprof's basic auth is on by default. The
	// auto-generated password is never logged; set pprof.username and
	// pprof.password to choose your own credentials.
	if cfg.Pprof.Enabled {
		pprofCfg := pprof.Config{}
		if cfg.Pprof.Username != "" || cfg.Pprof.Password != "" {
			pprofCfg.Auth = &pprof.AuthConfig{
				Username: cfg.Pprof.Username,
				Password: cfg.Pprof.Password,
			}
		}
		pp := pprof.New(app, pprofCfg)
		switch {
		case pp.Auth == nil:
			app.Logger().Info("pprof enabled without authentication")
		case cfg.Pprof.Password == "":
			app.Logger().Info("pprof enabled with an auto-generated password; set pprof.password to control it",
				"username", pp.Auth.Username)
		default:
			app.Logger().Info("pprof enabled", "username", pp.Auth.Username)
		}
	}

	_, err := openapi.Collect(app, openapi.Config{
		Info: openapi.Info{
			Title:       config.AppName,
			Description: "Simulated pipeline jobs with live SSE logs, replay, and Redis Pub/Sub fan-out.",
			Version:     "0.1.0",
		},
		Tags: []openapi.Tag{
			{
				Name:        "jobs",
				Description: "Create, inspect, cancel, and stream simulated pipeline jobs.",
			},
		},
		ServeDocument: true,
	})
	if err != nil {
		return nil, fmt.Errorf("collect openapi: %w", err)
	}

	// Registered after OpenAPI collection: SSE and HTML routes do not belong in
	// the generated document.
	h.RegisterStreamRoute(app)
	app.GET("/", zh.HandlerFunc(serveIndex))
	app.GET("/index.html", zh.HandlerFunc(serveIndex))
	app.GET("/static/app.css", zh.HandlerFunc(serveCSS))
	app.GET("/static/app.js", zh.HandlerFunc(serveJS))

	return app, nil
}

// withMetricsRegistry makes the shared metrics registry available to route
// middleware and handlers that record custom metrics.
func withMetricsRegistry(reg metrics.Registry) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(metrics.WithRegistry(r.Context(), reg)))
		})
	}
}
