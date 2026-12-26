package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// isolate runs the test in a temporary working directory and HOME so no
// developer config file is picked up, and clears variables that influence
// Load.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)

	for _, key := range []string{
		"CONFIG",
		"SERVER_BIND_ADDR", "SERVER_COMPRESS_ENABLED", "SERVER_MAX_REQUEST_BODY_BYTES", "SERVER_SHUTDOWN_TIMEOUT",
		"OTEL_ENABLED", "OTEL_SERVICE_NAME", "OTEL_PROTOCOL", "OTEL_ENDPOINT",
		"OTEL_EXPORT_INTERVAL", "OTEL_INSECURE", "PPROF_ENABLED",
		"REDIS_ADDR", "REDIS_PASSWORD", "REDIS_DB", "REDIS_CHANNEL_PREFIX",
		"RUNNER_DEFAULT_STEPS", "RUNNER_STEP_DELAY", "RUNNER_STREAM_KEY", "RUNNER_STREAM_MAXLEN",
	} {
		t.Setenv(envName(key), "")
	}

	return dir
}

// envName returns the environment variable name for a config key suffix.
func envName(key string) string {
	return strings.ToUpper(AppName) + "_" + key
}

// withArgs replaces os.Args so Load only sees the given flags instead of the
// test binary's flags.
func withArgs(t *testing.T, flags ...string) {
	t.Helper()
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	os.Args = append([]string{AppName}, flags...)
}

func writeConfig(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadDefaults(t *testing.T) {
	isolate(t)
	withArgs(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.BindAddr != DefaultBindAddr {
		t.Errorf("BindAddr = %q, want %q", cfg.Server.BindAddr, DefaultBindAddr)
	}
	if cfg.Server.MaxRequestBodyBytes != DefaultMaxRequestBodyBytes {
		t.Errorf("MaxRequestBodyBytes = %d, want %d", cfg.Server.MaxRequestBodyBytes, DefaultMaxRequestBodyBytes)
	}
	if cfg.Server.ShutdownTimeout != DefaultShutdownTimeout {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.Server.ShutdownTimeout, DefaultShutdownTimeout)
	}
	if cfg.OTel.ServiceName != DefaultOTelService {
		t.Errorf("OTelServiceName = %q, want %q", cfg.OTel.ServiceName, DefaultOTelService)
	}
	if cfg.OTel.Protocol != DefaultOTelProtocol {
		t.Errorf("OTelProtocol = %q, want %q", cfg.OTel.Protocol, DefaultOTelProtocol)
	}
	if cfg.OTel.Endpoint != DefaultOTelEndpoint {
		t.Errorf("OTelEndpoint = %q, want %q", cfg.OTel.Endpoint, DefaultOTelEndpoint)
	}
	if cfg.OTel.ExportInterval != DefaultOTelExportInterval {
		t.Errorf("OTelExportInterval = %v, want %v", cfg.OTel.ExportInterval, DefaultOTelExportInterval)
	}
	if !cfg.Server.CompressEnabled {
		t.Error("CompressEnabled = false, want true")
	}
	if cfg.OTel.Enabled || cfg.OTel.Insecure || cfg.Pprof.Enabled {
		t.Errorf("OTelEnabled = %t, OTelInsecure = %t, PprofEnabled = %t, want all false",
			cfg.OTel.Enabled, cfg.OTel.Insecure, cfg.Pprof.Enabled)
	}
	if cfg.Redis.Addr != DefaultRedisAddr || cfg.Redis.ChannelPrefix != DefaultChannelPrefix {
		t.Errorf("Redis = %+v, want defaults", cfg.Redis)
	}
	if cfg.Runner.Steps != DefaultSteps || cfg.Runner.StepDelay != DefaultStepDelay || cfg.Runner.StreamKey != DefaultStreamKey ||
		cfg.Runner.StreamMaxLen != DefaultStreamMaxLen {
		t.Errorf("Runner = %+v, want defaults", cfg.Runner)
	}
}

func TestLoadFile(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, "config.toml", `
[server]
bind_addr = "127.0.0.1:7777"
shutdown_timeout = "10s"
compress_enabled = false
max_request_body_bytes = 2048

[otel]
enabled = true
service_name = "jobs-api"
protocol = "http"
endpoint = "collector:4318"
export_interval = "15s"
insecure = true

[pprof]
enabled = true

[redis]
addr = "redis.internal:6380"
password = "secret"
db = 2
channel_prefix = "example:sse:"

[runner]
default_steps = 7
step_delay = "250ms"
stream_key = "example:events"
stream_maxlen = 500
`)
	withArgs(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.BindAddr != "127.0.0.1:7777" {
		t.Errorf("BindAddr = %q", cfg.Server.BindAddr)
	}
	if cfg.Server.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 10s", cfg.Server.ShutdownTimeout)
	}
	if cfg.Server.CompressEnabled {
		t.Error("CompressEnabled = true, want false")
	}
	if cfg.Server.MaxRequestBodyBytes != 2048 {
		t.Errorf("MaxRequestBodyBytes = %d, want 2048", cfg.Server.MaxRequestBodyBytes)
	}
	if !cfg.OTel.Enabled || !cfg.OTel.Insecure ||
		cfg.OTel.ServiceName != "jobs-api" || cfg.OTel.Protocol != "http" ||
		cfg.OTel.Endpoint != "collector:4318" || cfg.OTel.ExportInterval != 15*time.Second {
		t.Errorf("otel config = %+v", cfg.OTel)
	}
	if !cfg.Pprof.Enabled {
		t.Error("PprofEnabled = false, want true")
	}
	if cfg.Redis.Addr != "redis.internal:6380" || cfg.Redis.Password != "secret" ||
		cfg.Redis.DB != 2 || cfg.Redis.ChannelPrefix != "example:sse:" {
		t.Errorf("redis config = %+v", cfg.Redis)
	}
	if cfg.Runner.Steps != 7 || cfg.Runner.StepDelay != 250*time.Millisecond || cfg.Runner.StreamKey != "example:events" ||
		cfg.Runner.StreamMaxLen != 500 {
		t.Errorf("runner config = %+v", cfg.Runner)
	}
}

