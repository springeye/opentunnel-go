[English](deploy-vps.md) | [简体中文](deploy-vps.zh-CN.md)

# VPS direct deployment

The default shape: `docker-compose.prod.yml` works out of the box on
a VPS with a public IP. Production instance: domain
`tunnel.example.com` (placeholder — use your own).

## Before you start

| # | Prerequisite | Required? | Notes |
| --- | --- | --- | --- |
| 1 | A domain you control, with a DNS A record pointing at the server | **Required** for real certificates | ACME needs a public domain |
| 2 | DNS provider API credentials | **Required** for `ISSUER=acme` | Used for the ACME DNS-01 challenge; enter them in the setup wizard at step 3 — no `.env` needed (`.env` is the advanced skip-the-wizard path, see the [reference manual](deploy-reference.md)) |
| 3 | Inbound TCP **8443** allowed in the firewall/security group | **Required** | **80/443 are NOT needed.** Change it with `TLS_LISTEN` to any free port |
| 4 | Docker + Docker Compose | **Required** | The only software prerequisite |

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
