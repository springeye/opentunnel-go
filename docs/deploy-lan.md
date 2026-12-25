[English](deploy-lan.md) | [简体中文](deploy-lan.zh-CN.md)

# LAN trial (zero-dependency path)

**The fastest way to see it running**: keep the default `ISSUER=local`
(dev compose already does). No domain, no DNS, no API credentials
needed — the built-in local test CA signs everything on the spot.

## Before you start

| # | Prerequisite | Required? | Notes |
| --- | --- | --- | --- |
| 1 | A machine with Docker + Docker Compose | **Required** | The only software prerequisite |
| 2 | Another device on the same LAN to act as a visitor | Optional | To see the tunnel from a second machine |

Run from a clone of this repository (the dev compose file
`docker-compose.yml` is not published separately).

## Steps

```sh
docker compose up -d server
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

Visitors open the printed URL and must trust
`data/local-ca.pem` (pass it via `--cacert`).

## Limitations

The certificates are self-signed and browsers do not trust them, and
it is **not usable from the public internet** (no ACME, no real
domain) — development and trials only. When you are ready for real
certificates, move to [VPS direct deployment](deploy-vps.md) or
[NAS deployment](deploy-nas.md).

## Something went wrong?

See the [FAQ](faq.md) — in particular the entries about untrusted
certificates and the CLI failing to connect. Configuration variables
are documented in [configuration.md](configuration.md).

---

Back to [deploy.md](deploy.md).
