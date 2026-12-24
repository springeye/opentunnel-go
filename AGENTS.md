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

The admin console is off by default in dev compose (`ADMIN_LISTEN`
defaults to `off`; prod compose ships it on `:9090` with 9090
published). To enable it in dev, set the variable in your shell before
`up` (pwsh: `$env:ADMIN_LISTEN=":9090"`), then
`docker compose up -d server`; the console listens on container port
9090 and authenticates with accounts — the first visit to `/setup`
creates the admin (M9; there is no ADMIN_TOKEN anymore). The compose
`ports` stay 8080/8443 — when host access is needed, add
`-p 9090:9090` (e.g. `docker compose run --rm -p 9090:9090 server` or an
override file) rather than changing the compose file.

If `task` (go-task) is installed on the host, the same commands are:
`task test / vet / build / up / down / logs / debug`.

Install go-task if missing: `scoop install go-task` or `winget install Task.Task`.

### Building on hosts where the Docker CLI is kiri

On this machine the `docker` CLI is the kiri alternative client (0.3.4),
not the stock one. The compose build path (`docker compose build` or
`docker compose up --build`, i.e. compose v5.8's bake path) pushes the
build result to kiri's embedded load registry, and that endpoint fails
reliably with 502 on Windows (a blob HEAD request fails over the named
pipe and the daemon logs nothing). Setting `COMPOSE_BAKE=false` does not
help — compose v5.8 ignores it.

Therefore:

- Always build the image with `docker build -t opentunnel-go:dev .`
  (or `docker buildx build --load`); plain `docker build` uses the tarball
  import path, which never touches the broken endpoint and is stable in
  practice.
- Start the stack with `docker compose up -d --no-build`.
- Never use `docker compose build` or `docker compose up --build`.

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
`DATABASE_FILE` (`./data/opentunnel.db`), `ISSUER` (`local` (the insecure
test CA) or `acme` (standard RFC 8555 issuance)),
`TLS_CERT_FILE` + `TLS_KEY_FILE` (explicit API-domain certificate; both or
neither, wins over the issuer), `LOCAL_CA_FILE`
(`./data/local-ca.pem`, where the local CA certificate is written; `local` only),
`LOCAL_CA_VALIDITY_DAYS` (`90`, validity of locally signed certificates,
clamped to at least 45 so renewals never land in the past),
`CONNECTION_IDLE_TIMEOUT_MS` (`900000`, reset a carried connection quiet
this long both ways), `HALF_CLOSE_TIMEOUT_MS` (`60000`, the other
direction must move this long once either has ended),
`CREATE_RATE_PER_HOUR` / `CREATE_RATE_BURST` (`30` / `10`, tunnels one
client address — IPv6 by /64 — may create; `0` disables),
`ISSUANCE_RATE_PER_DAY` / `ISSUANCE_RATE_BURST` (`5` / `5`, new
certificates — a bind with a new CSR — one tunnel may request; `0`
disables), `ISSUANCE_BACKLOG_LIMIT` (`200`, while more pending
certificate jobs exist — the jobs table's `pending` rows, upstream's
counting source since M7: previously the tunnels.issuing column —
create and new binds answer 503; `0` disables; under `ISSUER=local`
there are no jobs and the limit never trips),
`TRUSTED_PROXY_RANGES` (`off`, CIDRs whose `CF-Connecting-IP` names the
client; unset or `off` trusts none and uses the TCP peer address),
`BUFFERED_BYTES_LIMIT` (`268435456`, bytes of connection data held in
memory at once), `ADMIN_LISTEN` (`off` in dev, `:9090` in prod compose,
the admin console's own port — `off` removes the console entirely;
M9: it authenticates with accounts, the setup wizard creates the
first admin on first visit, `opentunnel-server reset user` is the
password-recovery CLI), `CONFIG_FILE` (default `config.json` next to
the database file; written by the setup wizard, mode 0600; priority:
explicit env vars > non-empty config file values > defaults, flags
above all; startup logs "configuration loaded from config file" when
it applies), `LOG_RING_LEVEL` (`info`, minimum level
the admin console's in-memory log ring records; the stderr log follows
`LOG_LEVEL` unchanged).

ACME configuration (used with `ISSUER=acme`): `ACME_URL` (default the
Let's Encrypt production directory
`https://acme-v02.api.letsencrypt.org/directory`), `ACME_EMAIL`
(required, the account contact), `ACME_EAB_KID` + `ACME_EAB_HMAC_KEY`
(external account binding, e.g. for ZeroSSL; given together),
`ACME_ACCOUNT_KEY_JWK` (the account's P-256 private JWK; when unset one
is generated and stored in the database so the same account is reused),
`ACME_CA_BUNDLE` (extra PEM roots for the ACME server's endpoint, e.g.
Pebble's), `ACME_DNS_PROPAGATION_TIMEOUT_MS` (`10000`, wait for public
resolvers to see the TXT records; `0` skips),
`ACME_POLL_INTERVAL_MS` (`5000`, pause between authorization and order
polls), `DNS_PROVIDER` (`cloudflare` | `dnspod` | `aliyun` | `route53`
| `huawei` | `exec` | `challtestsrv`),
`DNS_HOOK` (required with `exec`: an executable run as
`<hook> create|delete <name> <value>`), `CHALLTESTSRV_URL`
(required with `challtestsrv`: pebble-challtestsrv's management URL),
`CLOUDFLARE_ZONE_ID` + `CLOUDFLARE_API_TOKEN` (required with
`cloudflare`; the Cloudflare provider is LIVE-UNTESTED — no real
credentials were available, see README),
`DNSPOD_ID` + `DNSPOD_KEY` (required with `dnspod`: a DNSPod token's
ID and key; verified with real credentials, Let's Encrypt
production, 2026-12),
`ALIYUN_ACCESS_KEY_ID` + `ALIYUN_ACCESS_KEY_SECRET` (required with
`aliyun`: an AccessKey pair; LIVE-UNTESTED, see README),
`AWS_ACCESS_KEY_ID` + `AWS_SECRET_ACCESS_KEY` (+ optional
`AWS_SESSION_TOKEN`, and `AWS_ROUTE53_HOSTED_ZONE_ID`) required with
`route53` (LIVE-UNTESTED, see README),
`HUAWEI_ACCESS_KEY` + `HUAWEI_SECRET_KEY` (+ `HUAWEI_ZONE_ID`)
required with `huawei` (LIVE-UNTESTED, see README),
`ISSUANCE_CONCURRENCY` (`4`, ACME orders at once; one slot is kept for
renewals), `ISSUANCE_RETRY_DELAY_MS` (`15000`, delay before the second
attempt; doubles per attempt with jitter, capped at an hour; transient
failures retry until one day after the job was queued, permanent ones
fail at once, unknown ones three times).

### Pebble tests

The ACME end-to-end tests run against Pebble with external account
binding and DNS-01 through pebble-challtestsrv (both images are
distroless, so the endpoint certificate and the EAB config come from
the repo: `testdata/pebble-tls-*` and `pebble-config-eab.json`):

```sh
docker compose --profile acme-test up -d pebble challtestsrv
docker compose run --rm \
  -e PEBBLE_URL=https://pebble:14000/dir \
  -e CHALLTESTSRV_URL=http://challtestsrv:8055 \
  -e ACME_CA_BUNDLE=/app/testdata/pebble-tls-cert.pem \
  test go test ./internal/acme/ -run TestPebble -count=1 -v
docker compose --profile acme-test down   # stop them afterwards
```

Without `PEBBLE_URL`/`CHALLTESTSRV_URL` set, the tests skip (the
TEST_DATABASE_URL pattern). CI runs Pebble on the host network and the
tests execute there too.

## Milestones

| Milestone | Scope                                    | Status |
|-----------|------------------------------------------|--------|
| M0        | Skeleton: config, logging, store, /health, Docker, CI | done |
| M1        | HTTP API (tunnel CRUD, certificate binding, error contract) + upstream vectors (names, api-retry) | done |
| M2        | Bridge WebSocket (attach/ping/open/end/reset, frame limits) + control/frames vectors | done |
| M3        | SNI relay on :8443 + local CA issuer (certificate signing to ready) + HTTP_MODE=redirect | done |
| M4        | Rate limits, backpressure budgets, idle/half-close timeouts | done |
| M5        | End-to-end smoke with official CLI in container + full English README | done |
| M6        | Standard ACME issuance (RFC 8555): client, DNS providers, durable jobs, Pebble end-to-end tests | done |
| M7        | Web admin console: auth, dashboard, tunnel operations, jobs, export, log ring, live monitor; backlog from pending jobs | done |
| M8        | Built-in DNS providers (DNSPod, Aliyun, Route53, Huawei) for ACME DNS-01, sharing the existing exec/challtestsrv ones | done |
| M9        | Account auth (admin/operator/viewer, PBKDF2), web setup wizard writing data/config.json + self-restart, reset user CLI, prod compose admin on :9090 | done |
| M10       | Admin console i18n (zh-CN/en, cookie + header switch), UI redesign (design-system CSS, sidebar shell), certificate flow feedback (wizard steps, apply progress poller, jobs auto-refresh, toasts), role-gated actions hidden | done |

## Commits

- English Conventional Commits (`feat:`, `fix:`, `docs:`, `ci:`, `chore:`, `refactor:`, `test:`).
- **Never `git push` without explicit user approval.** No remote is configured in M0.
- **Never commit real user information.** Domains, IPs, DNS provider
  names with real accounts, account IDs, keys, tokens, and emails must
  never appear in a commit (including in history). Use environment
  variables or neutral placeholders (`tunnel.example.com`,
  `example-key`) instead. Self-check the diff for such information
  before every commit.
