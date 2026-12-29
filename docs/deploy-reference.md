[English](deploy-reference.md) | [简体中文](deploy-reference.zh-CN.md)

# Deployment reference

The task pages ([LAN](deploy-lan.md), [VPS](deploy-vps.md),
[NAS](deploy-nas.md)) cover getting started. This page collects the
background and the less-traveled setups: ports, reverse proxies, NAT,
Cloudflare, DNS credentials, images and configuration via environment
variables.

## Ports at a glance

| Port | Purpose | Published? | Notes |
| --- | --- | --- | --- |
| 8443 (`TLS_LISTEN`) | Visitor TLS relay **and** the public HTTPS API + bridge WebSocket | **Yes** | The SNI relay terminates TLS for the API domain itself and relays tunnel traffic; everything clients and visitors need enters here |
| 9090 (`ADMIN_LISTEN`) | Admin console (login, setup wizard) | **Yes** (firewall it or bind to localhost in an override) | Plain HTTP — put a TLS-terminating proxy in front if reachable over a network |
| 8080 (`HTTP_LISTEN`) | Plaintext API | **No** (internal; healthcheck only) | Production compose keeps it unpublished with `HTTP_MODE=redirect`. Clients do **not** need it: set `OPENTUNNEL_API=https://tunnel.example.com` (or `https://tunnel.example.com:8443`) — the official CLI/SDK reach the API and bridge through `TLS_LISTEN`, using the API domain's certificate |

So the whole public surface is two ports: the visitor/client port
(8443) and the console (9090).

## Behind a reverse proxy (SNI passthrough)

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

### The admin console under a passthrough proxy

Keep 9090 firewalled or on an SSH tunnel as usual. Alternatively —
and unlike the tunnel traffic — the console may sit behind the
proxy's **HTTP** layer with TLS terminated in front of it: the
console itself is plain HTTP, so a TLS-terminating route for
`admin.example.com` → `127.0.0.1:9090` is legitimate. The ban applies
only to the tunnel/API traffic on 8443.

### Day-to-day operation under passthrough

Identical to the direct path, with two differences: URLs and
`OPENTUNNEL_API` lose the `:8443` suffix, and certificate issuance
needs the proxy online (it fronts the ACME-reachable API domain) —
otherwise nothing changes: create tunnels with `route add`, visitors
open the printed URL, renewals stay automatic, configuration changes
happen in the Settings wizard ([operations.md](operations.md)).

## Passthrough in Docker

