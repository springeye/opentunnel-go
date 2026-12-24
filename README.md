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

Differences from the upstream server: SQLite instead of MySQL and
Docker-based deployment. ACME issuance (`ISSUER=acme`, RFC 8555 with
DNS-01) is supported — see the [ACME section](#standard-acme-issuance-issueracme);
the Cloudflare DNS provider there is written against the upstream
implementation but still awaits verification with real credentials.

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

In production you can also disable the plaintext port entirely
(`HTTP_LISTEN=off`), serving nothing but the TLS relay on `:8443`.
Trade-off: the image `HEALTHCHECK` probes
`http://127.0.0.1:8080/health`, so with `HTTP_LISTEN=off` the container
reports unhealthy unless you override the healthcheck (for example to
a TLS probe against `:8443`). The recommended production setup is
`HTTP_MODE=redirect` with 8080 kept bound **inside** the container
(for the healthcheck) but not published — that is what
`docker-compose.prod.yml` does.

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
  `dnspod` (DNSPod's traditional API, token ID + key — **verified
  with real credentials**, Let's Encrypt production, 2026-12),
  `aliyun` (Aliyun DNS, an AccessKey pair — **LIVE-UNTESTED**),
  `route53` (AWS Route 53, an AccessKey pair + hosted zone ID —
  **LIVE-UNTESTED**),
  `huawei` (Huawei Cloud DNS, an AK/SK pair + zone ID —
  **LIVE-UNTESTED**),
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

#### Let's Encrypt staging

For debugging, start against Let's Encrypt's staging directory — its
rate limits are generous and nothing real is at stake, but the
certificates are **not trusted by browsers**:

```sh
ISSUER=acme \
ACME_URL=https://acme-staging-v02.api.letsencrypt.org/directory \
ACME_EMAIL=you@example.com \
DNS_PROVIDER=cloudflare \
CLOUDFLARE_ZONE_ID=your-zone-id \
CLOUDFLARE_API_TOKEN=your-token \
./opentunnel-server
```

The web wizard has the same option as a preset on the email & CA
step ("Let's Encrypt (staging — test)") that writes `acme_url` into
`data/config.json`; the setup status page and the console badge the
state as staging while it applies. Switching between staging and
production — or to another CA entirely (ZeroSSL, custom) via the same
dropdown or the reconfiguration wizard — means rewriting the
configuration and re-issuing: an account and certificates from one
directory are not valid in the other.

### CSR requirements

A certificate bind's CSR must satisfy the provisioning-key rules of
the protocol (see upstream `docs/protocol.md`):

- The key must be **ECDSA P-256**, signed with **ECDSA-SHA256**.
  Ed25519 and RSA keys are rejected.
- The name must be `<tunnel-id>.<domain>` or its wildcard
  `*.<tunnel-id>.<domain>`. Custom tunnel names are not supported —
  the server assigns a random hostname at tunnel creation, and the
  CSR's name must match it.

Generate a matching key and CSR:

```sh
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 \
  -nodes -keyout tunnel-key.pem -out tunnel.csr \
  -subj "/CN=<tunnel-id>.<domain>"
```

## Configuration

All configuration is environment variables; matching CLI flags exist and
win when both are set. The setup wizard additionally writes
`data/config.json` (M9, see the admin console section below).

**Priority** (highest first): explicitly set CLI flags > explicitly set
environment variables > non-empty values in the config file > built-in
defaults. The config file holds only the items the wizard collects
(domain, issuer, ACME email, DNS provider and its credentials, the
ACME directory/EAB fields, admin listen address); it is mode 0600
because it holds DNS credentials.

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
| `ISSUANCE_BACKLOG_LIMIT` | `200` | While more pending certificate jobs exist, create and bind answer 503; `0` disables |
| `ADMIN_LISTEN` | `off` | Admin console listen address; `off` removes the console entirely (see the Admin console section). Prod compose defaults to `:9090` |
| `CONFIG_FILE` | `config.json` next to the database file | Setup wizard configuration file (M9) |
| `LOG_RING_LEVEL` | `info` | Minimum level the admin console's in-memory log ring records (the stderr log follows `LOG_LEVEL` unchanged) |
| `TRUSTED_PROXY_RANGES` | `off` | CIDRs whose `CF-Connecting-IP` names the client; unset/off trusts none and uses the TCP peer address |
| `BUFFERED_BYTES_LIMIT` | `268435456` | Bytes of connection data held in memory at once |
| `ACME_URL` | Let's Encrypt production | ACME directory URL (`acme` only) |
| `ACME_EMAIL` | unset | ACME account contact (required with `acme`) |
| `ACME_EAB_KID` / `ACME_EAB_HMAC_KEY` | unset | External account binding (ZeroSSL); given together |
| `ACME_ACCOUNT_KEY_JWK` | unset | The account's P-256 private JWK; generated and stored when unset |
| `ACME_CA_BUNDLE` | unset | Extra PEM roots for the ACME server's endpoint (Pebble) |
| `ACME_DNS_PROPAGATION_TIMEOUT_MS` | `10000` | Wait for public resolvers to see the TXT records; `0` skips |
| `ACME_POLL_INTERVAL_MS` | `5000` | Pause between authorization/order polls |
| `DNS_PROVIDER` | `cloudflare` | `cloudflare`, `dnspod` (verified with real credentials), `aliyun`, `route53`, `huawei` (those four LIVE-UNTESTED), `exec` (a hook executable), or `challtestsrv` (Pebble's test DNS) |
| `DNS_HOOK` | unset | With `exec`: executable run as `<hook> create|delete <name> <value>` |
| `CHALLTESTSRV_URL` | unset | With `challtestsrv`: pebble-challtestsrv management URL |
| `CLOUDFLARE_ZONE_ID` / `CLOUDFLARE_API_TOKEN` | unset | Required with the Cloudflare provider |
| `DNSPOD_ID` / `DNSPOD_KEY` | unset | Required with the DNSPod provider (a DNSPod token's ID and key) |
| `ALIYUN_ACCESS_KEY_ID` / `ALIYUN_ACCESS_KEY_SECRET` | unset | Required with the Aliyun provider (an AccessKey pair) |
| `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` (+ `AWS_SESSION_TOKEN`, `AWS_ROUTE53_HOSTED_ZONE_ID`) | unset | Required with the Route 53 provider (an AccessKey pair, optional session token, and the hosted zone ID) |
| `HUAWEI_ACCESS_KEY` / `HUAWEI_SECRET_KEY` (+ `HUAWEI_ZONE_ID`) | unset | Required with the Huawei provider (an AK/SK pair and the zone ID) |
| `ISSUANCE_CONCURRENCY` | `4` | ACME orders at once; one slot kept for renewals |
| `ISSUANCE_RETRY_DELAY_MS` | `15000` | Delay before the second issuance attempt; doubles with jitter, capped at an hour |

## Admin console (ADMIN_LISTEN)

The server ships a small web management console on its own port.
`ADMIN_LISTEN` defaults to `off`, and with `off` the console does not
exist at all — no listener, no routes. Production compose defaults to
`:9090` with the port published; dev compose keeps it off:

```sh
ADMIN_LISTEN=:9090 ./opentunnel-server
```

### Accounts and the setup wizard (M9)

There is no shared token. The console authenticates with **username +
password** accounts (PBKDF2-HMAC-SHA256, 210k rounds, random salt;
minimum length 8) in three roles:

| Role | Permissions |
| --- | --- |
| `admin` | everything, including creating and deleting accounts |
| `operator` | create/delete/renew tunnels; view dashboard, jobs, logs, live monitor, export |
| `viewer` | read-only (dashboard, jobs, logs, live monitor, export) |

First visit: with **zero accounts**, every console page redirects to
`/setup`. There you create the first account — it becomes the
`admin`. Afterwards `/setup` is permanently closed (404) unless every
account is deleted again.

Right after the account step the **setup wizard** collects (for
browser-only NAS/panel deployments, no shell needed):

1. the public domain,
2. the DNS provider (cloudflare / dnspod / aliyun / route53 / huawei
   / exec) and its credential fields, shown per provider,
3. the ACME contact email,
4. a confirmation summary.

A four-step indicator shows where you are and what is done, submit
buttons show a spinner while the request runs, and validation errors
appear inline with the reason.

Apply writes `data/config.json` (mode 0600) and the server
**re-executes itself** with the new configuration; the apply page
then follows the progress live (configuration saved → restarting →
issuing → issued, polling `/setup/status/json`; it keeps retrying
through the restart's dead window and says so instead of going
blank), and the public `/setup/status` page reports the certificate
state until it is ready (with the expiry). Choosing "Skip" keeps the
insecure local test CA — `local` needs zero configuration and never
uses the wizard.

Under Docker Compose, `docker-compose.yml` forwards `ADMIN_LISTEN`
from your shell (default off; pwsh:
`$env:ADMIN_LISTEN=":9090"`); production compose ships it on with
9090 published.

Sign in at `http://<host>:9090/login`. The session is a random
HttpOnly `SameSite=Lax` cookie backed by an in-memory table (24 h
sliding expiry); every form carries a per-session CSRF token and all
responses carry `X-Frame-Options: DENY`,
`X-Content-Type-Options: nosniff` and `Cache-Control: no-store`.

### Interface language and look (M10)

The console speaks **English and Simplified Chinese**; the default is
Chinese. Switch with the 中文 / English control in the page head
(stored in an `admin_lang` cookie). Every page shares one design
system (sidebar navigation, cards, semantic state badges — green
ready/online, amber issuing/pending, red failed — and inline alerts).
Actions the current role cannot perform are not rendered at all.
Write operations answer with a toast (green success, red failure with
the reason) and busy buttons show a spinner; the jobs page refreshes
itself every few seconds whenever it is open.

### Settings, reissue and reconfiguration (M11)

The **Settings** page (`/settings`, admin only — operator and viewer
never see the nav item or the page) shows the effective configuration:
the public domain, the issuer mode, the certificate authority
(production/staging badge), the DNS provider, the stored server
certificate with its expiry, and whether `config.json` was applied at
startup. It offers two actions:

- **Reissue the certificate now** — orders a fresh certificate for
  the API domain through the job queue (`POST /settings/reissue`,
  audited). The current certificate keeps serving until the new one
  is installed at job completion, so a reissue never interrupts
  service. Needs `ISSUER=acme` (the local test CA and explicit
  certificate files have nothing to reissue); starting twice while a
  job is already in flight answers "already pending".
- **Reconfigure the server** — the same four-step wizard as the
  first-run setup, under `/reconfigure`, prefilled with the current
  `config.json` values. Credential fields are never echoed back:
  configured ones show "already configured — leave empty to keep",
  and an empty submit keeps the stored value. Apply rewrites the
  config file (anything the wizard does not collect, like
  `admin_listen`, survives), audits the change, restarts the server,
  and the progress page — admin-gated this time, sign in again after
  the restart and you land right back on it — follows the same
  saved → restarting → issuing → ready/failed states.

The certificate-authority step replaces the old staging checkbox with
a **CA preset dropdown**:

| Preset | Writes |
| --- | --- |
| Let's Encrypt (production) — default | clears `acme_url` / EAB |
| Let's Encrypt (staging — test) | `acme_url` = the LE staging directory |
| ZeroSSL | `acme_url` = ZeroSSL's ACME directory, requires **EAB Key ID** + **EAB HMAC key** (generate them in the ZeroSSL console under Dashboard → Developers → ACME) |
| Custom | your own `acme_url` (https://), EAB optional |

Switching CAs re-registers the ACME account with the new directory on
restart (ACME accounts are per directory; the account key is reused,
registration is never skipped). Existing certificates stay valid but
renewals then go through the new CA.

Changing the **domain** is the one-way door the wizard warns about on
the review page: tunnels live under `<random>.<domain>`, so a new
domain invalidates every existing tunnel hostname and its DNS records
— clients must create new tunnels afterwards.

### Managing accounts

Admins manage operator/viewer accounts on the `/users` page (no open
registration). Lost the admin password? Use the CLI inside the
container (NAS panels usually have a "container command" box):

```sh
opentunnel-server reset user                # list accounts
opentunnel-server reset user -yes admin     # delete one account
opentunnel-server reset user -all -yes      # delete all: wizard reopens
```

With zero accounts left, the next console visit opens the setup
wizard and the first registration is the new admin. The command
shares the SQLite store safely (WAL + busy timeout), but stopping the
server first (`docker compose stop server`) is the cleanest
procedure.

<!-- screenshot: placeholder — dashboard at / with the tunnel table and top cards -->

What it does:

- **Dashboard** (`/`): one row per tunnel — hostname, live state,
  certificate state badge (challenge / issuing / renewing / ready /
  failed) with the ready expiry, attached-bridge flag, claimed routes,
  created and last-connected times — plus the top cards (tunnels
  online, active connections, pending jobs, rate-limited events).
- **Tunnel page** (`/tunnel/{id}`): certificate details (ID, state,
  chain summary and expiry), CSR identifiers, the tunnel's live bridge
  sessions and carried connections with per-direction byte counts, the
  raw record JSON, and the operations **Renew now** (forces one
  renewal of the stored CSR — re-signed in-process under
  `ISSUER=local`, a `renew` job under `acme`) and **Delete** (a
  second-confirmation page; soft-deletes the tunnel and closes its
  live bridges, exactly like the API's `DELETE`).
- **Create** (`/tunnels/new`): same logic as the API's
  `POST /api/tunnel`; the token is shown **once** on the success page.
- **Jobs** (`/jobs`): the durable issuance jobs — leading with the
  certificate's domains (the API domain for server jobs), each row
  badged with the CA environment the job was ordered against
  (production / staging / ZeroSSL / custom, recorded on the job row
  since M12), the certificate expiry once issued, and the next retry
  as a relative time. Clicking a row expands the full error, exact
  timestamps (created / last attempt / next retry), certificate ID,
  tunnel ID and attempts. The page refreshes itself every few
  seconds while open. The tunnel detail page shows the same
  certificate information through the shared detail block.
- **Export** (`/export`): every stored record as JSONL — the same
  shape the upstream admin export produces, one `StoredTunnel` per
  line — as an attachment download.
- **Logs** (`/logs`): the in-memory ring buffer (1000 entries at
  `LOG_RING_LEVEL`, default info) with level filtering and incremental
  tailing. The stderr log's `LOG_LEVEL`/`LOG_FORMAT` are unchanged;
  the ring is a bypass subscription.
- **Live** (`/live`): a per-second chart of active connections and
  throughput (bytes/s), counters for carried bytes, connection
  opens/closes, resets by reason (client I/O, visitor stall, idle
  timeout, backlog) and job outcomes.

Keep the port firewalled: the accounts are the only thing between the
Internet and tunnel administration. The console is served over plain
HTTP — put it behind a TLS-terminating proxy on a real deployment.

## Known-compatible ACME CAs

The ACME client is standard RFC 8555 with DNS-01 and optional external
account binding, so any conformant CA should work. Verified against
Pebble end-to-end; the table below reflects the public CAs' free
offerings as of **2026-12-23**. Free-tier terms change over time —
check each CA's site. The automated tests only cover Pebble; using a
real CA needs a domain and DNS credentials to verify.

| CA | EAB | Max validity | Notes |
| --- | --- | --- | --- |
| Let's Encrypt | not required | 90 d | Default `ACME_URL` (`https://acme-v02.api.letsencrypt.org/directory`) |
| ZeroSSL | required | 90 d | `ACME_URL=https://acme.zerossl.com/v2/DV90` |
| Google Trust Services | required | 90 d | `https://dv.acme-v02.api.pki.goog/directory` |
| Buypass Go SSL | required | 180 d | `https://api.buypass.com/acme/directory` |
| ssl.com | required | 90 d | |
| Actalis | not required | 90 d | Free tier aimed at Italian customers |
| Sectigo / DigiCert / GlobalSign / Entrust | varies | varies | Commercial ACME on paid SKUs |
| step-ca / HashiCorp Vault PKI / EJBCA | n/a | your policy | Self-hosted standard ACME: point `ACME_URL` at it and trust the private root via `OPENTUNNEL_CA_CERT` |

## Differences from upstream

- **SQLite** (`modernc.org/sqlite`, pure Go) instead of MySQL.
- **No** mesh (multiple regions), analytics, or website. The admin
  console (below) replaces the upstream admin API and export.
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
