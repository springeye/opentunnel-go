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
- Container toolchain: **docker** (Microsoft WSL containers CLI) +
  **docker compose**; multi-stage builds; all Go tooling runs in containers.
  This machine has **no docker/kiri** — never use docker commands.

## Container-only development convention

The host has **no Go toolchain**. Never run `go` on the host; everything goes
through **docker** / **docker compose**.

> Note on the CLI: the machine has two `docker.exe` binaries. The real CLI is
> `C:\Program Files\WSL\docker.exe` (no compose support);
> `~/.local/bin/docker.exe` is a wrapper that also handles `docker compose`.
> Interactive shells reach the wrapper via a pwsh profile function, but
> agent/tool harnesses run with `-NoProfile` where the function does not
> exist and PATH resolves to the real `docker.exe`. Therefore **always invoke
> compose as the standalone `docker compose` command** (or
> `& "$env:USERPROFILE\.local\bin\docker.exe" compose ...`); never bare
> `docker compose` in scripts or agent sessions.

Verified standard commands (docker 3.0.5 / docker compose 0.7.2):

```sh
# Image build (base images must exist locally first, see network notes;
# the Dockerfile accepts a GOPROXY build arg — required on this network):
docker build --build-arg GOPROXY=https://proxy.golang.org,direct -t opentunnel-go:dev .

# Tests/vet: run a long-lived test container (docker compose cannot, see below).
# One-time setup — named module/build caches so downloads are reused:
docker volume create opentunnel-go-mod-cache
docker volume create opentunnel-go-build-cache
$repo=$PWD.Path
docker run -d --name opentunnel-test --entrypoint sleep `
  -v "${repo}:/app" `
  -v opentunnel-go-mod-cache:/go/pkg/mod `
  -v opentunnel-go-build-cache:/root/.cache/go-build `
  -e CGO_ENABLED=0 -e GOPROXY=https://proxy.golang.org,direct -w /app `
  golang:1.27-alpine infinity

docker exec opentunnel-test go vet ./...    # vet
docker exec opentunnel-test go test ./...   # tests
docker rm -f opentunnel-test       # when done

# Run the server (equivalent of the compose `server` service):
docker run -d --name opentunnel-server `
  -p 127.0.0.1:8080:8080 -p 127.0.0.1:8443:8443 `
  -v "${PWD}\data:/data" opentunnel-go:dev
docker logs opentunnel-server               # inspect
docker rm -f opentunnel-server     # stop
```

**docker compose limitation:** docker compose 0.7.2 validates the *whole*
compose file before any operation and rejects anonymous volumes
(`client` service, `/home/ot/.local/share`), so even
`docker compose up -d test` or `up -d server` fails. That is why the
canonical commands above are plain `docker run`. `--profile` does not
bypass the check either. The docker-compose.yml files stay unchanged —
they remain correct for real docker users.

The admin console is off by default in dev (`ADMIN_LISTEN` defaults to
`off`; prod compose ships it on `:9090` with 9090 published). To enable
it in dev, add `-e ADMIN_LISTEN=:9090 -p 127.0.0.1:9090:9090` to the
`docker run` above; the console listens on container port 9090 and
authenticates with accounts — the first visit to `/setup` creates the
admin (M9; there is no ADMIN_TOKEN anymore).

### Network / proxy notes (verified 2026-12)

- Host internet access requires a proxy: `HTTP_PROXY`/`HTTPS_PROXY` =
  `http://127.0.0.1:8888`.
- The docker engine does **not** use the host proxy env for docker.io
  pulls; `host.docker.internal` does not resolve, and the host proxy is
  not reachable from containers (connection refused) or the VM bridge.
- **Registry pulls:** docker.io images fail (timeout). Pull from the
  registry-mirror mirror and retag:
  ```sh
  docker pull alpine:3.21
  docker pull golang:1.27-alpine
  docker tag alpine:3.21 alpine:3.21
  docker tag golang:1.27-alpine golang:1.27-alpine
  ```
- **ghcr.io pulls work** with the host proxy env set in the shell:
  `$env:HTTPS_PROXY="http://127.0.0.1:8888"; docker pull ghcr.io/...`.
- **Containers have direct outbound internet** (no proxy needed):
  Go modules download fine with `GOPROXY=https://proxy.golang.org,direct`
  (set as env in the test container / as build arg for `docker build`).
  proxy.golang.org itself is unreachable directly.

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
# docker compose --profile does NOT work here (anonymous-volume validation
# blocks the whole file); start Pebble manually:
$repo=$PWD.Path
$env:HTTPS_PROXY="http://127.0.0.1:8888"   # needed to pull the ghcr images once
docker pull ghcr.io/letsencrypt/pebble:latest
docker pull ghcr.io/letsencrypt/pebble-challtestsrv:latest
docker network create opentunnel-acme
docker run -d --name challtestsrv --network opentunnel-acme `
  -p 127.0.0.1:8055:8055 --entrypoint /app ghcr.io/letsencrypt/pebble-challtestsrv:latest `
  -dnsserver :8053 -management :8055 -http01 "" -https01 "" -tlsalpn01 "" -doh ""
docker run -d --name pebble --network opentunnel-acme `
  -p 127.0.0.1:14000:14000 `
  -v "${repo}\pebble-config-eab.json:/test/config/pebble-config-eab.json" `
  -v "${repo}\testdata\pebble-tls-cert.pem:/certs/pebble-tls-cert.pem" `
  -v "${repo}\testdata\pebble-tls-key.pem:/certs/pebble-tls-key.pem" `
  --entrypoint /app ghcr.io/letsencrypt/pebble:latest `
  -config /test/config/pebble-config-eab.json -dnsserver challtestsrv:8053

# Start the test container as above (Container-only development convention),
# then join the acme network with aliases matching the compose service names:
docker network connect --link pebble:pebble --link challtestsrv:challtestsrv `
  opentunnel-acme opentunnel-test
docker exec `
  -e PEBBLE_URL=https://pebble:14000/dir `
  -e CHALLTESTSRV_URL=http://challtestsrv:8055 `
  -e ACME_CA_BUNDLE=/app/testdata/pebble-tls-cert.pem `
  opentunnel-test go test ./internal/acme/ -run TestPebble -count=1 -v

# stop them afterwards
docker rm -f pebble; docker rm -f challtestsrv
docker network remove opentunnel-acme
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
| M11       | Settings page (config summary, manual server-certificate reissue via jobs.RequestRenewal), reconfiguration wizard (/reconfigure, prefilled, keep-empty credential merge, domain-change warning), CA presets (LE production/staging, ZeroSSL EAB, custom) with acme_eab_* config fields, admin-gated reconfigure status | done |
| M12       | Jobs list enrichment (schema v6 directory column, domain column, CA-environment badge, done-job expiry, client-side relative times, expandable full-detail rows, always-on 3s polling with expansion kept) and the tunnel detail page's matching certificate block (shared template define) | done |

## Commits

- English Conventional Commits (`feat:`, `fix:`, `docs:`, `ci:`, `chore:`, `refactor:`, `test:`).
- **Never `git push` without explicit user approval.** No remote is configured in M0.
- **Never commit real user information.** Domains, IPs, DNS provider
  names with real accounts, account IDs, keys, tokens, and emails must
  never appear in a commit (including in history). Use environment
  variables or neutral placeholders (`tunnel.example.com`,
  `example-key`) instead. Self-check the diff for such information
  before every commit.
