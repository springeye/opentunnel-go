# Production deployment guide

Production instance: domain `tunnel.example.com`, DNS hosted at your DNS provider
Deployed with `docker-compose.prod.yml` (see its header comment
for the relationship to the development `docker-compose.yml` — use it
standalone, do not stack the two files).

## First deployment

```sh
# 1. Build and start
$env:ISSUER="acme"; $env:ACME_EMAIL="you@example.com"
$env:CLOUDFLARE_ZONE_ID="<zone-id>"; $env:CLOUDFLARE_API_TOKEN="<token>"
docker compose -f docker-compose.prod.yml up -d --build server

# 2. Watch the logs until the API-domain certificate is issued
docker compose -f docker-compose.prod.yml logs -f server
```

DNSPod only hosts the zone; ACME validation is DNS-01 through the
Cloudflare API (the zone must also be proxied/managed by Cloudflare for
the Cloudflare DNS provider to see it), so `CLOUDFLARE_ZONE_ID` and
`CLOUDFLARE_API_TOKEN` are required.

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
