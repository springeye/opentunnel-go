# Production deployment guide

Production instance: domain `tunnel.example.com`, DNS hosted at your DNS provider
Deployed with `docker-compose.prod.yml` (see its header comment
for the relationship to the development `docker-compose.yml` — use it
standalone, do not stack the two files).

## First deployment

Two paths, both browser-first since M9:

### With the setup wizard (recommended, no shell editing)

```sh
# 1. Build and start — the wizard handles the rest
docker compose -f docker-compose.prod.yml up -d --build server

# 2. Open http://<host>:9090/ in a browser
```

The console has no accounts yet, so you land on the **setup wizard**:
create the admin account (it is the first registration), then fill in
the domain, the DNS provider with its credentials and the ACME email.
Apply writes `data/config.json` and the server restarts itself; the
`/setup/status` page shows the certificate being issued and, once
ready, its expiry.

**Testing tip:** pick "Let's Encrypt (staging — test)" on the email &
CA step to issue against the Let's Encrypt **staging** directory —
its rate limits are generous, so retrying a flaky DNS setup is
painless, but the certificates are not trusted by browsers. Switching
to production afterwards means re-applying the configuration (the
wizard rewrites `data/config.json`) and re-issuing the certificates.
While staging applies, the status page badges it as a test
environment.

### Changing the configuration later (M11)

Everything the wizard collects can be changed afterwards from the
console: sign in as an **admin**, open **Settings** (`/settings`) and
use **Reconfigure the server**. The wizard comes prefilled with the
current values; credential fields stay empty ("already configured —
leave empty to keep") so secrets never echo back, and empty submits
keep the stored values. Apply rewrites `data/config.json`, audits the
change and restarts the server; after signing in again you land on
the progress page (saved → restarting → issuing → ready/failed).

The email & CA step doubles as the **certificate-authority switch**:
the preset dropdown covers Let's Encrypt production and staging,
**ZeroSSL** (paste the EAB Key ID and HMAC key from the ZeroSSL
console, Dashboard → Developers → ACME; the directory URL is set
automatically) and any custom ACME directory. Switching CAs
re-registers the ACME account with the new directory on restart;
existing certificates stay valid, renewals go through the new CA.

**Changing the domain** invalidates every existing tunnel hostname —
tunnels live under `<random>.<domain>`, so the old hostnames and
their DNS records stop applying. Existing tunnels keep their records,
but clients must create new tunnels under the new domain. The review
page repeats this warning before you apply.

**Reissuing the server certificate**: Settings also has a manual
**Reissue the certificate now** button (`ISSUER=acme` only) — useful
after a CA switch or a revoked certificate. It orders through the job
queue and never interrupts serving: the old certificate stays live
until the new one is installed.

### With environment variables (the classic path)

```sh
# 1. Build and start
$env:ISSUER="acme"; $env:ACME_EMAIL="you@example.com"
$env:CLOUDFLARE_ZONE_ID="<zone-id>"; $env:CLOUDFLARE_API_TOKEN="<token>"
docker compose -f docker-compose.prod.yml up -d --build server

# 2. Watch the logs until the API-domain certificate is issued
docker compose -f docker-compose.prod.yml logs -f server
```

Explicitly set environment variables **win over** `data/config.json`
(the config file wins over built-in defaults), so env vars and the
wizard's file can coexist — the file only fills the unset variables.

The ACME DNS-01 challenge is created through the DNS provider
configured with `DNS_PROVIDER` and its credential variables — see
"DNS provider credentials" below. The wizard's credential fields map
one to one onto those variables.

## DNS provider credentials

`DNS_PROVIDER` picks the provider; its credentials come from the
environment (each has matching CLI flags, see README's configuration
table). Where the credentials come from, in one line each:

- `cloudflare`: `CLOUDFLARE_ZONE_ID` + `CLOUDFLARE_API_TOKEN` — the
  zone ID is on the domain's overview page in the Cloudflare
  dashboard; the token is created under "My Profile → API Tokens"
  (Zone:DNS:Edit for the zone).
- `dnspod`: `DNSPOD_ID` + `DNSPOD_KEY` — a DNSPod token's ID and key,
  created in the DNSPod console under "API Token".
- `aliyun`: `ALIYUN_ACCESS_KEY_ID` + `ALIYUN_ACCESS_KEY_SECRET` — an
  AccessKey pair created in the Alibaba Cloud console under "RAM
  AccessKeys" (give it AliyunDNSFullAccess or scoped DNS permissions).
- `route53`: `AWS_ACCESS_KEY_ID` + `AWS_SECRET_ACCESS_KEY` (+ optional
  `AWS_SESSION_TOKEN`) and `AWS_ROUTE53_HOSTED_ZONE_ID` — an IAM user
  or role key with Route 53 change permissions; the hosted zone ID is
  shown on the zone's detail page in the Route 53 console.
- `huawei`: `HUAWEI_ACCESS_KEY` + `HUAWEI_SECRET_KEY` (+ `HUAWEI_ZONE_ID`)
  — an access key (AK/SK) from the Huawei Cloud console under "My
  Credentials → Access Keys" with DNS permissions; the zone ID is on
  the public zone's detail page in the DNS console.
- `exec`: `DNS_HOOK` — your own executable, run as
  `<hook> create|delete <name> <value>`; no cloud credentials.
- `challtestsrv`: `CHALLTESTSRV_URL` — Pebble's test DNS; no real
  credentials.

All four built-in cloud providers (`cloudflare`, `dnspod`, `aliyun`,
`route53`, `huawei`) were **LIVE-UNTESTED** at launch: implemented and
covered by API-mock unit tests, never exercised with real credentials.
`dnspod` has since been **verified with real credentials** (Let's
Encrypt production, 2026-12, both the API-domain and tunnel certificate
paths). The rest (`cloudflare`, `aliyun`, `route53`, `huawei`) remain
untested with real credentials — verify with a throwaway zone before
relying on them in production.

### DNS-01 troubleshooting

- If the logs show `DNS challenge records were not visible before the
  propagation timeout`, the `ACME_DNS_PROPAGATION_TIMEOUT_MS` window
  (default 10 s) was too short for your provider — some DNS providers,
  especially in mainland China, can take noticeably longer for new TXT
  records to become visible to public resolvers. Raise it to
  30000–60000. Note the WARN is not necessarily fatal: the challenge
  can still pass if the CA's own validation sees the record, but the
  server logs it because its pre-check timed out.

## Rate limiting and topology: two modes

Rate limiting (`CREATE_RATE_PER_HOUR`, `ISSUANCE_RATE_*`) keys on the
client address. Where that address comes from depends on
`TRUSTED_PROXY_RANGES`:

- `off` (default): the TCP peer address is used.
- set to comma-separated CIDRs: when the TCP peer is inside those
  ranges, the request's `CF-Connecting-IP` header names the client
  instead.

Choose the mode matching how traffic reaches the server. Getting it
wrong either breaks rate limiting (every visitor shares Cloudflare's
IP) or lets clients spoof their address (a trusted range reachable by
anyone lets them set `CF-Connecting-IP` freely).

### Mode A — all traffic through the Cloudflare proxy

DNS records for `tunnel.example.com` are proxied (the DNS provider proxy enabled). All visitor
TCP connections come from Cloudflare edges, so the server must trust
Cloudflare to learn the real client IP:

1. Set `TRUSTED_PROXY_RANGES` to Cloudflare's official ranges, taken
   from <https://www.cloudflare.com/ips/> (both the IPv4 and IPv6
   lists; keep them current — Cloudflare publishes changes there).
