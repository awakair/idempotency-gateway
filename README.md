# Idempotency Gateway

> An HTTP gateway that makes any API idempotent — clients can safely retry
> requests without duplicating the action.

[![CI](https://github.com/awakair/idempotency-gateway/actions/workflows/test.yml/badge.svg)](https://github.com/awakair/idempotency-gateway/actions/workflows/test.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/awakair/idempotency-gateway)](go.mod)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

## Why

Networks are unreliable. When a request times out or a connection drops, the
client doesn't know whether the operation actually happened — so it retries.
For non-idempotent operations like `POST /payments` or `POST /orders`, that
retry can charge a card twice or create a duplicate order.

Ideally idempotency is handled inside the service itself. But often that's not
an option: the service is a legacy system nobody wants to touch, or a
third-party/external API whose code you don't control at all. Rewriting it is
risky or simply impossible — yet the duplicate-request problem is still yours to
solve.

## What it does

**Idempotency Gateway** is a reverse proxy you put in front of your existing
service. Clients attach an `Idempotency-Key` header to their requests; the
gateway guarantees that all retries with the same key return the exact same
response, while the request is executed against your service **at most once**.

- **Safe retries** — repeated requests replay the original response instead of
  re-running the operation.
- **Concurrent-retry protection** — if several copies of the same request arrive
  at once, only one reaches your service; the others wait for and share its result.
- **Fully transparent** — your upstream service needs zero changes; requests
  without an `Idempotency-Key` are simply proxied through.

Example:

```console
# First call reaches the upstream and its response is stored.
$ curl -s -X POST http://localhost:8080/pay \
       -H "Idempotency-Key: order-42" \
       -d '{"amount": 100}'
{"status": "charged", "id": "txn_abc"}

# Any retry with the same key replays that exact response —
# the upstream is never hit again.
$ curl -s -X POST http://localhost:8080/pay \
       -H "Idempotency-Key: order-42" \
       -d '{"amount": 100}'
{"status": "charged", "id": "txn_abc"}
```

## Who it's for

Teams sitting in front of a non-idempotent HTTP service they **can't or won't
modify** — an aging legacy system, or an external/third-party API — but that
still needs safe retries for operations with side effects. The gateway adds
idempotency at the edge, without touching the service behind it.

## Tech stack

- **Go** — the gateway and its CLIs (`gateway`, `migrator`), built with [cobra](https://github.com/spf13/cobra).
- **PostgreSQL** — durable record store, accessed via [pgx](https://github.com/jackc/pgx); schema managed by [goose](https://github.com/pressly/goose) migrations.
- **Redis** — response cache plus Pub/Sub used to coordinate concurrent retries.
- **OpenTelemetry** — traces, metrics and structured logs, exportable to stdout/file/OTLP.
- **Docker** — container images for both the gateway and the migrator.
- **testcontainers-go** + **Ginkgo/Gomega** — integration and acceptance tests against real Postgres and Redis, wired into GitHub Actions CI.

## About the internals

A simplified diagram of three requests carrying the same `Idempotency-Key`:

```mermaid
sequenceDiagram
    participant C1 as Client (req 1)
    participant C2 as Client (req 2)
    participant C3 as Client (req 3)
    participant G as Gateway
    participant DB as Postgres
    participant R as Redis
    participant U as Upstream

    C1->>G: request (Idempotency-Key: K)
    G->>DB: claim key K (INSERT ... ON CONFLICT)
    Note over G,DB: won the race → owns the request
    G->>U: proxy request

    C2->>G: request (Idempotency-Key: K)
    G->>DB: claim key K
    Note over G,DB: key already exists → in progress
    G->>R: SUBSCRIBE result of K

    U-->>G: response
    G->>DB: store response
    G->>R: cache + PUBLISH result of K

    R-->>G: deliver result of K
    G-->>C1: response
    G-->>C2: same response (upstream untouched)

    C3->>G: request (Idempotency-Key: K)
    G->>R: GET cached result of K
    R-->>G: cached response
    G-->>C3: same response (cache hit)
```

Key points about the design:

- **Clean architecture, DDD and SOLID** — the idempotency core (`internal/domain` + the services) is pure business logic that knows nothing about HTTP, Postgres or Redis.
- **Pluggable adapters** — everything external sits behind an interface, so a new transport (e.g. gRPC) or storage backend can be added without touching the idempotency core.
- **Redis cache** — responses are cached with a TTL, so retries are answered without touching Postgres or the upstream.
- **Full observability** — OpenTelemetry traces, metrics and structured logs (exportable to stdout/file/OTLP), plus `/healthz` and `/readyz` probes served on a separate port.

## Running locally

You'll need Go, plus a reachable PostgreSQL and Redis. Both binaries are cobra
CLIs that take one or more `-c` config files (later files override earlier ones,
and both override the built-in [`default_config.yaml`](internal/config/default_config.yaml)).

Apply the migrations, then start the gateway:

```console
$ go run ./cmd/migrator -c config.yaml \
    -m internal/infrastructure/repository/postgres/migrations up
$ go run ./cmd/gateway -c config.yaml
```

The gateway then proxies traffic on `http.addr` and serves `/healthz` / `/readyz`
on `http.health_addr`. Ready-made Docker images for both binaries live under
[`package/`](package/).

### Configuration

A full `config.yaml` with every field explained:

```yaml
http:
  addr: ":8080"                 # address the proxied traffic is served on
  health_addr: ":8081"          # separate address for /healthz and /readyz
  upstream_url: "http://localhost:9000"  # the service being fronted

idempotency_service:
  base_timeout: 30s             # per-request timeout for the upstream call
  cache_ttl: 10m                # how long a stored response stays in the Redis cache

shutdown_timeout: 10s           # grace period for draining on SIGINT/SIGTERM

postgres:
  host: "localhost"             # Postgres host
  port: 5432                    # Postgres port
  user: "gateway"               # Postgres user
  password: "gateway"           # Postgres password
  dbname: "idempotency"         # database name
  sslmode: "disable"            # libpq sslmode: disable | require | verify-full | ...

redis:
  addr: "localhost:6379"        # Redis address host:port
  password: ""                  # Redis password
  db: 0                         # Redis logical database number

telemetry:
  service_name: "idempotency-gateway"  # resource name reported to OTel
  tracing:
    exporter:
      type: "stdout"            # noop | stdout | file | otlp
  metrics:
    exporter:
      type: "stdout"            # noop | stdout | file | otlp
  logging:
    level: "info"               # debug | info | warn | error
    exporter:
      type: "stdout"            # noop | stdout | file | otlp
```

For the `file` and `otlp` exporters add an `exporter.file.path` or
`exporter.otlp.endpoint` under the relevant section.

## Status & caveats

> [!WARNING]
> This is a pet project built for fun, not a
> production-hardened product. Treat it as a portfolio piece rather than
> something to drop in front of real traffic.

In particular, it does **not** handle authorization. An idempotency key is not
scoped to the caller's identity, so anyone who can replay a request can reuse
its key. If, say, an attacker steals an already-expired auth token just to
repeat the exact same request, they could issue it with the same
`Idempotency-Key` and receive the cached result of the original — effectively
reading back a response that wasn't theirs. Proper per-caller scoping of keys is
out of scope here.

