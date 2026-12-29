[English](deploy-vps.md) | [简体中文](deploy-vps.zh-CN.md)

# VPS direct deployment

The default shape: `docker-compose.prod.yml` works out of the box on
a VPS with a public IP. Production instance: domain
`tunnel.example.com` (placeholder — use your own).

## Before you start

| # | Prerequisite | Required? | Notes |
| --- | --- | --- | --- |
| 1 | A domain you control, with an A record pointing at the server | **Required** for real certificates | ACME needs a public domain; see [DNS records](#dns-records) below |
| 2 | A **wildcard** A record (`*`) pointing at the same server | **Required** | Covers every tunnel hostname — without it visitors cannot resolve `<id>.tunnel.example.com`; see [DNS records](#dns-records) below |
| 3 | DNS provider API credentials | **Required** for `ISSUER=acme` | Used for the ACME DNS-01 challenge; enter them in the setup wizard at step 3 — no `.env` needed (`.env` is the advanced skip-the-wizard path, see the [reference manual](deploy-reference.md)) |
| 4 | Inbound TCP **8443** allowed in the firewall/security group | **Required** | **80/443 are NOT needed.** Change it with `TLS_LISTEN` to any free port |
| 5 | Docker + Docker Compose | **Required** | The only software prerequisite |

## DNS records

With `OPENTUNNEL_DOMAIN=tunnel.example.com`, add these records at your
DNS provider:

| Host record | Type | Value | Purpose |
| --- | --- | --- | --- |
| `tunnel` (the domain itself) | A (plus AAAA if you have IPv6) | the server's public IP | API over TLS (the SNI domain's certificate), the bridge WebSocket, and the domain entered in the setup wizard |
| `*` (i.e. `*.tunnel.example.com`) | A (same, optional AAAA) | the same server IP | Covers all tunnel hostnames: `<id>.tunnel.example.com` and `<route>.<id>.tunnel.example.com` — see the multi-level note below |

Key points:

- **The wildcard record is essential.** Without it, tunnel hostnames
  do not resolve and visitors cannot reach any tunnel a client has
  created — the domain A record alone is not enough.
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
- Verify after deploying: resolve a **two-level** name, e.g.
  `nslookup test.<id>.tunnel.example.com` (or
  `dig +short test.<id>.tunnel.example.com`). It must return the
  server IP — that proves the wildcard is in effect. Then open a
  tunnel URL in a browser once and confirm it shows the tunnel's own
  (Let's Encrypt) certificate.
- A subdomain scheme is also supported: use `tunnels.mydomain.com` as
  the domain, add host records `tunnels` and `*.tunnels`, and enter
  `tunnels.mydomain.com` in the setup wizard.
- Keep the TTL short (e.g. 300 s) while debugging; raise it once
  stable.
- The `_acme-challenge.*` TXT records need **no manual entry** — the
  server creates and deletes them through the DNS provider API (that
  is exactly why the wizard asks for credentials, see
  [DNS provider credentials](deploy-reference.md#dns-provider-credentials)).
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
  [Cloudflare in front](deploy-reference.md#cloudflare-in-front).
- Optional: an `admin` record plus a TLS-terminating reverse proxy in
  front of the console on :9090 — not required for the tunnel itself.

## Three steps

```sh
# 1. Download the compose file into an empty directory
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.prod.yml

# 2. Pull the image and start
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d

# 3. Open http://<host>:9090/ in a browser and follow the setup wizard
```

The compose file references the prebuilt image published by every
release (`ghcr.io/springeye/opentunnel-go`, with a Docker Hub mirror —
see the [reference manual](deploy-reference.md#images-and-version-pinning)
for switching registries; the mainland-China network note lives there
too).

## The setup wizard, step by step

1. **Visit `/setup`** — you should see the account-creation page
   (empty server). Create the admin account.
2. **Domain** — enter your domain (the A record already points here).
3. **DNS provider + credentials** — pick the provider and paste its
   API credentials; the fields map one to one onto the variables in
   the [reference manual](deploy-reference.md#dns-provider-credentials).
4. **Email & CA** — the ACME contact email; pick a CA preset (for
   first tries, "Let's Encrypt (staging — test)" has generous limits,
   see the [reference manual](deploy-reference.md#testing-tip-lets-encrypt-staging)).
5. **Apply** — the wizard writes `data/config.json` (mode 0600) and
   the server restarts itself. Watch `/setup/status`: it shows the
   certificate being issued, and once **ready**, its expiry.

## Skipping the wizard (advanced)

Only if you want the configuration fixed before the first boot: write
an `.env` next to `docker-compose.prod.yml`. Values set there win over
the wizard's `data/config.json`. Example for a domain managed on
DNSPod / Tencent Cloud:

```sh
cat > .env <<'EOF'
OPENTUNNEL_DOMAIN=tunnel.example.com
ISSUER=acme
ACME_EMAIL=you@example.com
DNS_PROVIDER=dnspod
DNSPOD_ID=your-token-id
DNSPOD_KEY=your-token-key
EOF
docker compose -f docker-compose.prod.yml up -d
```

Placeholders only — never commit real domains, token IDs or keys.

## You are now live

Visitor URLs carry the `:8443` suffix:
`https://<route>.<id>.tunnel.example.com:8443`. Under `ISSUER=acme`
the certificates chain to a public root, so visitors need no trust
setup and no `--ca-cert`. Point the official CLI at the server and
create a tunnel:

```sh
export OPENTUNNEL_API=https://tunnel.example.com:8443
opentunnel route add 4096
```

**Version pinning**: the compose file points at `:latest` by default —
fine for trying it out; for production pin a release tag, see
[operations.md](operations.md#upgrading-and-rolling-back) and the
[reference manual](deploy-reference.md#images-and-version-pinning).

Day-to-day operation (create/delete tunnels, automatic renewals, configuration changes) is covered in [operations.md](operations.md).

## Something went wrong?

See the [FAQ](faq.md) — the wizard stuck on "issuing certificate" and
the CLI failing to connect are the common ones; certificate issues
continue in [docs/acme.md](acme.md).

---

Back to [deploy.md](deploy.md).
