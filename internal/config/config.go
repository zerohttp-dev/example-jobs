// Package config loads jobs example configuration from a TOML file,
// environment variables, and command-line flags.
package config

import (
	"fmt"
	"time"

	zcconfig "go.zerohttp.dev/config/v2"
)

// Config holds the application configuration. The struct drives flags and
// defaults: every scalar field is registered automatically, and flag tags keep
// the documented flag names.
type Config struct {
	Server ServerConfig `mapstructure:"server"`
	OTel   OTelConfig   `mapstructure:"otel"`
	Pprof  PprofConfig  `mapstructure:"pprof"`
	Redis  RedisConfig  `mapstructure:"redis"`
	Runner RunnerConfig `mapstructure:"runner"`
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	// BindAddr is the address the HTTP server listens on.
	BindAddr string `mapstructure:"bind_addr" flag:"bind-addr" usage:"HTTP server address"`

	// CompressEnabled registers the response compression middleware. Disable it
	// when a reverse proxy or load balancer in front of the app already
	// compresses responses.
	CompressEnabled bool `mapstructure:"compress_enabled" flag:"compress-enabled" usage:"compress responses"`

	// MaxRequestBodyBytes is the largest request body the server accepts.
	MaxRequestBodyBytes int64 `mapstructure:"max_request_body_bytes" flag:"max-request-body-bytes" usage:"maximum request body size in bytes"`

	// ShutdownTimeout is how long the server waits for in-flight requests to
	// finish after shutdown starts.
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout" flag:"shutdown-timeout" usage:"shutdown timeout"`
}

// OTelConfig holds OpenTelemetry export settings shared by logs, metrics,
// and traces.
type OTelConfig struct {
	// Enabled exports logs, metrics, and traces over OTLP.
	Enabled bool `mapstructure:"enabled" flag:"otel-enabled" usage:"enable OpenTelemetry logs, metrics, and traces"`

	// ServiceName is the service.name reported with telemetry.
	ServiceName string `mapstructure:"service_name" flag:"otel-service-name" usage:"OpenTelemetry service name"`

	// Protocol is the OTLP transport, "grpc" or "http".
	Protocol string `mapstructure:"protocol" flag:"otel-protocol" usage:"OTLP protocol (grpc or http)"`

	// Endpoint is the OTLP collector address.
	Endpoint string `mapstructure:"endpoint" flag:"otel-endpoint" usage:"OTLP collector address"`

	// ExportInterval is how often batched logs, metrics, and traces are
	// exported. Zero uses the SDK defaults for each signal.
	ExportInterval time.Duration `mapstructure:"export_interval" flag:"otel-export-interval" usage:"telemetry export interval"`

	// Insecure disables TLS for the OTLP connection.
	Insecure bool `mapstructure:"insecure" flag:"otel-insecure" usage:"disable TLS for OTLP"`
}

// PprofConfig holds runtime profiling settings.
type PprofConfig struct {
	// Enabled exposes the Go runtime profiling endpoints under /debug/pprof.
	Enabled bool `mapstructure:"enabled" flag:"pprof-enabled" usage:"expose /debug/pprof"`

	// Username is the basic auth username for the profiling endpoints.
	Username string `mapstructure:"username" flag:"pprof-username" usage:"pprof basic auth username"`

	// Password is the basic auth password for the profiling endpoints. The
	// auto-generated password is never logged, so set this to access pprof.
	Password string `mapstructure:"password" flag:"pprof-password" usage:"pprof basic auth password"`
}

// RedisConfig holds connectivity and Pub/Sub naming for Redis.
type RedisConfig struct {
	// Addr is the Redis address used for job state, event streams, and Pub/Sub.
	Addr string `mapstructure:"addr" flag:"redis-addr" usage:"Redis server address"`

	// Password is the Redis password. Empty means no authentication.
	Password string `mapstructure:"password" flag:"redis-password" usage:"Redis password"`

	// DB is the Redis logical database.
	DB int `mapstructure:"db" flag:"redis-db" usage:"Redis database"`

	// ChannelPrefix prefixes SSE Pub/Sub channels. A job with ID `job_x` uses
	// `<prefix>job:job_x`.
	ChannelPrefix string `mapstructure:"channel_prefix" flag:"redis-channel-prefix" usage:"SSE Pub/Sub channel prefix"`
}

