// Command api serves the zerohttp jobs example API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	zh "go.zerohttp.dev/zerohttp/v2"

	"go.zerohttp.dev/example-jobs/internal/api"
	"go.zerohttp.dev/example-jobs/internal/config"
)

const shutdownTimeout = 10 * time.Second

func main() {
	cfg, err := config.Load()
	if err != nil {
		if errors.Is(err, config.ErrHelp) {
			return
		}
		log.Fatalf("config: %v", err)
	}

	logStartup(cfg)

	app, closeDeps, err := newApp(context.Background(), cfg)
	if err != nil {
		log.Fatal(err)
	}

	if err := serve(context.Background(), app, closeDeps, shutdownTimeout); err != nil {
		log.Fatal(err)
	}
}

func logStartup(cfg config.Config) {
	log.Printf("jobs: redis=%s stream=%s channel_prefix=%s",
		cfg.Redis.Addr, cfg.Runner.StreamKey, cfg.Redis.ChannelPrefix)
	if cfg.OTel.Enabled {
		log.Printf("OpenTelemetry enabled (service=%s, protocol=%s, endpoint=%s, export_interval=%s, insecure=%t)",
			cfg.OTel.ServiceName, cfg.OTel.Protocol, cfg.OTel.Endpoint, cfg.OTel.ExportInterval, cfg.OTel.Insecure)
	}
}

// newApp builds the server and its optional dependencies. The returned closer
// releases the dependencies and is nil when there are none.
func newApp(ctx context.Context, cfg config.Config) (*zh.Server, func() error, error) {
	opts, closeDeps, err := newDependencies(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("dependencies: %w", err)
	}

	app, err := api.New(cfg, opts)
	if err != nil {
		if closeDeps != nil {
			err = errors.Join(err, closeDeps())
		}
		return nil, nil, fmt.Errorf("api: %w", err)
	}

	return app, closeDeps, nil
}

// appServer is the part of the server used during startup and shutdown.
type appServer interface {
	Start(context.Context) error
	Shutdown(context.Context) error
}

// serve runs app until it fails or ctx is canceled, then shuts it down and
// releases dependencies.
func serve(ctx context.Context, app appServer, closeDeps func() error, timeout time.Duration) error {
	startErr := make(chan error, 1)
	// The server outlives a canceled parent context; shutdown is handled
	// explicitly below so the process can drain in-flight requests.
	startCtx := context.WithoutCancel(ctx)
	go func() { startErr <- app.Start(startCtx) }()

	signalCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	var runErr error
	select {
	case runErr = <-startErr:
	case <-signalCtx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		runErr = app.Shutdown(shutdownCtx)
		cancel()
	}

	if closeDeps != nil {
		runErr = errors.Join(runErr, closeDeps())
	}
	return runErr
}