func TestLoadFileFromHomeConfig(t *testing.T) {
	dir := isolate(t)
	homeConfig := filepath.Join(dir, ".config", AppName)
	if err := os.MkdirAll(homeConfig, 0o700); err != nil {
		t.Fatalf("create home config dir: %v", err)
	}
	writeConfig(t, homeConfig, "config.toml", "[server]\nbind_addr = \"127.0.0.1:4444\"\n")
	withArgs(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.BindAddr != "127.0.0.1:4444" {
		t.Errorf("BindAddr = %q", cfg.Server.BindAddr)
	}
}

func TestLoadExplicitFileFromFlag(t *testing.T) {
	dir := isolate(t)
	path := writeConfig(t, dir, "custom.toml", "[server]\nbind_addr = \"127.0.0.1:6666\"\n")
	withArgs(t, "--config", path)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.BindAddr != "127.0.0.1:6666" {
		t.Errorf("BindAddr = %q", cfg.Server.BindAddr)
	}
}

func TestLoadExplicitFileFromEnv(t *testing.T) {
	dir := isolate(t)
	path := writeConfig(t, dir, "custom.toml", "[server]\nbind_addr = \"127.0.0.1:5555\"\n")
	t.Setenv(envName("CONFIG"), path)
	withArgs(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.BindAddr != "127.0.0.1:5555" {
		t.Errorf("BindAddr = %q", cfg.Server.BindAddr)
	}
}

func TestLoadEnvOverridesFile(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, "config.toml", `
[server]
bind_addr = "127.0.0.1:7777"
compress_enabled = false
`)
	t.Setenv(envName("SERVER_BIND_ADDR"), "127.0.0.1:9999")
	t.Setenv(envName("SERVER_COMPRESS_ENABLED"), "true")
	t.Setenv(envName("SERVER_MAX_REQUEST_BODY_BYTES"), "4096")
	withArgs(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.BindAddr != "127.0.0.1:9999" {
		t.Errorf("BindAddr = %q, want env value", cfg.Server.BindAddr)
	}
	if !cfg.Server.CompressEnabled {
		t.Error("CompressEnabled = false, want env value true")
	}
	if cfg.Server.MaxRequestBodyBytes != 4096 {
		t.Errorf("MaxRequestBodyBytes = %d, want env value 4096", cfg.Server.MaxRequestBodyBytes)
	}
}

func TestLoadFlagsOverrideEnvAndFile(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, "config.toml", `
[server]
bind_addr = "127.0.0.1:7777"

[otel]
enabled = false
service_name = "file-service"
protocol = "grpc"
endpoint = "file:4317"
export_interval = "5s"
insecure = false

[pprof]
enabled = false
`)
	t.Setenv(envName("SERVER_BIND_ADDR"), "127.0.0.1:9999")
	t.Setenv(envName("SERVER_MAX_REQUEST_BODY_BYTES"), "4096")
	t.Setenv(envName("SERVER_SHUTDOWN_TIMEOUT"), "15s")
	t.Setenv(envName("RUNNER_DEFAULT_STEPS"), "7")
	t.Setenv(envName("OTEL_SERVICE_NAME"), "env-service")
	t.Setenv(envName("OTEL_PROTOCOL"), "grpc")
	t.Setenv(envName("OTEL_ENDPOINT"), "env:4317")
	t.Setenv(envName("OTEL_EXPORT_INTERVAL"), "10s")
	t.Setenv(envName("PPROF_ENABLED"), "true")
	withArgs(t,
		"--bind-addr", "127.0.0.1:4444",
		"--max-request-body-bytes=8192",
		"--shutdown-timeout", "20s",
		"--job-default-steps=9",
		"--otel-enabled=true",
		"--otel-service-name", "flag-service",
		"--otel-protocol", "http",
		"--otel-endpoint", "flag:4318",
		"--otel-export-interval", "20s",
		"--otel-insecure=true",
		"--pprof-enabled=false",
	)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.BindAddr != "127.0.0.1:4444" {
		t.Errorf("BindAddr = %q, want flag value", cfg.Server.BindAddr)
	}
	if cfg.Server.ShutdownTimeout != 20*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 20s", cfg.Server.ShutdownTimeout)
	}
	if cfg.Server.MaxRequestBodyBytes != 8192 {
		t.Errorf("MaxRequestBodyBytes = %d, want flag value 8192", cfg.Server.MaxRequestBodyBytes)
	}
	if cfg.Runner.Steps != 9 {
		t.Errorf("Runner.Steps = %d, want flag value 9", cfg.Runner.Steps)
	}
	if !cfg.OTel.Enabled || !cfg.OTel.Insecure ||
		cfg.OTel.ServiceName != "flag-service" || cfg.OTel.Protocol != "http" ||
		cfg.OTel.Endpoint != "flag:4318" || cfg.OTel.ExportInterval != 20*time.Second {
		t.Errorf("otel config = %+v", cfg.OTel)
	}
	if cfg.Pprof.Enabled {
		t.Error("PprofEnabled = true, want flag value false")
	}
}

