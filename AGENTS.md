# AGENTS.md

Instructions for coding agents working on **opentunnel-go**.

## Project overview

opentunnel-go is a single-binary Go reimplementation of the
[anomalyco/opentunnel](https://github.com/anomalyco/opentunnel) blind-TLS
tunnel server (originally Rust). Differences from upstream: SQLite instead of
MySQL, Docker-based deployment, and full interop with the official client.
The protocol source of truth is the upstream `docs/protocol.md`.

## Stack

- Go 1.27, stdlib only (no testify; tests use plain `testing`).
- SQLite via `modernc.org/sqlite` (pure Go, CGO disabled).
- Docker multi-stage builds; all Go tooling runs in containers.

## Container-only development convention

The host has **no Go toolchain**. Never run `go` on the host; everything goes
through Docker:

```sh
docker compose run --rm test go test ./...   # tests
docker compose run --rm test go vet ./...    # vet
task race                                    # tests with -race (needs CGO: the compose test service
                                             # defaults to CGO_ENABLED=0; task race enables it and
                                             # installs gcc/musl-dev in the container)
docker build -t opentunnel-go:dev .  # build image
docker compose up -d server                  # run
docker compose down                          # stop
docker compose --profile debug up -d debug   # delve on :2345
```

If `task` (go-task) is installed on the host, the same commands are:
`task test / vet / build / up / down / logs / debug`.

Install go-task if missing: `scoop install go-task` or `winget install Task.Task`.

### Network / proxy notes

- Host internet access requires a proxy: `HTTP_PROXY`/`HTTPS_PROXY` =
  `http://127.0.0.1:8888`.
- Container network: `docker pull` works directly (via registry mirror).
  The `test` service reaches the Go module proxy directly; if it ever fails,
  uncomment `HTTPS_PROXY: http://host.docker.internal:8888` in the `test`
  service environment, and pass `--build-arg HTTP_PROXY=http://host.docker.internal:8888`
  to `docker build` (the Dockerfiles accept `HTTP_PROXY` build args).

## Configuration

Environment variables (flag equivalents exist, flags win):
`OPENTUNNEL_DOMAIN` (default `localhost`), `TLS_LISTEN` (`:8443`, the SNI
relay), `HTTP_LISTEN` (`:8080`, `off` disables), `HTTP_MODE` (`serve` or
`redirect`; `redirect` answers /health and 301s everything else to HTTPS —
compose keeps `serve` for local development, upstream production runs
`redirect`), `LOG_LEVEL` (`info`), `LOG_FORMAT` (`json`|`text`),
`DATABASE_FILE` (`./data/opentunnel.db`), `ISSUER` (only `local`),
`TLS_CERT_FILE` + `TLS_KEY_FILE` (explicit API-domain certificate; both or
neither, wins over the local CA), `LOCAL_CA_FILE`
(`./data/local-ca.pem`, where the local CA certificate is written),
`LOCAL_CA_VALIDITY_DAYS` (`90`, validity of locally signed certificates,
clamped to at least 45 so renewals never land in the past),
`CONNECTION_IDLE_TIMEOUT_MS` (`900000`, reset a carried connection quiet
this long both ways), `HALF_CLOSE_TIMEOUT_MS` (`60000`, the other
direction must move this long once either has ended),
`CREATE_RATE_PER_HOUR` / `CREATE_RATE_BURST` (`30` / `10`, tunnels one
client address — IPv6 by /64 — may create; `0` disables),
`ISSUANCE_RATE_PER_DAY` / `ISSUANCE_RATE_BURST` (`5` / `5`, new
certificates — a bind with a new CSR — one tunnel may request; `0`
disables), `ISSUANCE_BACKLOG_LIMIT` (`200`, while more certificates are
in the `issuing` queue, create and new binds answer 503; `0` disables),
`TRUSTED_PROXY_RANGES` (`off`, CIDRs whose `CF-Connecting-IP` names the
client; unset or `off` trusts none and uses the TCP peer address),
`BUFFERED_BYTES_LIMIT` (`268435456`, bytes of connection data held in
memory at once).

## Milestones

| Milestone | Scope                                    | Status |
|-----------|------------------------------------------|--------|
| M0        | Skeleton: config, logging, store, /health, Docker, CI | done |
| M1        | HTTP API (tunnel CRUD, certificate binding, error contract) + upstream vectors (names, api-retry) | done |
| M2        | Bridge WebSocket (attach/ping/open/end/reset, frame limits) + control/frames vectors | done |
| M3        | SNI relay on :8443 + local CA issuer (certificate signing to ready) + HTTP_MODE=redirect | done |
| M4        | Rate limits, backpressure budgets, idle/half-close timeouts | done |
| M5        | End-to-end smoke with official CLI in container + full English README | todo |

## Commits

- English Conventional Commits (`feat:`, `fix:`, `docs:`, `ci:`, `chore:`, `refactor:`, `test:`).
- **Never `git push` without explicit user approval.** No remote is configured in M0.
