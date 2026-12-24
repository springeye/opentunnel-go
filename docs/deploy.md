[English](deploy.md) | [简体中文](deploy.zh-CN.md)

# Deployment guide (VPS & NAS)

The primary deployment targets are a **VPS** or a **home NAS** — a
machine with Docker, usually **without** ports 80/443 free. This guide
is built around that: three commands plus a browser wizard, with every
unavoidable prerequisite called out up front.

Production instance: domain `tunnel.example.com` (placeholder — use
your own), deployed with `docker-compose.prod.yml` (see its header
comment for the relationship to the development `docker-compose.yml` —
use it standalone, do not stack the two files).

## Before you start — checklist

| # | Prerequisite | Required? | Notes |
| --- | --- | --- | --- |
| 1 | A domain you control, with a DNS A record pointing at the server | **Required** for real certificates | ACME needs a public domain; without one you are limited to the [LAN trial](#lan-trial-zero-dependency-path) |
| 2 | DNS provider API credentials | **Required** for `ISSUER=acme` | Used for the ACME DNS-01 challenge (any of cloudflare / dnspod / aliyun / route53 / huawei, or an `exec` hook). Skippable only if you stay on the local test CA |
| 3 | One inbound TCP port for visitor TLS | **Required** | Default **8443** — **80/443 are NOT needed**. Change it with `TLS_LISTEN` to any free port |
| 4 | Router port forward (WAN → NAS), one rule | **Required** on a home NAS | Forward the chosen visitor port (e.g. WAN 8443 → NAS 8443); skip on a VPS with a public IP |
| 5 | Docker + Docker Compose | **Required** | The only software prerequisite |

## Ports at a glance

| Port | Purpose | Published? | Notes |
| --- | --- | --- | --- |
| 8443 (`TLS_LISTEN`) | Visitor TLS relay **and** the public HTTPS API + bridge WebSocket | **Yes** | The SNI relay terminates TLS for the API domain itself and relays tunnel traffic; everything clients and visitors need enters here |
| 9090 (`ADMIN_LISTEN`) | Admin console (login, setup wizard) | **Yes** (firewall it or bind to localhost in an override) | Plain HTTP — put a TLS-terminating proxy in front if reachable over a network |
| 8080 (`HTTP_LISTEN`) | Plaintext API | **No** (internal; healthcheck only) | Production compose keeps it unpublished with `HTTP_MODE=redirect`. Clients do **not** need it: set `OPENTUNNEL_API=https://tunnel.example.com` (or `https://tunnel.example.com:8443`) — the official CLI/SDK reach the API and bridge through `TLS_LISTEN`, using the API domain's certificate |

So the whole public surface is two ports: the visitor/client port
(8443) and the console (9090).

## Three-step deployment

```sh
# 1. Get the compose file (clone or download the release)
git clone https://github.com/springeye/opentunnel-go.git && cd opentunnel-go
#    or download docker-compose.prod.yml from a release and put it in an empty directory.

# 2. Start (builds the image locally; see below for a prebuilt image)
docker compose -f docker-compose.prod.yml up -d --build server

# 3. Open http://<host>:9090/ in a browser and follow the setup wizard:
#    create the admin account, fill in the domain, the DNS provider
#    with its credentials and the ACME email, apply.
```

Apply writes `data/config.json` (mode 0600) and the server restarts
itself; the `/setup/status` page shows the certificate being issued
and, once ready, its expiry. After that, create a tunnel with the
official CLI and expose a local app. Under `ISSUER=acme` the
certificates chain to a public root, so no `--ca-cert` is needed:

```sh
export OPENTUNNEL_API=https://tunnel.example.com
opentunnel route add 4096
```

(If you changed `TLS_LISTEN`, append it:
`OPENTUNNEL_API=https://tunnel.example.com:8443`. The
`--ca-cert data/local-ca.pem` flag is only for the `ISSUER=local`
LAN trial below.)

### Using a prebuilt image

Releases publish an image at `ghcr.io/springeye/opentunnel-go`. Skip the
build by pointing the compose file at it — in
`docker-compose.prod.override.yml`:

```yaml
services:
  server:
    image: ghcr.io/springeye/opentunnel-go:latest
```

and drop `--build` from the command above.

### Testing tip: Let's Encrypt staging

Pick "Let's Encrypt (staging — test)" on the email & CA step to issue
against the Let's Encrypt **staging** directory — its rate limits are
generous, so retrying a flaky DNS setup is painless, but the
certificates are not trusted by browsers. Switching to production
afterwards means re-applying the configuration (the wizard rewrites
`data/config.json`) and re-issuing the certificates. While staging
applies, the status page badges it as a test environment.

### Changing the configuration later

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

## Which path do I take?

| Your situation | Path |
| --- | --- |
| Fresh VPS, no reverse proxy | **Path 1 — direct** (defaults, works out of the box) |
| NAS with 80/443 actually free | **Path 1 — direct** |
| NAS/VPS where nginx/Traefik/Caddy already occupies 443 | **Path 2 — behind a reverse proxy (SNI passthrough)** |
| Want Cloudflare CDN in front | **Cloudflare mode** (below), combined with whichever of the above fits |

## Path 1 — direct connection (no reverse proxy)

The default shape: `docker-compose.prod.yml` works out of the box.
The server publishes exactly two ports:

- **8443** (`TLS_LISTEN`): visitor TLS relay **and** the public API +
  bridge for the official client. On a NAS, add the router port
  forward from the checklist (WAN 8443 → NAS 8443). On a VPS, open
  TCP 8443 in the firewall/security group.
- **9090** (`ADMIN_LISTEN`): the admin console. Keep it firewalled
  (only your address), or publish it as `127.0.0.1:9090:9090` in an
  override file and reach it over an SSH tunnel.

Visitor URLs carry the `:8443` suffix:
`https://<route>.<id>.tunnel.example.com:8443`. Point the official
CLI at the same port: `OPENTUNNEL_API=https://tunnel.example.com:8443`.

Day-to-day operation:

1. **Point the CLI** at the server: `OPENTUNNEL_API=https://tunnel.example.com:8443`, then `opentunnel route add 4096` — the token is shown once.
2. **Create tunnels** with `route add`; delete with `route remove` (or from the console's tunnel page).
3. **Visitors** just open the printed URL — no client, no trust setup (ACME certificates chain to a public root).
4. **Certificates** are issued and renewed automatically (30 days before expiry) — nothing to do. Watch the console's Jobs page if you are curious.
5. **Configuration changes** (domain, CA, DNS credentials) happen in the console's Settings → Reconfigure wizard — see "Changing the configuration later" above.

## Path 2 — behind a reverse proxy (SNI passthrough)

Use this when a reverse proxy (nginx/Traefik/Caddy) already owns 443
for other services.

**How it works — read this first.** The proxy only routes TCP by the
ClientHello's SNI hostname; it **must never terminate TLS for the
tunnel traffic**. Blind TLS requires the visitor's TLS session to
arrive untouched at the client machine — the client holds the
certificate private key and terminates TLS locally, while the server
routes on the bare ClientHello. The API domain's TLS, in contrast, is
terminated by this server itself (its ACME certificate), so the
proxy does not manage any tunnel-related certificate either.

> **Warning — unsupported setup:** putting the tunnel domain behind a
> TLS-terminating proxy (a normal nginx `server` block with
> certificates, a Traefik HTTP router, Caddy automatic HTTPS) does
> not work. Once TLS ends at the proxy, the client machine never sees
> the session belonging to its private key — handshakes fail, or
> blind-TLS semantics are lost entirely.

### Minimal configurations

nginx (stream block, requires `stream_ssl_preread_module`) — both the
API domain and the tunnel hostnames forward untouched to the relay:

```nginx
stream {
  map $ssl_preread_server_name $backend {
    tunnel.example.com      127.0.0.1:8443;   # API domain
    *.tunnel.example.com    127.0.0.1:8443;   # tunnel hostnames
  }
  server {
    listen 443;
    ssl_preread on;
    proxy_pass $backend;
  }
}
```

Traefik (TCP entrypoint with SNI routing):

```yaml
## static configuration (traefik.yml)
entryPoints:
  tunnel:
    address: ":443"
## dynamic configuration
tcp:
  routers:
    tunnel:
      rule: "HostSNI(`tunnel.example.com`) || HostSNIRegexp(`^.+\\.tunnel\\.example\\.com$`)"
      entryPoints: ["tunnel"]
      service: tunnel
  services:
    tunnel:
      loadBalancer:
        servers:
          - address: "127.0.0.1:8443"
```

Keep your other services on their existing TLS termination; only
names matching the tunnel domain pass through untouched. Visitor URLs
become clean `https://<route>.<id>.tunnel.example.com` (no port
suffix), and the CLI uses `OPENTUNNEL_API=https://tunnel.example.com`.

### Rate-limiting caveat

With passthrough, the TCP peer the server sees is the **proxy's
address**, so the per-address creation rate limit
(`CREATE_RATE_PER_HOUR`) effectively counts all visitors as one
source. `TRUSTED_PROXY_RANGES` cannot help here: the
`CF-Connecting-IP` mechanism relies on the trusted proxy rewriting
HTTP headers, and a passthrough proxy by design never touches the
traffic (it cannot — the request lives inside TLS the proxy does not
terminate). Either raise/disable `CREATE_RATE_PER_HOUR`, or accept
that creation is limited globally rather than per client.

### The admin console under Path 2

Keep 9090 as in Path 1 (firewall-scoped or SSH tunnel). Alternatively
— and unlike the tunnel traffic — the console may sit behind the
proxy's **HTTP** layer with TLS terminated in front of it: the
console itself is plain HTTP, so a TLS-terminating route for
`admin.example.com` → `127.0.0.1:9090` is legitimate. The ban applies
only to the tunnel/API traffic on 8443.

### Day-to-day operation

Identical to Path 1, with two differences: URLs and
`OPENTUNNEL_API` lose the `:8443` suffix, and certificate issuance
needs the proxy online (it fronts the ACME-reachable API domain) —
otherwise nothing changes: create tunnels with `route add`, visitors
open the printed URL, renewals stay automatic, configuration changes
happen in the Settings wizard.

## Router port forwarding: do you need it? (NAS)

**If you want public access: yes — Required.** A home NAS sits behind
NAT; without a port forward the internet cannot reach it. What to
forward, per path:

| Path | Router rule | Keep internal |
| --- | --- | --- |
| Path 1 — direct | **WAN 8443 → NAS 8443** | 9090 (the console) — **never** forward it to the public internet; reach it from the LAN or over an SSH tunnel |
| Path 2 — SNI passthrough | **WAN 443 → NAS 443** (to the passthrough container) | 8443 stays localhost-only on the NAS |
| LAN trial only | none | no domain, no forwarding — the local-CA path is exactly this zero-setup trial |

One common home-network reality: some ISPs do not assign a public
IPv4 address at all (carrier-grade NAT), which makes port forwarding
ineffective. The workarounds — IPv6 or a tunneling service — are
outside the scope of this document.

## The NAS's own reverse proxy (DSM & friends)

**Short answer: it cannot serve the tunnel domain.** NAS built-in
reverse proxies (Synology DSM's control panel, QNAP's, and similar)
terminate TLS at the HTTP layer. Pointing the tunnel domain at them
ends the visitor's TLS on the NAS and destroys the blind-TLS model —
the same ban as in Path 2. The tunnel domain does not go through it.

It can legitimately do two other things:

1. **HTTPS in front of the admin console.** The console itself is
   plain HTTP, so a TLS-terminating proxy for it is fine. Synology
   DSM example (Control Panel → Login Portal → Advanced → Reverse
   Proxy): source `HTTPS`, port `443`, hostname `admin.example.com`;
   destination `HTTP`, `localhost`, port `9090`; and enable
   **WebSocket** support in the custom entry. Then block direct
   access to 9090 in the DSM firewall — the proxy with its
   certificate becomes the only entry.
2. **Continue serving the NAS's own other web services** — unchanged.

For the tunnel domain on a NAS that wants port 443, the recommended
way is to run the SNI passthrough in Docker — you already have Docker
(it is this document's prerequisite). A minimal stack:

```yaml
# docker-compose.passthrough.yml
services:
  passthrough:
    image: nginx:alpine
    network_mode: host          # listens on the NAS's port 443 directly
    volumes:
      - ./nginx-passthrough.conf:/etc/nginx/nginx.conf:ro
    restart: unless-stopped
```

with the `stream` block from Path 2 as `nginx-passthrough.conf`
(SNI routes for `tunnel.example.com` and
`*.tunnel.example.com` → `127.0.0.1:8443`), plus Traefik's TCP
routing as the alternative shown there. Host networking keeps it
simple; a Traefik container with a `:443` TCP entrypoint works the
same way.

## Cloudflare in front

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

## LAN trial (zero-dependency path)

**The fastest way to see it running**: keep the default
`ISSUER=local` (dev compose already does). No domain, no DNS, no API
credentials needed — the built-in local test CA signs everything on
the spot.

```sh
docker compose up -d server
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

Visitors must trust `data/local-ca.pem` (pass it via `--cacert`).
The cost: the certificates are self-signed and browsers do not trust
them, and it is **not usable from the public internet** (no ACME, no
real domain) — development and trials only.

## DNS provider credentials

`DNS_PROVIDER` picks the provider; its credentials come from the
environment (each has matching CLI flags, see
[configuration.md](configuration.md)). Where the credentials come
from, in one line each:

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

## Admin console in production

Production compose ships the console on `:9090` (published) with
**account login** — no token. The first visit to `/setup` creates the
admin account and walks through the configuration wizard (see
[admin-console.md](admin-console.md), "Accounts and the setup wizard").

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
`data/config.json` (mode 0600, holds the DNS provider credentials)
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

Conclusion (checked against upstream
[`docs/protocol.md`](https://github.com/anomalyco/opentunnel/blob/dev/docs/protocol.md)
and this implementation): **no PROXY protocol header is expected on
anything the server receives**.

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
"Cloudflare in front" above). The tunnel-side equivalent of
PROXY protocol exists out of the box: the client's per-route
`proxy_protocol` option emits the header toward your application.

## FAQ

Ordered as: before deploying → during → day-to-day operation.

### Before deploying

**Do I really need a domain?**
For real certificates via ACME, yes — the CA must reach a public
name you control. For the LAN trial with `ISSUER=local`, no: no
domain, no DNS, no credentials. See
[LAN trial](#lan-trial-zero-dependency-path).

**Do I need ports 80/443?**
No. The tunnel lives on **8443** by default (`TLS_LISTEN` can be any
free port). Visitor URLs then carry a `:8443` suffix. Port 443 only
matters if you want the clean, suffix-free URL form — see
[Path 2](#path-2--behind-a-reverse-proxy-sni-passthrough) or move the
relay to 443.

**My home broadband has no public IPv4 — now what?**
Router port forwarding cannot work behind carrier-grade NAT. Use IPv6
or a tunneling service; both are outside the scope of this document
(see the note in [port forwarding](#router-port-forwarding-do-you-need-it-nas)).

**Can my NAS's built-in reverse proxy serve the tunnel?**
No — it is TLS-terminating at the HTTP layer, which breaks the
blind-TLS model. See
[the NAS reverse proxy section](#the-nass-own-reverse-proxy-dsm--friends)
for what it can do (HTTPS in front of the console) and the Docker
passthrough alternative.

### During deployment

**The setup wizard is stuck on "issuing certificate".**
Check, in order: the DNS provider credentials actually have DNS edit
permission; the domain's A record points at the server; retry with
the Let's Encrypt staging preset (generous limits); open the console
**Jobs** page for each task's state, error text and next retry — and
raise `ACME_DNS_PROPAGATION_TIMEOUT_MS` (e.g. `30000`) if the logs
show the propagation timeout WARN.

**The browser says the certificate is not trusted.**
That is inherent to the `ISSUER=local` LAN trial (self-signed local
CA). Two ways out: pass `data/local-ca.pem` to visitors
(`--cacert`), or move to `ISSUER=acme` with a real domain — see
[docs/acme.md](acme.md).

**The CLI cannot connect to the server.**
`OPENTUNNEL_API` must match your path: direct connection uses
`https://tunnel.example.com:8443` (with the port), behind SNI
passthrough it is `https://tunnel.example.com` (no port). On the
local CA you must also trust it:
`opentunnel --ca-cert data/local-ca.pem route add 4096`;
under ACME no `--ca-cert` is needed.

### Day-to-day operation

**How do I upgrade to a new version?**
Pull the new image (or `docker compose -f docker-compose.prod.yml up
-d --build server` to rebuild) and recreate the container — the full
procedure, including the mandatory pre-upgrade backup, is in
[Upgrading and rolling back](#upgrading-and-rolling-back). SQLite
schema migrations apply automatically on startup and are forward-only.

**How do I back up?**
`scripts/backup.sh` takes a consistent online snapshot into
`data-backups/` (no downtime) — details and restore steps in
[Backups and restore](#backups-and-restore). Everything persistent
lives in `./data/`.

**I forgot the admin console password.**
Stop the server, then:

```sh
docker compose -f docker-compose.prod.yml run --rm server \
  opentunnel-server reset user [-all] [-yes]
```

(or `docker compose -f docker-compose.prod.yml exec server opentunnel-server reset user`
while it runs — the reset CLI shares the SQLite store safely). With
zero accounts the setup wizard reopens and the next registration
becomes the admin. See
[Admin console in production](#admin-console-in-production).

**Can I get rid of the `:8443` in visitor URLs?**
Yes, two ways: put the relay itself on 443 (if the port is actually
free) or front it with an SNI-passthrough reverse proxy — both are
[Path 2](#path-2--behind-a-reverse-proxy-sni-passthrough) variants.

**Can I put Cloudflare CDN in front?**
Yes — see [Cloudflare in front](#cloudflare-in-front) for the proxied
(mode A) and DNS-only (mode B) topologies and the
`TRUSTED_PROXY_RANGES` setting each needs.

---

Back to [README](../README.md).