func TestLoadHelp(t *testing.T) {
	isolate(t)
	withArgs(t, "--help")

	_, err := Load()
	if !errors.Is(err, ErrHelp) {
		t.Fatalf("Load error = %v, want ErrHelp", err)
	}
}

func TestLoadRejectsInvalidBool(t *testing.T) {
	isolate(t)
	t.Setenv(envName("OTEL_ENABLED"), "not-a-bool")
	withArgs(t)

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "otel.enabled") {
		t.Fatalf("Load error = %v, want otel.enabled parse error", err)
	}
}

func TestLoadRejectsNonPositiveShutdownTimeout(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, "config.toml", "[server]\nshutdown_timeout = \"0s\"\n")
	withArgs(t)

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "shutdown_timeout") {
		t.Fatalf("Load error = %v, want shutdown_timeout error", err)
	}
}

func TestLoadRejectsNonPositiveMaxRequestBodyBytes(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			dir := isolate(t)
			writeConfig(t, dir, "config.toml", "[server]\nmax_request_body_bytes = "+value+"\n")
			withArgs(t)

			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "max_request_body_bytes") {
				t.Fatalf("Load error = %v, want max_request_body_bytes error", err)
			}
		})
	}
}

func TestLoadRejectsInvalidDefaultSteps(t *testing.T) {
	for _, value := range []string{"0", "21"} {
		t.Run(value, func(t *testing.T) {
			dir := isolate(t)
			writeConfig(t, dir, "config.toml", "[runner]\ndefault_steps = "+value+"\n")
			withArgs(t)

			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "default_steps") {
				t.Fatalf("Load error = %v, want default_steps error", err)
			}
		})
	}
}

func TestLoadRejectsNonTOMLFile(t *testing.T) {
	isolate(t)
	withArgs(t, "--config", "config.json")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), ".toml") {
		t.Fatalf("Load error = %v, want .toml extension error", err)
	}
}

func TestLoadRejectsMissingExplicitFile(t *testing.T) {
	dir := isolate(t)
	withArgs(t, "--config", filepath.Join(dir, "missing.toml"))

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "read config file") {
		t.Fatalf("Load error = %v, want read error", err)
	}
}
