package main

import (
	"context"
	"errors"
	"log"
	"time"

	zcotlp "go.zerohttp.dev/contrib/middleware/tracer/otel/otlp/v2"
	"go.zerohttp.dev/zerohttp/v2/metrics"

	"go.zerohttp.dev/example-jobs/internal/api"
	"go.zerohttp.dev/example-jobs/internal/config"
	"go.zerohttp.dev/example-jobs/internal/jobs"
)

// newDependencies wires Redis, the jobs service, the shared metrics registry,
// and the optional OpenTelemetry tracer.
func newDependencies(ctx context.Context, cfg config.Config) (api.Options, func() error, error) {
	opts := api.Options{}
	var closers []func() error

	closeAll := func() error {
		errs := make([]error, 0, len(closers))
		for _, closer := range closers {
			errs = append(errs, closer())
		}
		return errors.Join(errs...)
	}

	var registry metrics.Registry
	if cfg.Metrics.Enabled {
		registry = metrics.NewRegistry()
		opts.MetricsRegistry = registry
	}

	jobService, err := jobs.New(ctx, jobs.Config{
		RedisAddr:     cfg.Redis.Addr,
		RedisPassword: cfg.Redis.Password,
		RedisDB:       cfg.Redis.DB,
		ChannelPrefix: cfg.Redis.ChannelPrefix,
		StreamKey:     cfg.Runner.StreamKey,
		StreamMaxLen:  cfg.Runner.StreamMaxLen,
		StepDelay:     cfg.Runner.StepDelay,
		Metrics:       registry,
		OnError: func(err error) {
			log.Printf("jobs: %v", err)
		},
	})
	if err != nil {
		_ = closeAll()
		return api.Options{}, nil, err
	}
	opts.Jobs = jobService
	closers = append(closers, jobService.Close)

	if cfg.Tracer.Enabled {
		tracerImpl, shutdown, err := zcotlp.NewGRPC(ctx, zcotlp.Config{
			ServiceName: cfg.Tracer.ServiceName,
			Endpoint:    cfg.Tracer.Endpoint,
			Insecure:    cfg.Tracer.Insecure,
		})
		if err != nil {
			_ = closeAll()
			return api.Options{}, nil, err
		}
		opts.Tracer = tracerImpl
		closers = append(closers, func() error {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return shutdown(shutdownCtx)
		})
	}

	if len(closers) == 0 {
		return opts, nil, nil
	}
	return opts, closeAll, nil
}
