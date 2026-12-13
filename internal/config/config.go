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
	Server  ServerConfig  `mapstructure:"server"`
	Metrics MetricsConfig `mapstructure:"metrics"`
	Tracer  TracerConfig  `mapstructure:"tracer"`
	Pprof   PprofConfig   `mapstructure:"pprof"`
	Redis   RedisConfig   `mapstructure:"redis"`
	Runner  RunnerConfig  `mapstructure:"runner"`
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	// Addr is the address the HTTP server listens on.
	Addr string `mapstructure:"addr" flag:"addr" usage:"HTTP server address"`

	// CompressEnabled registers the response compression middleware. Disable it
	// when a reverse proxy or load balancer in front of the app already
	// compresses responses.
	CompressEnabled bool `mapstructure:"compress_enabled" flag:"compress-enabled" usage:"compress responses"`
}

// MetricsConfig holds Prometheus metrics settings.
type MetricsConfig struct {
	// Enabled enables Prometheus metrics. When enabled, an additional listener
	// on Addr serves /metrics.
	Enabled bool `mapstructure:"enabled" flag:"metrics-enabled" usage:"enable Prometheus metrics"`

	// Addr is the address for the dedicated metrics listener.
	Addr string `mapstructure:"addr" flag:"metrics-addr" usage:"metrics listener address"`
}

// TracerConfig holds OpenTelemetry tracing settings.
type TracerConfig struct {
	// Enabled enables OpenTelemetry tracing exported over OTLP/gRPC.
	Enabled bool `mapstructure:"enabled" flag:"tracer-enabled" usage:"enable OpenTelemetry tracing"`

	// ServiceName is the service.name reported to the tracing backend.
	ServiceName string `mapstructure:"service_name" flag:"tracer-service-name" usage:"OpenTelemetry service name"`

	// Endpoint is the OTLP/gRPC collector address.
	Endpoint string `mapstructure:"endpoint" flag:"tracer-endpoint" usage:"OTLP/gRPC collector address"`

	// Insecure disables TLS for the OTLP/gRPC connection.
	Insecure bool `mapstructure:"insecure" flag:"tracer-insecure" usage:"disable TLS for OTLP/gRPC"`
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
// (JOBS_), config search paths, tracing service name, and OpenAPI title.
const AppName = "jobs"

// Defaults.
const (
	DefaultAddr              = ":8080"
	DefaultMetricsAddr       = "localhost:9090"
	DefaultRedisAddr         = "localhost:6379"
	DefaultChannelPrefix     = "jobs:sse:"
	DefaultStreamKey         = "jobs:events"
	DefaultStreamMaxLen      = 10000
	DefaultStepDelay         = time.Second
	DefaultTracerServiceName = AppName
	DefaultTracerEndpoint    = "localhost:4317"
)

// ErrHelp is returned by Load when the user passes --help or -h.
var ErrHelp = zcconfig.ErrHelp

// Default returns the configuration used when no file, environment variable,
// or flag overrides a value.
func Default() Config {
	return Config{
		Server: ServerConfig{
			Addr:            DefaultAddr,
			CompressEnabled: true,
		},
		Metrics: MetricsConfig{
			Enabled: true,
			Addr:    DefaultMetricsAddr,
		},
		Tracer: TracerConfig{
			ServiceName: DefaultTracerServiceName,
			Endpoint:    DefaultTracerEndpoint,
		},
		Redis: RedisConfig{
			Addr:          DefaultRedisAddr,
			ChannelPrefix: DefaultChannelPrefix,
		},
		Runner: RunnerConfig{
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

	return cfg, nil
}
