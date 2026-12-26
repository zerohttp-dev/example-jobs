package main

import (
	"context"
	"errors"
	"slices"

	otelstack "go.zerohttp.dev/contrib/observability/otel/v2"

	"go.zerohttp.dev/example-jobs/internal/api"
	"go.zerohttp.dev/example-jobs/internal/config"
	"go.zerohttp.dev/example-jobs/internal/jobs"
)

// newDependencies wires structured logging, Redis, the jobs service, and the
// optional OpenTelemetry logs, metrics, and traces pipelines. Without
// JOBS_OTEL_ENABLED, logs still go to stdout as JSON with trace fields when a
// request has an active span, and no external exporters are created.
func newDependencies(ctx context.Context, cfg config.Config) (api.Options, func() error, error) {
	stack, err := otelstack.New(ctx, otelstack.Config{
		Enabled:        cfg.OTel.Enabled,
		ServiceName:    cfg.OTel.ServiceName,
		Protocol:       cfg.OTel.Protocol,
		Endpoint:       cfg.OTel.Endpoint,
		Insecure:       cfg.OTel.Insecure,
		ExportInterval: cfg.OTel.ExportInterval,
	})
	if err != nil {
		return api.Options{}, nil, err
	}

	opts := api.Options{
		Logger:          stack.Logger,
		Tracer:          stack.Tracer,
		MetricsObserver: stack.Observer,
		MetricsRegistry: stack.Registry,
	}
	var closers []func() error
	if cfg.OTel.Enabled {
		closers = append(closers, stack.Close)
	}

	closeAll := func() error {
		errs := make([]error, 0, len(closers))
		for _, closer := range slices.Backward(closers) {
			errs = append(errs, closer())
		}
		return errors.Join(errs...)
	}

	jobService, err := jobs.New(ctx, jobs.Config{
		RedisAddr:     cfg.Redis.Addr,
		RedisPassword: cfg.Redis.Password,
		RedisDB:       cfg.Redis.DB,
		ChannelPrefix: cfg.Redis.ChannelPrefix,
		StreamKey:     cfg.Runner.StreamKey,
		StreamMaxLen:  cfg.Runner.StreamMaxLen,
		StepDelay:     cfg.Runner.StepDelay,
		Metrics:       opts.MetricsRegistry,
		OnError: func(err error) {
			opts.Logger.Warn("jobs error", "error", err)
		},
	})
	if err != nil {
		_ = closeAll()
		return api.Options{}, nil, err
	}
	opts.Jobs = jobService
	closers = append(closers, jobService.Close)

	return opts, closeAll, nil
}
