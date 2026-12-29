[English](deploy.md) | [简体中文](deploy.zh-CN.md)

# Deploy

Three commands and a browser wizard are all it takes:

```sh
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.prod.yml
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d
```

Then open `http://<host>:9090/` in a browser and follow the setup
wizard.

## Which situation is yours?

| Your situation | Path |
| --- | --- |
| A spare machine on the LAN, you just want to see it run | [LAN trial (zero-dependency path)](deploy-lan.md) |
| A VPS with a public IP — ports 80/443 are all yours | [VPS direct deployment](deploy-vps.md) |
| A home NAS, where 80/443 are usually already taken | [NAS deployment](deploy-nas.md) |

## Beyond the first run

- **Reference manual** — ports, reverse proxy / SNI passthrough,
  Cloudflare, router port forwarding, DNS provider credentials,
  images and version pinning, environment variables:
  [deploy-reference.md](deploy-reference.md)
- **Operations** — backups, restore, data permissions, upgrades,
  rollback, reconfiguration, accounts and password reset:
  [operations.md](operations.md)
- **FAQ** — [faq.md](faq.md)
- Configuration variables: [configuration.md](configuration.md)
- **Client usage** — installed the server and want to expose your
  first local app? Install the official CLI, point it at your server,
  manage routes, use the SDK or OpenCode: [using.md](using.md)

## Self-hosting with Docker Compose and .env

Two layers, in priority order (explicit env vars > `data/config.json`
> defaults):

1. **Zero configuration + wizard (the intended first path).** Both
   compose files pass an EMPTY string for every variable the setup
   wizard owns (domain, issuer, ACME email, DNS provider and its
   credentials), and the server treats an empty-string variable as
   "not explicitly set" — so a fresh machine needs no `.env` at all.
   Boot, open `http://<host>:9090/setup`, and the wizard writes
   `data/config.json`; the values survive restarts and container
   rebuilds.
2. **`.env` (advanced: only needed to skip the wizard).** Every
   variable in either compose file is `${VAR:-default}`, and
   `docker compose` fills `${VAR}` from a `.env` file in the project
   root automatically. Copy the commented template
   [`.env.example`](https://github.com/springeye/opentunnel-go/blob/main/.env.example)
   to `.env` and fill in what you want to fix at deployment time — values set there WIN OVER the
   wizard's file, which is exactly why an empty (commented) template
   leaves the wizard in charge:

```sh
cp .env.example .env
$EDITOR .env            # e.g. ISSUER=acme + ACME/DNS variables
docker compose config   # preview the resolved environment/ports
docker compose up -d server
```

`docker compose config` prints the final resolved configuration and is
the quickest way to check what the server will actually see. The full
list of variables the prod compose passes through is the "Wizard-owned
passthrough" block in `docker-compose.prod.yml`; static posture
(`HTTP_MODE=redirect`, log format, `ADMIN_LISTEN`,
`TRUSTED_PROXY_RANGES`) stays explicit.

### DNS provider credentials

With `ISSUER=acme`, startup requires `ACME_EMAIL`, a valid
`DNS_PROVIDER` and its credentials; when something is missing the
server refuses to start and lists **all** missing variables in one
error, not one per restart:

```text
ERROR fatal err="ISSUER=acme is missing required configuration: ACME_EMAIL (ACME account contact); CLOUDFLARE_ZONE_ID (required with DNS_PROVIDER=cloudflare); see docs/acme.md for a worked example
or unset ISSUER (and the other ACME_*/DNS_* variables) and configure through the setup wizard at http://<host>:9090/setup after boot"
```

The wizard asks for the same values (provider + credentials), so the
simplest path is entering them at `http://<host>:9090/setup`. The
`.env` route below is only for skipping the wizard.

Worked examples (placeholders only — never commit real values):

```sh
# Cloudflare
DNS_PROVIDER=cloudflare
CLOUDFLARE_ZONE_ID=your-zone-id
CLOUDFLARE_API_TOKEN=your-token

# DNSPod / Tencent Cloud (DNSPod tokens: console.dnspod.cn ->
# Account -> Manage API tokens; a "DNSPod token" has an ID and a key)
DNS_PROVIDER=dnspod
DNSPOD_ID=your-token-id
DNSPOD_KEY=your-token-key
```

---

Back to [README](../README.md).