2. Firewall the origin so port 8443 is reachable **only** from those
   Cloudflare ranges, not from the internet at large. Without this,
   anyone connecting directly bypasses Cloudflare and can spoof
   `CF-Connecting-IP` because their address is (or routes through)
   nothing the server can distinguish — with the ranges trusted, a
   direct connection from any address that happens to fall inside a
   published Cloudflare range would be trusted too; the firewall
   closes that door.

### Mode B — direct connection on 8443

DNS records are DNS-only (grey cloud) and visitors connect straight to
the server's :8443. The TCP peer address is the real client address:

- Keep `TRUSTED_PROXY_RANGES` at the default `off`. No header is
  trusted; spoofing is impossible.

Decision rule: if 8443 cannot be firewalled to Cloudflare-only or you
do not want to depend on Cloudflare's published ranges, use mode B.
Mode A buys Cloudflare's TLS termination edge and DDoS absorption at
the cost of trusting Cloudflare's IP list and maintaining the firewall
rule; mode B is simpler and rate limiting is exact.

## Admin console in production

Production compose ships the console on `:9090` (published) with
**account login** — no token. The first visit to `/setup` creates the
admin account and walks through the configuration wizard (see README,
"Accounts and the setup wizard").

- Keep 9090 firewalled, or publish it as `127.0.0.1:9090:9090` in an
  override file so only local processes reach it; access it through
  an SSH tunnel otherwise.
- The console's own listener is plain HTTP. Terminate TLS in front
  (a reverse proxy such as nginx/Caddy with a certificate) when it is
  reached over a network.
- Accounts: `admin` (everything, user management), `operator` (tunnel
  operations + all views), `viewer` (read-only). Admins manage them
  on the `/users` page.
- **Lost the admin password?** Stop the server (cleanest), then
  in the container: `opentunnel-server reset user [-all] [-yes]`.
  With zero accounts the setup wizard reopens and the next
  registration is the new admin. The reset command shares the SQLite
  store safely (WAL + busy timeout), so a short overlap with a
  running server is tolerable, but prefer stop → reset → start.
- `ADMIN_LISTEN=off` in an override file removes the console
  entirely.
- The wizard writes `data/config.json` (mode 0600) — it holds DNS
  credentials, so treat it like a secret: it is inside `data/`, which
  the backup section already covers.

## Backups and restore

