# zerohttp-example-jobs

[![CI](https://github.com/zerohttp-dev/example-jobs/actions/workflows/test.yaml/badge.svg)](https://github.com/zerohttp-dev/example-jobs/actions/workflows/test.yaml)
[![Coverage Status](https://coveralls.io/repos/github/zerohttp-dev/example-jobs/badge.svg?branch=master)](https://coveralls.io/github/zerohttp-dev/example-jobs?branch=master)

A simulated pipeline runner built with [zerohttp](https://github.com/zerohttp-dev/zerohttp). It demonstrates the [`sse/redis`](https://github.com/zerohttp-dev/contrib) module: Redis Streams as the job event log, SSE replay after `Last-Event-ID`, and Pub/Sub fan-out across replicas.

## What it shows

- Create simulated jobs, watch their logs and status live, fail them at a chosen step, and cancel them.
- Every job has a topic (`job:<id>`) in a shared Redis Stream. First-time viewers replay the retained history, and reconnecting viewers resume from their `Last-Event-ID` without gaps.
- Two replicas run behind Caddy. A job started on one replica streams to viewers connected to either replica.
- The dashboard refreshes the shared job list every two seconds and on window focus, so jobs created on another replica appear without a page reload.
- Job state and cancellation flags live in Redis, so every replica lists and cancels the same jobs.
- The application metrics registry is shared with the broadcaster, exposing per-instance connections, replay buffer bytes, overflow counters, and publish counters.

While zerohttp v2 is unreleased, clone `zerohttp`, `config`, and `contrib` next
to this repository and run `make workspace` before the Go targets. Set
`ZEROHTTP_DIR`, `CONFIG_DIR`, and `CONTRIB_DIR` to use different locations.

## Quick start

```shell
git clone https://github.com/zerohttp-dev/example-jobs.git
cd example-jobs
make stack
```

This builds the image and starts Redis, two app replicas, and Caddy. Open <http://localhost:8080>, start a job, and watch the log panel. Caddy round-robins between the replicas.

Stop the stack with `make stack-down`.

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

`make stack` is a shortcut for `docker compose up --build`. It starts:

| Service | Address | Description |
| --- | --- | --- |
| `caddy` | <http://localhost:8080> | Load balancer in front of both replicas |
| `app1` | <http://localhost:8081> | First replica (metrics at <http://localhost:9091/metrics>) |
| `app2` | <http://localhost:8082> | Second replica (metrics at <http://localhost:9092/metrics>) |
| `redis` | `localhost:6379` | Shared Pub/Sub and event stream |

Caddy proxies to `app1:8080` and `app2:8080` with `flush_interval -1`, so it forwards SSE events immediately instead of buffering them. Both replicas connect to the same Redis instance, but each has its own in-process workers and local SSE connections.

`make stack-down` stops the containers. Redis has no volume, so job state and event history are discarded when the stack is removed.

To skip the container image and run the app directly on your machine, use `make ui`. It starts Redis in Docker and runs the server with `go run` on <http://localhost:8080>.

While zerohttp v2 is unreleased, the compose build needs the local checkouts
inside the build context. Clone `zerohttp`, `config`, and `contrib` into
`.deps/` (`.deps/zerohttp`, `.deps/config`, `.deps/contrib`), then generate the
workspace with relative paths before starting the stack:

```shell
make workspace ZEROHTTP_DIR=./.deps/zerohttp CONFIG_DIR=./.deps/config CONTRIB_DIR=./.deps/contrib
make stack
```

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
| POST | `/api/jobs` | Start a job (`name`, optional `steps`, optional `failAt`) |
| GET | `/api/jobs/{id}` | Get a job |
| POST | `/api/jobs/{id}/cancel` | Request cancellation |
| GET | `/api/jobs/{id}/events` | SSE event stream |
| GET | `/api/openapi.json` | OpenAPI 3.1 document |
| GET | `/livez`, `/readyz`, `/startupz` | Health probes |
| GET | `/metrics` | Prometheus metrics (default `:9090`; `9091` and `9092` per replica in the stack) |

## Configuration

Configuration is layered, in increasing priority: a TOML file, environment variables, then command-line flags. See `config.example.toml`.

Environment variables use the `JOBS_` prefix, with dots replaced by underscores: `redis.addr` reads `JOBS_REDIS_ADDR`.

| Variable / flag | Default | Description |
| --- | --- | --- |
| `JOBS_SERVER_ADDR` / `--addr` | `:8080` | HTTP listen address |
| `JOBS_SERVER_COMPRESS_ENABLED` / `--compress-enabled` | `true` | Compress responses |
| `JOBS_METRICS_ENABLED` / `--metrics-enabled` | `true` | Serve Prometheus metrics |
| `JOBS_METRICS_ADDR` / `--metrics-addr` | `localhost:9090` | Metrics listener address |
| `JOBS_REDIS_ADDR` / `--redis-addr` | `localhost:6379` | Redis address |
| `JOBS_REDIS_PASSWORD` / `--redis-password` | empty | Redis password |
| `JOBS_REDIS_DB` / `--redis-db` | `0` | Redis database |
| `JOBS_REDIS_CHANNEL_PREFIX` / `--redis-channel-prefix` | `jobs:sse:` | Pub/Sub channel prefix |
| `JOBS_RUNNER_STEP_DELAY` / `--job-step-delay` | `1s` | Delay between simulated steps |
| `JOBS_RUNNER_STREAM_KEY` / `--job-stream-key` | `jobs:events` | Shared event stream |
| `JOBS_RUNNER_STREAM_MAXLEN` / `--job-stream-maxlen` | `10000` | Approximate stream cap |
| `JOBS_TRACER_ENABLED` / `--tracer-enabled` | `false` | Enable OpenTelemetry tracing |
| `JOBS_PPROF_ENABLED` / `--pprof-enabled` | `false` | Expose `/debug/pprof` |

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
make stack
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
cmd/api/            # main, dependency wiring, graceful shutdown
internal/api/       # handlers, models, routes, embedded dashboard
internal/config/    # TOML/env/flag configuration
internal/jobs/      # worker, SSE stream, Pub/Sub, replay
internal/store/     # Redis job state and cancellation flags
```