// RunnerConfig holds job execution settings.
type RunnerConfig struct {
	// Steps is the number of pipeline steps a job runs when a create request
	// omits steps.
	Steps int `mapstructure:"default_steps" flag:"job-default-steps" usage:"default number of steps for a job"`

	// StepDelay is the simulated delay between pipeline steps.
	StepDelay time.Duration `mapstructure:"step_delay" flag:"job-step-delay" usage:"delay between simulated job steps"`

	// StreamKey is the Redis Stream that stores job events. Events for every job
	// are tagged by topic and share this stream.
	StreamKey string `mapstructure:"stream_key" flag:"job-stream-key" usage:"Redis Stream key for job events"`

	// StreamMaxLen bounds the shared event stream using approximate trimming.
	// Negative disables trimming.
	StreamMaxLen int64 `mapstructure:"stream_maxlen" flag:"job-stream-maxlen" usage:"approximate Redis Stream length"`
}

// AppName is the application name. It drives the environment prefix
// (JOBS_), config search paths, the OpenTelemetry service name, and OpenAPI
// title.
const AppName = "jobs"

// Defaults.
const (
	DefaultBindAddr            = ":8080"
	DefaultMaxRequestBodyBytes = 1 << 20
	DefaultShutdownTimeout     = 30 * time.Second
	DefaultRedisAddr           = "localhost:6379"
	DefaultChannelPrefix       = "jobs:sse:"
	DefaultStreamKey           = "jobs:events"
	DefaultStreamMaxLen        = 10000
	DefaultSteps               = 5
	DefaultStepDelay           = time.Second
	DefaultOTelService         = AppName
	DefaultOTelProtocol        = "grpc"
	DefaultOTelEndpoint        = "localhost:4317"
	DefaultOTelExportInterval  = 5 * time.Second
)

// ErrHelp is returned by Load when the user passes --help or -h.
var ErrHelp = zcconfig.ErrHelp

// Default returns the configuration used when no file, environment variable,
// or flag overrides a value.
func Default() Config {
	return Config{
		Server: ServerConfig{
			BindAddr:            DefaultBindAddr,
			CompressEnabled:     true,
			MaxRequestBodyBytes: DefaultMaxRequestBodyBytes,
			ShutdownTimeout:     DefaultShutdownTimeout,
		},
		OTel: OTelConfig{
			ServiceName:    DefaultOTelService,
			Protocol:       DefaultOTelProtocol,
			Endpoint:       DefaultOTelEndpoint,
			ExportInterval: DefaultOTelExportInterval,
		},
		Redis: RedisConfig{
			Addr:          DefaultRedisAddr,
			ChannelPrefix: DefaultChannelPrefix,
		},
		Runner: RunnerConfig{
			Steps:        DefaultSteps,
			StepDelay:    DefaultStepDelay,
			StreamKey:    DefaultStreamKey,
			StreamMaxLen: DefaultStreamMaxLen,
		},
	}
}

// Load reads configuration from a TOML file, environment variables, and
// command-line flags, in that order of increasing priority.
//
// The config file is selected by --config, then JOBS_CONFIG, then
// a config.toml found in ., /etc/jobs/, or
// $HOME/.config/jobs.
func Load() (Config, error) {
	cfg := Default()

	// The shipped config file is a public template and is commonly copied or
	// mounted with mode 0644. Production services should keep the default
	// permission check and restrict their config file.
	loader := zcconfig.New(AppName, zcconfig.WithoutConfigFilePermissionCheck())
	if err := loader.Register(&cfg); err != nil {
		return Config{}, fmt.Errorf("register config: %w", err)
	}
	if err := loader.Load(); err != nil {
		return Config{}, err
	}
	if err := loader.Unmarshal(&cfg); err != nil {
		return Config{}, err
	}
	if cfg.Server.MaxRequestBodyBytes <= 0 {
		return Config{}, fmt.Errorf("server.max_request_body_bytes must be positive")
	}
	if cfg.Server.ShutdownTimeout <= 0 {
		return Config{}, fmt.Errorf("server.shutdown_timeout must be positive")
	}
	if cfg.Runner.Steps < 1 || cfg.Runner.Steps > 20 {
		return Config{}, fmt.Errorf("runner.default_steps must be between 1 and 20")
	}

	return cfg, nil
}