Everything persistent lives in `./data/`: the SQLite database
(`data/opentunnel.db`, WAL mode), the setup wizard's
`data/config.json` (M9, mode 0600, holds the DNS provider credentials)
and, under `ISSUER=local` only, the local
CA. Under `ISSUER=acme` the database additionally holds the ACME
account key (a P-256 JWK generated on first use when
`ACME_ACCOUNT_KEY_JWK` is unset):

- **A leaked database means a leaked ACME account key.** Whoever holds
  it can act as your account at the ACME provider (request/revoke
  certificates for your account). Keep backups mode 0600, never commit
  or upload them anywhere unprotected, and treat `data/` itself the
  same way on the host.
- **Losing the database loses all issuance state**: tunnels, stored
  CSRs, the ACME account key, the jobs. Certificates already issued
  remain valid until expiry on the clients, but the server cannot
  renew them (a fresh database starts a fresh ACME account). Back up
  regularly.

### Backup (online, no downtime)

```sh
scripts/backup.sh          # writes data-backups/<timestamp>-opentunnel.db
```

The script uses sqlite3's `.backup` command in a temporary container,
so the snapshot is consistent even while the server is writing (WAL).
Keep the output directory out of any public or synced location.

### Restore

```sh
docker compose -f docker-compose.prod.yml stop server
# replace the database and remove stale WAL side files
mv data/backups-copy.db data/opentunnel.db      # the snapshot to restore
rm -f data/opentunnel.db-wal data/opentunnel.db-shm
docker compose -f docker-compose.prod.yml up -d server
```

Restoring a snapshot older than the current database rolls back tunnel
identities and issuance state to that moment; clients keep their local
identity and re-attach, and certificates recorded as issued in the
snapshot resume renewing normally.

### Data directory permissions

On the host, restrict `data/` and `data-backups/` to the user running
Docker Compose (the containers run as a non-root user; files they
create are owner-writable): `chmod 700 data data-backups` and keep
backups at `0600` (the backup script does this for its own output).

## Upgrading and rolling back

Versioning: builds are tagged from git — `docker build -t
opentunnel-go:<git-tag> .` — and `docker-compose.prod.yml` pins
`image: opentunnel-go:prod`; point that name (or an override file) at
the tag you intend to run.

### Upgrade

```sh
# 1. Back up first — mandatory. The upgrade may apply SQLite schema
#    migrations, and the backup is the only rollback path for the data.
scripts/backup.sh

# 2. Build the new version and retag
git fetch --tags
docker build -t opentunnel-go:<new-tag> .
docker tag opentunnel-go:<new-tag> opentunnel-go:prod

# 3. Recreate the container
docker compose -f docker-compose.prod.yml up -d server

# 4. Watch startup and issuance
docker compose -f docker-compose.prod.yml logs -f server
```

### Schema migrations

The store uses versioned migrations (`internal/store/store.go`): a
`schema_migrations` table records the applied version, and every start
applies pending migrations in order (versions 1–5 exist today; all
have been additive — new tables/columns, no rewrites). Reopening an
already-migrated database is a no-op. Migrations are **forward-only**:
there are no down migrations. Rollback of the binary after a schema
bump has worked so far only because the migrations were additive — an
older binary reading a newer schema is not guaranteed to work with
future migrations. This is why the backup in step 1 is mandatory: if
an upgrade must be undone after a schema migration, restore the
database snapshot from before it.

### Rollback

```sh
# 1. Stop and roll the image back
docker compose -f docker-compose.prod.yml stop server
docker tag opentunnel-go:<previous-tag> opentunnel-go:prod

# 2. If the failed version migrated the schema (check the logs for
#    "migration"), restore the pre-upgrade database snapshot
#    (see "Backups and restore" above); otherwise skip this.
rm -f data/opentunnel.db-wal data/opentunnel.db-shm   # only with the restore
cp data-backups/<timestamp>-opentunnel.db data/opentunnel.db

# 3. Start again
docker compose -f docker-compose.prod.yml up -d server
```

## PROXY protocol on the ingress

Conclusion (checked against upstream `docs/protocol.md` and this
implementation): **no PROXY protocol header is expected on anything
the server receives**.

- Upstream's PROXY protocol support is an *outbound* per-route client
  option (`proxy_protocol` / `proxyProtocol`): the client writes the
  header to the route **target** behind it, built from the `open`
  frame's `peer` field. It never travels toward the server.
- On the ingress, visitors send a bare TLS ClientHello first (`open`
  carries `peer`, which the server fills in itself), and this server's
  SNI relay does not parse a PROXY protocol header either
  (`internal/relay/relay.go` — `Accepted.Peer` is the TCP peer
  address).

Practical consequences: a fronting reverse proxy on :8443 (nginx
stream, Cloudflare Tunnel, HAProxy) must **not** be configured to
send a PROXY protocol header to this server - the header bytes would
be interpreted as the start of a TLS ClientHello and break every
connection. To learn real visitor IPs at the HTTP API, use the
`TRUSTED_PROXY_RANGES` + `CF-Connecting-IP` mechanism instead (see
"Rate limiting and topology" above). The tunnel-side equivalent of
PROXY protocol exists out of the box: the client's per-route
`proxy_protocol` option emits the header toward your application.
