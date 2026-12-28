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

## Self-hosting with Docker Compose and .env

When you run the in-repo `docker-compose.yml` (rather than the
clone-free `docker-compose.prod.yml`), the whole server is configured
through interpolation: every variable in the compose file is
`${VAR:-default}`, and `docker compose` fills `${VAR}` from a `.env`
file in the project root automatically. Copy the commented template
[`.env.example`](../.env.example) to `.env` and uncomment what you
need:

```sh
cp .env.example .env
$EDITOR .env            # e.g. ISSUER=acme + ACME/DNS variables
docker compose config   # preview the resolved environment/ports
docker compose up -d server
```

`docker compose config` prints the final resolved configuration and is
the quickest way to check what the server will actually see.

With `ISSUER=acme`, startup requires `ACME_EMAIL`, a valid
`DNS_PROVIDER` and its credentials (e.g. `CLOUDFLARE_ZONE_ID` +
`CLOUDFLARE_API_TOKEN` for cloudflare, `DNS_HOOK` for exec); when
something is missing the server refuses to start and lists **all**
missing variables in one error, not one per restart:

```text
ERROR fatal err="ISSUER=acme is missing required configuration: ACME_EMAIL (ACME account contact); CLOUDFLARE_ZONE_ID (required with DNS_PROVIDER=cloudflare); see docs/acme.md for a worked example"
```

---

Back to [README](../README.md).
