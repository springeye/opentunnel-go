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

---

Back to [README](../README.md).
