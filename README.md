# zerohttp-example-jobs

[![CI](https://github.com/zerohttp-dev/example-jobs/actions/workflows/test.yaml/badge.svg)](https://github.com/zerohttp-dev/example-jobs/actions/workflows/test.yaml)
[![Coverage Status](https://coveralls.io/repos/github/zerohttp-dev/example-jobs/badge.svg?branch=master)](https://coveralls.io/github/zerohttp-dev/example-jobs?branch=master)

A simulated pipeline runner built with [zerohttp](https://github.com/zerohttp-dev/zerohttp). It demonstrates the [`sse/redis`](https://github.com/zerohttp-dev/contrib) module: Redis Streams as the job event log, SSE replay after `Last-Event-ID`, and Pub/Sub fan-out across replicas.

## Features

- Create simulated jobs, watch their logs and status live, fail them at a chosen step, and cancel them.
- Every job has a topic (`job:<id>`) in a shared Redis Stream. First-time viewers replay the retained history, and reconnecting viewers resume from their `Last-Event-ID` without gaps.
- Two replicas run behind Caddy. A job started on one replica streams to viewers connected to either replica.
- The dashboard refreshes the shared job list every two seconds and on window focus, so jobs created on another replica appear without a page reload.
- Job state and cancellation flags live in Redis, so every replica lists and cancels the same jobs.
- The application metrics registry is backed by OpenTelemetry and shared with the broadcaster, exposing per-instance connections, replay buffer bytes, overflow counters, and publish counters.

## Requirements

- Go 1.27+
- Redis 8+
- Docker and Compose v2 for `make ui`, `make compose-up`, and `make redis-up`

## Quick start

```shell
git clone https://github.com/zerohttp-dev/example-jobs.git
cd example-jobs
make compose-up
```

This builds the image and starts Redis, two app replicas, Caddy, and Grafana LGTM. Open <http://localhost:8080>, start a job, and watch the log panel. Caddy round-robins between the replicas. Open <http://localhost:3000> for the Grafana RED metrics dashboard and to explore logs and traces.

Stop the stack with `make compose-down`.

## Using the UI

The dashboard at <http://localhost:8080> exercises every feature without a CLI:

1. Start a job: enter a name, set the number of steps, and optionally set "Fail at step" to make the simulated pipeline fail there. Click "Start job"; the job is created and its stream opens automatically.
2. Follow a job: select it in the Jobs list. The log panel replays the retained event history, then shows new log lines and status changes live.
3. Cancel a job: while it is queued or running, click "Cancel job". The worker stops at its next step and records a cancelled status.
4. Watch the connection: the status line shows `live`, `reconnecting`, or `done`, along with the last event ID. After a reconnect, the stream resumes from that ID, so no events are lost.
5. Test fan-out: open <http://localhost:8081> and <http://localhost:8082> side by side. Start a job in one tab; it appears in the other tab's Jobs list within two seconds, and selecting it there streams the same log through the other replica.

The Jobs list refreshes every two seconds, and again when the window regains focus, so jobs created by other replicas or browser tabs appear without a page reload.

## Using the API

The same flow from the shell:

```shell
curl -s -X POST localhost:8080/api/jobs \
  -H 'Content-Type: application/json' \
  -d '{"name":"demo","steps":5}'
```

Copy the returned job ID and stream it:

```shell
curl -N localhost:8080/api/jobs/<id>/events
```

A connection without `Last-Event-ID` replays everything retained for that job. Save an `id:` line from the output, reconnect with it, and only later events are sent:

```shell
curl -N -H 'Last-Event-ID: <event-id>' localhost:8080/api/jobs/<id>/events
```

## The stack

`make compose-up` runs `docker compose up --build`. It starts:

| Service | Address | Description |
| --- | --- | --- |
| `caddy` | <http://localhost:8080> | Load balancer in front of both replicas |
| `app1` | <http://localhost:8081> | First replica |
| `app2` | <http://localhost:8082> | Second replica |
| `lgtm` | <http://localhost:3000> | Grafana UI, OTLP collector, Prometheus, Tempo, and Loki |
| `redis` | `localhost:6379` | Shared Pub/Sub and event stream |

Caddy proxies to `app1:8080` and `app2:8080` with `flush_interval -1`, so it forwards SSE events immediately instead of buffering them. Both replicas connect to the same Redis instance, but each has its own in-process workers and local SSE connections.

`make compose-down` stops the containers. Redis has no volume, so job state and event history are discarded when the stack is removed. The `lgtm-data` named volume persists telemetry under `/data`; the stack is intended for local development and demos.

To skip the container image and run the app directly on your machine, use `make ui`. It starts Redis in Docker and runs the server with `go run` on <http://localhost:8080>.

## Proving fan-out

Start a job through `app1`, then open its event stream through `app2`. The log arrives through Redis Pub/Sub even though the worker runs in `app1`:

```shell
curl -s -X POST localhost:8081/api/jobs \
  -H 'Content-Type: application/json' \
  -d '{"name":"fan-out","steps":5}'

curl -N localhost:8082/api/jobs/<id>/events
```

You can also stream through Caddy on port 8080 and run `docker compose stop app1`. The browser reconnects through Caddy to `app2` and the stream replays from the last received event. Stopping `app1` also stops its in-process worker, so its running jobs are marked failed with `worker stopped`.

## Endpoints

| Method | Path | Description |
| --- | --- | --- |
| GET | `/` | Embedded job dashboard |
| GET | `/api/jobs` | List jobs (`?limit=1..100`) |
| POST | `/api/jobs` | Start a job (`name`, optional `steps`, optional `fail_at`) |
| GET | `/api/jobs/{id}` | Get a job |
| POST | `/api/jobs/{id}/cancel` | Request cancellation |
| GET | `/api/jobs/{id}/events` | SSE event stream |
| GET | `/api/openapi.json` | OpenAPI 3.1 document |
| GET | `/livez`, `/readyz`, `/startupz` | Health probes |

## Configuration

Configuration is layered, in increasing priority: a TOML file, environment variables, then command-line flags. See `config.example.toml`.

Environment variables use the `JOBS_` prefix, with dots replaced by underscores: `redis.addr` reads `JOBS_REDIS_ADDR`.

| Variable / flag | Default | Description |
| --- | --- | --- |
| `JOBS_SERVER_BIND_ADDR` / `--bind-addr` | `:8080` | HTTP listen address |
| `JOBS_SERVER_COMPRESS_ENABLED` / `--compress-enabled` | `true` | Compress responses |
| `JOBS_SERVER_MAX_REQUEST_BODY_BYTES` / `--max-request-body-bytes` | `1048576` | Maximum request body size in bytes |
| `JOBS_OTEL_ENABLED` / `--otel-enabled` | `false` | Enable OpenTelemetry logs, metrics, and traces |
| `JOBS_OTEL_SERVICE_NAME` / `--otel-service-name` | `jobs` | OpenTelemetry service name |
| `JOBS_OTEL_PROTOCOL` / `--otel-protocol` | `grpc` | OTLP transport (`grpc` or `http`) |
| `JOBS_OTEL_ENDPOINT` / `--otel-endpoint` | `localhost:4317` | OTLP collector address |
| `JOBS_OTEL_EXPORT_INTERVAL` / `--otel-export-interval` | `5s` | Batch export interval |
| `JOBS_OTEL_INSECURE` / `--otel-insecure` | `false` | Disable TLS for the collector |
| `JOBS_REDIS_ADDR` / `--redis-addr` | `localhost:6379` | Redis address |
| `JOBS_REDIS_PASSWORD` / `--redis-password` | empty | Redis password |
| `JOBS_REDIS_DB` / `--redis-db` | `0` | Redis database |
| `JOBS_REDIS_CHANNEL_PREFIX` / `--redis-channel-prefix` | `jobs:sse:` | Pub/Sub channel prefix |
| `JOBS_RUNNER_DEFAULT_STEPS` / `--job-default-steps` | `5` | Steps when a job create request omits `steps` |
| `JOBS_RUNNER_STEP_DELAY` / `--job-step-delay` | `1s` | Delay between simulated steps |
| `JOBS_RUNNER_STREAM_KEY` / `--job-stream-key` | `jobs:events` | Shared event stream |
| `JOBS_RUNNER_STREAM_MAXLEN` / `--job-stream-maxlen` | `10000` | Approximate stream cap |
| `JOBS_PPROF_ENABLED` / `--pprof-enabled` | `false` | Expose `/debug/pprof` |

## Observability

Logs are always written to stdout as JSON, with `trace_id` and `span_id` added
when a request has an active span. When `otel.enabled` is true, the app also
exports:

- logs over OTLP/gRPC or OTLP/HTTP
- standard OpenTelemetry HTTP server metrics over OTLP/gRPC or OTLP/HTTP,
  including request duration, body sizes, and active requests
- broadcaster and custom application metrics through the OTel-backed
  `metrics.Registry` adapter
- traces over OTLP/gRPC or OTLP/HTTP

Logs, metrics, and traces share the configured export interval. When
`otel.protocol` is `http`, use collector port `4318` instead of the gRPC
default `4317`.

The app does not expose a Prometheus `/metrics` endpoint. `compose.yaml` sends
all three signals from both replicas to Grafana LGTM, which includes an
OpenTelemetry Collector, Prometheus, Tempo, Loki, and Grafana. The compose stack
mounts a custom dashboard provisioning file so only the classic RED metrics
dashboard is loaded at <http://localhost:3000>. Each replica sets
`service.instance.id` to its hostname, so Prometheus keeps the replicas distinct
on the dashboard's `instance` variable while both report `service_name="jobs"`.

## How it works

A worker runs in the replica that created the job. For each log line and status change it:

1. Stores the event in the shared Redis Stream, tagged with `job:<id>`, using `Replayer.Store`.
2. Publishes the stored event to the `job:<id>` topic with the broadcaster.

Viewers call `Broadcaster.WithReplay`. That subscribes before replaying, buffers live events while the history is read, skips events whose IDs were already replayed, and then resumes live delivery. Replay reads the stream in bounded pages, and the stream is trimmed approximately, so a late viewer cannot make one replica read an unbounded history into memory.

An instance subscribes to `job:<id>` in Redis only while it has local viewers for that job. Job state, the newest-first index, and cancellation flags are ordinary Redis keys, so the API replicas share them.

## Development

Start Redis and the app with the dashboard in one command:

```shell
make ui
```

Then open <http://localhost:8080>. Redis stays in the background; stop it with `make redis-down`.

For the full two-replica setup behind Caddy, see [The stack](#the-stack):

```shell
make compose-up
```

Run checks:

```shell
make test
make lint
```

## Limitations

This is a focused SSE/Redis example, not a production job runner:

- Jobs execute in the API process. If a replica is killed without graceful shutdown, its running jobs stay `running` in Redis.
- There is no durable queue, retry policy, or worker lease. A production runner would use a separate worker service with a Redis queue.
- All jobs share one trimmed stream. A burst of new jobs can evict history for older jobs; raise `stream_maxlen` or use a stream per job for durable logs.
- The simulated stages never execute real commands.
- There is no authentication. Do not expose the example publicly.
- `sse/redis` supports standalone Redis, Redis Cluster, and single-shard `redis.Ring`. Multi-shard Ring does not replicate Pub/Sub.

## Project layout

```text
cmd/api/                 # main, dependency wiring, graceful shutdown
internal/api/            # server setup, route wiring, embedded dashboard
internal/api/handlers/    # job handler and route registration
internal/models/         # internal job model, DTOs, and conversions
internal/config/         # TOML/env/flag configuration
internal/jobs/           # worker, SSE stream, Pub/Sub, replay
internal/store/          # Redis job state and cancellation flags
```

## License

MIT License - see [LICENSE](LICENSE) for details.
