# opentunnel-go

A single-binary Go reimplementation of the
[anomalyco/opentunnel](https://github.com/anomalyco/opentunnel) blind-TLS
tunnel server. It is fully interoperable with the official clients: the Rust
CLI, the `@opentunnel/client` SDK, and the hosted service's own protocol.

A blind-TLS tunnel gives a device behind NAT a public HTTPS URL without ever
seeing the traffic. The device (the *client*) holds the tunnel's private key
and terminates TLS locally; the server only relays encrypted records:

```text
visitor                          server                       your machine
   |                               |                               |
   |  TLS SNI: app.<id>.localhost  |                               |
   |  -------------------------->  :8443  SNI relay picks tunnel   |
   |                               |  --- open conn over WS --->   bridge
   |                               |                               |  TLS handshake
   |                               |     <== encrypted bytes ==>   |  (blind to server)
   |                               |                               |
   |                               |                          local app :4096
```

Differences from the upstream server: SQLite instead of MySQL, Docker-based
deployment, and no ACME issuer yet (`ISSUER` only supports `local`).

## Quick start

```sh
docker compose up -d server
curl http://localhost:8080/health
```

Point the official CLI at it (from the upstream repository) and expose a
local application on port 4096:

```sh
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

The CLI prints the route URL, `https://<route>.<id>.localhost:8443`. Most
systems resolve `*.localhost` to loopback, so a visitor works without any
DNS setup:

```sh
curl --resolve '<route>.<id>.localhost:8443:127.0.0.1' \
  --cacert data/local-ca.pem \
  https://<route>.<id>.localhost:8443/
```

## Official client interoperability

The server speaks the same protocol as `anomalyco/opentunnel` (see
upstream `docs/protocol.md`): provisioning over the HTTP API with a
client-generated P-256 key and CSR, certificate signing by the local CA, and
one bridge WebSocket per client session using the `opentunnel`
subprotocol at `/api/tunnel/:id/connect`.

With `HTTP_MODE=serve` (the compose default), the plaintext API on `:8080`
serves the whole app, which is the upstream local-development convention:
set `OPENTUNNEL_API=http://localhost:8080` and trust
`data/local-ca.pem` via `--ca-cert` (or `OPENTUNNEL_CA_CERT`). For production
on a real domain, map `:443` to `:8443`, keep `HTTP_MODE=redirect` (it
answers `/health` and 301s everything else to HTTPS), and use ACME —
see the next section.

## Standard ACME issuance (ISSUER=acme)

With `ISSUER=acme` the server issues certificates through standard
RFC 8555 ACME with DNS-01 challenges — tested end-to-end against
[Pebble](https://github.com/letsencrypt/pebble) with external account
binding, and written against the upstream Rust server's client, so it
works with Let's Encrypt and ZeroSSL:

```sh
# Let's Encrypt (production directory is the default ACME_URL)
ISSUER=acme \
ACME_EMAIL=you@example.com \
DNS_PROVIDER=cloudflare \
CLOUDFLARE_ZONE_ID=your-zone-id \
CLOUDFLARE_API_TOKEN=your-token \
./opentunnel-server
```

```sh
# ZeroSSL (external account binding required)
ISSUER=acme \
ACME_URL=https://acme.zerossl.com/v2/DV90 \
ACME_EMAIL=you@example.com \
ACME_EAB_KID=your-key-id \
ACME_EAB_HMAC_KEY=your-hmac-key \
DNS_PROVIDER=exec \
DNS_HOOK=/usr/local/bin/dns-hook \
./opentunnel-server
```

- The ACME account key is a P-256 private JWK: preset
  `ACME_ACCOUNT_KEY_JWK` to keep the same CA account across
  deployments, or leave it unset and one is generated and stored in
  the database on first use.
- DNS providers (`DNS_PROVIDER`): `cloudflare` (the zone's REST API —
  **LIVE-UNTESTED**: written against the upstream provider line by
  line, but no real credentials were available to exercise it),
  `exec` (`DNS_HOOK` is run as `<hook> create|delete <name> <value>`;
  both operations must be idempotent), or `challtestsrv`
  (`CHALLTESTSRV_URL`, Pebble's test DNS). The server waits up to
  `ACME_DNS_PROPAGATION_TIMEOUT_MS` (10 s, `0` skips) for public
  resolvers to see each challenge record.
- Issuance runs in durable jobs (a two-minute lease per job, the
  runner extending it while the order runs), so a restart resumes
  where it stopped. Transient failures (timeouts, 5xx, 429 with
  Retry-After, bad nonces, pending authorizations) retry with
  exponential backoff and jitter until one day after the job was
  queued (`ISSUANCE_RETRY_DELAY_MS`, 15 s base, at most an hour
  apart); permanent ones (a rejected identifier, a bad CSR, missing
  configuration) fail at once; anything unrecognized gets three
  attempts (`ISSUANCE_CONCURRENCY`, 4 — one slot kept for renewals).
- Renewals fire 30 days before expiry for tunnels active in the last
  90 days, spread over a day so certificates issued together do not
  renew together.
- The API domain's own certificate goes through the same jobs and is
  renewed like a tunnel's; `TLS_CERT_FILE`/`TLS_KEY_FILE` still win.
- `ISSUER=local` keeps signing everything with the insecure local
  test CA — for development and the end-to-end smoke test only.

## Configuration

All configuration is environment variables; matching CLI flags exist and
win when both are set.

| Variable | Default | Meaning |
| --- | --- | --- |
| `OPENTUNNEL_DOMAIN` | `localhost` | Tunnel domain; `<route>.<id>.<domain>` hostnames |
| `TLS_LISTEN` | `:8443` | SNI relay listen address |
| `HTTP_LISTEN` | `:8080` | HTTP API listen address (`off` disables) |
| `HTTP_MODE` | `serve` | `serve` (whole app on this port) or `redirect` (`/health` stays 200, rest 301 to HTTPS) |
| `LOG_LEVEL` | `info` | Log verbosity |
| `LOG_FORMAT` | `json` | `json` (one object per line) or `text` |
| `DATABASE_FILE` | `./data/opentunnel.db` | SQLite database path |
| `ISSUER` | `local` | Certificate issuer: `local` (insecure test CA, development) or `acme` (standard RFC 8555, see above) |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | unset | Explicit API-domain certificate; both or neither, wins over the issuer |
| `LOCAL_CA_FILE` | `./data/local-ca.pem` | Where the local CA certificate is written (`local` only) |
| `LOCAL_CA_VALIDITY_DAYS` | `90` | Locally signed certificate validity, clamped to at least 45 |
| `CONNECTION_IDLE_TIMEOUT_MS` | `900000` | Reset a carried connection quiet this long both ways |
| `HALF_CLOSE_TIMEOUT_MS` | `60000` | The other direction must move this long once either has ended |
| `CREATE_RATE_PER_HOUR` / `CREATE_RATE_BURST` | `30` / `10` | Tunnel creations per client address (IPv6 by /64); `0` disables |
| `ISSUANCE_RATE_PER_DAY` / `ISSUANCE_RATE_BURST` | `5` / `5` | New certificates (binds with a new CSR) per tunnel; `0` disables |
| `ISSUANCE_BACKLOG_LIMIT` | `200` | While more certificates are `issuing`, create and bind answer 503; `0` disables |
| `TRUSTED_PROXY_RANGES` | `off` | CIDRs whose `CF-Connecting-IP` names the client; unset/off trusts none and uses the TCP peer address |
| `BUFFERED_BYTES_LIMIT` | `268435456` | Bytes of connection data held in memory at once |
| `ACME_URL` | Let's Encrypt production | ACME directory URL (`acme` only) |
| `ACME_EMAIL` | unset | ACME account contact (required with `acme`) |
| `ACME_EAB_KID` / `ACME_EAB_HMAC_KEY` | unset | External account binding (ZeroSSL); given together |
| `ACME_ACCOUNT_KEY_JWK` | unset | The account's P-256 private JWK; generated and stored when unset |
| `ACME_CA_BUNDLE` | unset | Extra PEM roots for the ACME server's endpoint (Pebble) |
| `ACME_DNS_PROPAGATION_TIMEOUT_MS` | `10000` | Wait for public resolvers to see the TXT records; `0` skips |
| `ACME_POLL_INTERVAL_MS` | `5000` | Pause between authorization/order polls |
| `DNS_PROVIDER` | `cloudflare` | `cloudflare` (LIVE-UNTESTED), `exec` (a hook executable), or `challtestsrv` (Pebble's test DNS) |
| `DNS_HOOK` | unset | With `exec`: executable run as `<hook> create|delete <name> <value>` |
| `CHALLTESTSRV_URL` | unset | With `challtestsrv`: pebble-challtestsrv management URL |
| `CLOUDFLARE_ZONE_ID` / `CLOUDFLARE_API_TOKEN` | unset | Required with the Cloudflare provider |
| `ISSUANCE_CONCURRENCY` | `4` | ACME orders at once; one slot kept for renewals |
| `ISSUANCE_RETRY_DELAY_MS` | `15000` | Delay before the second issuance attempt; doubles with jitter, capped at an hour |

## Differences from upstream

- **SQLite** (`modernc.org/sqlite`, pure Go) instead of MySQL.
- **No** mesh (multiple regions), analytics, admin API, export, or website.
- **No PROXY protocol on the ingress**: `TRUSTED_PROXY_RANGES` defaults to
  `off` and `CF-Connecting-IP` is ignored unless trusted ranges are set.
  Routes themselves still support client-side `--proxy-protocol`.
- **Docker-based** development and deployment; the host needs no Go
  toolchain.

## Development

Everything runs in containers — never run `go` on the host:

```sh
docker compose run --rm test sh -c "go vet ./... && go test ./... -count=1 -timeout 300s"
docker compose run --rm -e CGO_ENABLED=1 test sh -c \
  "apk add --no-cache gcc musl-dev >/dev/null 2>&1 && go test -race ./... -count=1 -timeout 600s"
docker build -t opentunnel-go:dev .
docker compose up -d server
```

With [go-task](https://github.com/go-task/task) installed, the same commands
are `task test / vet / build / up / down / logs / debug` (`task race` runs
the race build). The conformance vectors from upstream `docs/protocol.md`
live in `spec/` and are exercised by the tests.

### End-to-end smoke with the official CLI

`e2e/smoke.sh` runs the official Rust CLI (v0.7.0) in a container against
this server, provisions a tunnel, attaches, and fetches the echo page
through the visitor path. Fetch the Linux x64 CLI binary first (kept out of
git via `.gitignore`):

```sh
gh release download v0.7.0 -R anomalyco/opentunnel \
  -p 'opentunnel-linux-x64.tar.gz' -D e2e
tar -xzf e2e/opentunnel-linux-x64.tar.gz -C e2e
sh e2e/smoke.sh
```

## License

MIT — see [LICENSE](LICENSE).