For the tunnel domain on a machine that wants port 443, the
recommended way is to run the SNI passthrough in Docker — the
repository ships a ready-made stack:
[`docker-compose.passthrough.yml`](https://github.com/springeye/opentunnel-go/blob/main/docker-compose.passthrough.yml)
with its
[`nginx-passthrough.conf`](https://github.com/springeye/opentunnel-go/blob/main/nginx-passthrough.conf).
Download both into the same empty directory (adjust the conf's
`tunnel.example.com` placeholders to your domain) and start:

```sh
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.passthrough.yml
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/nginx-passthrough.conf
# edit tunnel.example.com in nginx-passthrough.conf to your domain
docker compose -f docker-compose.passthrough.yml up -d
```

The conf is the `stream` block from above (SNI routes for
`tunnel.example.com` and `*.tunnel.example.com` → `127.0.0.1:8443`);
Traefik's TCP routing remains the alternative shown above. The stack
is standalone — do **not** stack it with `docker-compose.prod.yml`
via multiple `-f` flags; run it as its own project (see the header
comment of the passthrough compose file). Host networking keeps it
simple; a Traefik container with a `:443` TCP entrypoint works the
same way.

## Router port forwarding: do you need it? (NAS)

**If you want public access: yes — Required.** A home NAS sits behind
NAT; without a port forward the internet cannot reach it. What to
forward, per shape:

| Shape | Router rule | Keep internal |
| --- | --- | --- |
| Direct (default) | **WAN 8443 → NAS 8443** | 9090 (the console) — **never** forward it to the public internet; reach it from the LAN or over an SSH tunnel |
| SNI passthrough | **WAN 443 → NAS 443** (to the passthrough container) | 8443 stays localhost-only on the NAS |
| [LAN trial](deploy-lan.md) only | none | no domain, no forwarding — the local-CA path is exactly this zero-setup trial |

One common home-network reality: some ISPs do not assign a public
IPv4 address at all (carrier-grade NAT), which makes port forwarding
ineffective. The workarounds — IPv6 or a tunneling service — are
outside the scope of this document.

## The NAS's own reverse proxy (DSM & friends)

**Short answer: it cannot serve the tunnel domain.** NAS built-in
reverse proxies (Synology DSM's control panel, QNAP's, and similar)
terminate TLS at the HTTP layer. Pointing the tunnel domain at them
ends the visitor's TLS on the NAS and destroys the blind-TLS model —
the same ban as in the passthrough section above. The tunnel domain
does not go through it.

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

## DNS records for the domain

Whatever the deployment shape, the domain needs **two** DNS records
at your provider. With `OPENTUNNEL_DOMAIN=tunnel.example.com`:

| Host record | Type | Value | Purpose |
| --- | --- | --- | --- |
| `tunnel` (the domain itself) | A (plus AAAA if you have IPv6) | the server's public IP | API over TLS (the SNI domain's certificate), the bridge WebSocket, and the domain entered in the setup wizard |
| `*` (i.e. `*.tunnel.example.com`) | A (same, optional AAAA) | the same server IP | Covers all tunnel hostnames: `<id>.tunnel.example.com` and `<route>.<id>.tunnel.example.com` — see the multi-level note below |

- **The wildcard record is essential** — without it the client can
  create tunnels but no visitor can resolve any of their hostnames.
- **Wildcards are multi-level.** `*.tunnel.example.com` covers both
  `<id>.tunnel.example.com` and `<route>.<id>.tunnel.example.com` —
  any depth below the label. This follows from RFC 4592's
  closest-encloser synthesis semantics, and Cloudflare documents the
  same behavior ("Wildcards are multi-level by default", see their
  [wildcard DNS records
  reference](https://developers.cloudflare.com/dns/manage-dns-records/reference/wildcard-dns-records/)).
- Three boundaries worth knowing:
  - **Exact records win.** A manually added record for one specific
    subdomain takes that name — and everything below it — out of
    wildcard coverage. Do not add stray records under the tunnel
    domain.
  - **`*` must be the leftmost label.** The host record is `*` (or
    `*.tunnels` in the subdomain scheme below); something like
    `sub.*.domain` is treated as a literal string, not a wildcard.
  - **TLS certificates need no extra work.** Each tunnel's
    certificate already carries `<id>.domain` and `*.<id>.domain` in
    its SAN, so exactly one wildcard level is needed at the routing
    layer — the two-level visitor names are covered by the inner
    wildcard, not by DNS.
- Subdomain scheme: `tunnels.mydomain.com` works too — host records
  `tunnels` and `*.tunnels`, and `tunnels.mydomain.com` in the wizard.
- Verify by resolving a **two-level** name after deployment:
  `nslookup test.<id>.tunnel.example.com` (or
  `dig +short test.<id>.tunnel.example.com`) must return the server
  IP. Then open a tunnel URL in a browser once and confirm it shows
  the tunnel's own (Let's Encrypt) certificate.
- The `_acme-challenge.*` TXT records for DNS-01 are **managed
  automatically** — the server creates and deletes them via the DNS
  provider API, which is why credentials are needed at all.
- Keep the TTL short (e.g. 300 s) while debugging.
- **On Cloudflare, keep the tunnel domain records DNS-only (grey
  cloud).** With the orange-cloud proxy on, the free Universal edge
  certificate covers only one wildcard level
  (`*.tunnel.example.com`), so two-level names
  (`route.<id>.tunnel.example.com`) fail the TLS handshake at the
  edge unless you buy Advanced Certificate Manager — and the proxied
  HTTP layer terminates TLS in front of the server, which destroys
  the blind-TLS model (the client terminates TLS locally; that is the
  core of this protocol). Orange-cloud proxying is only an option for
  the admin console/API separately, with the certificate depth solved
  yourself. The two modes and `TRUSTED_PROXY_RANGES` are covered in
  [Cloudflare in front](#cloudflare-in-front).
- Optional: an `admin` record plus a TLS-terminating reverse proxy in
  front of the console on :9090 — not required for the tunnel itself.

## DNS provider credentials

`DNS_PROVIDER` picks the provider; its credentials come from the
environment (each has matching CLI flags, see
[configuration.md](configuration.md)). The setup wizard collects the
same credentials in the browser, one field per variable — see its
DNS-provider step. Where the credentials come from, in one line each:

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

All built-in cloud providers were **LIVE-UNTESTED** at launch:
implemented and covered by API-mock unit tests, never exercised with
real credentials. `dnspod` has since been **verified with real
credentials** (Let's Encrypt production, 2026-12, both the API-domain
and tunnel certificate paths). The rest (`cloudflare`, `aliyun`,
`route53`, `huawei`) remain untested with real credentials — verify
with a throwaway zone before relying on them in production.

### DNS-01 troubleshooting

- If the logs show `DNS challenge records were not visible before the
  propagation timeout`, the `ACME_DNS_PROPAGATION_TIMEOUT_MS` window
  (default 10 s) was too short for your provider — some DNS providers,
  especially in mainland China, can take noticeably longer for new TXT
  records to become visible to public resolvers. Raise it to
  30000–60000. Note the WARN is not necessarily fatal: the challenge
  can still pass if the CA's own validation sees the record, but the
  server logs it because its pre-check timed out.

## Images and version pinning

No git clone needed: the compose files reference the prebuilt image
published by every release — primarily at
`ghcr.io/springeye/opentunnel-go`, with a mirror copy on
Docker Hub at `docker.io/<your-dockerhub-username>/opentunnel-go`
(published only if the maintainers set up the Docker Hub
namespace; ghcr is the primary source, while Docker Hub is often
easier to reach through registry mirrors in mainland-China network
environments, where ghcr may be unreachable).

Every release tag publishes an image at
`ghcr.io/springeye/opentunnel-go:<tag>` (plus a moving
`:latest`) and, when the maintainers have configured the Docker Hub
namespace, the same tags on Docker Hub at
`docker.io/<your-dockerhub-username>/opentunnel-go:<tag>`.
`docker-compose.prod.yml` references `:latest` by default; for
production, pin the tag you intend to run — edit the `image:` line
(or point an override file) at
`ghcr.io/springeye/opentunnel-go:<tag>`. When building from
source, tag your build with the same name:
`docker build -t ghcr.io/springeye/opentunnel-go:<git-tag> .`
Upgrades and rollbacks are described in
[operations.md](operations.md#upgrading-and-rolling-back).

**Switching to Docker Hub**: to pull from Docker Hub instead of
ghcr, replace the `ghcr.io/springeye/` prefix of the `image:` line
with `docker.io/<your-dockerhub-username>/` — for example
`docker pull <your-dockerhub-username>/opentunnel-go:latest`.
The tags are identical on both registries.

### Building from source instead

If you prefer building the image yourself (offline hosts, custom
patches), clone the repository and add `--build` — the compose file
builds the same Dockerfile and tags it with the `image:` name from
above:

```sh
git clone https://github.com/springeye/opentunnel-go.git && cd opentunnel-go
docker compose -f docker-compose.prod.yml up -d --build server
```

## Testing tip: Let's Encrypt staging

Pick "Let's Encrypt (staging — test)" on the email & CA step of the
setup wizard to issue against the Let's Encrypt **staging** directory
— its rate limits are generous, so retrying a flaky DNS setup is
painless, but the certificates are not trusted by browsers. Switching
to production afterwards means re-applying the configuration (the
wizard rewrites `data/config.json`) and re-issuing the certificates.
While staging applies, the status page badges it as a test
environment.

## Configuration via environment variables (the advanced path)

This is the **alternative path** — for automation, unattended
installs and temporary overrides; you only need it to **skip the
wizard**. The primary path is the browser wizard at
`http://<host>:9090/setup`; the wizard writes `data/config.json`, and
the explicitly set variables below override it.

Two subtleties make the two paths compatible:

- `docker-compose.prod.yml` passes every wizard-owned variable as
  `${VAR:-}` — an EMPTY string when unset — and the server treats an
  empty-string variable as "not explicitly set", so the compose file
  never overrides the wizard's values.
- A variable counts as explicit only when it is set to a NON-empty
  value (in the environment or in `.env`); only then does it win over
  `data/config.json`.

```sh
# 1. Build and start (add --build when building from source)
$env:ISSUER="acme"; $env:ACME_EMAIL="you@example.com"
$env:CLOUDFLARE_ZONE_ID="<zone-id>"; $env:CLOUDFLARE_API_TOKEN="<token>"
docker compose -f docker-compose.prod.yml up -d server

# 2. Watch the logs until the API-domain certificate is issued
docker compose -f docker-compose.prod.yml logs -f server
```

Explicitly set environment variables **win over** `data/config.json`
(the config file wins over built-in defaults), so env vars and the
wizard's file can coexist — the file only fills the unset variables.

The ACME DNS-01 challenge is created through the DNS provider
configured with `DNS_PROVIDER` and its credential variables — see
"DNS provider credentials" above. The wizard's credential fields map
one to one onto those variables. Example for a domain managed on
DNSPod / Tencent Cloud:

```sh
$env:ISSUER="acme"; $env:ACME_EMAIL="you@example.com"
$env:DNS_PROVIDER="dnspod"; $env:DNSPOD_ID="<token-id>"; $env:DNSPOD_KEY="<token-key>"
docker compose -f docker-compose.prod.yml up -d server
```

### The `.env` file

Docker Compose automatically reads a `.env` file placed next to
`docker-compose.prod.yml` and fills the file's `${VAR}` placeholders
from it. Start from the checked-in
[.env.example](https://github.com/springeye/opentunnel-go/blob/main/.env.example)
(download it with `curl -O
https://raw.githubusercontent.com/springeye/opentunnel-go/main/.env.example`),
rename it to `.env` and fill in what you need — the commented DNS
provider credential pairs for each supported provider are already
there.

The same priority rule as above applies: values set in `.env` become
explicit environment variables and **win over `data/config.json`**, so
if you plan to configure the server through the setup wizard, leave
the lines the wizard also manages (domain, issuer, ACME email, DNS
provider and credentials) commented or empty in `.env`.

---

Back to [deploy.md](deploy.md).
