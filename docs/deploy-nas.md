[English](deploy-nas.md) | [简体中文](deploy-nas.zh-CN.md)

# NAS deployment

Same three commands as on a VPS — the differences are the router port
forward and the ports the NAS's own services already occupy.
Production instance: domain `tunnel.example.com` (placeholder — use
your own).

## Before you start

| # | Prerequisite | Required? | Notes |
| --- | --- | --- | --- |
| 1 | A domain you control, with a DNS A record pointing at your NAS | **Required** for real certificates | ACME needs a public domain |
| 2 | DNS provider API credentials | **Required** for `ISSUER=acme` | Used for the ACME DNS-01 challenge — see the [reference manual](deploy-reference.md#dns-provider-credentials) |
| 3 | **Router port forward (WAN → NAS), one rule** | **Required** | Forward the visitor port: **WAN 8443 → NAS 8443**. Details in the [reference manual](deploy-reference.md#router-port-forwarding-do-you-need-it-nas) |
| 4 | Docker + Docker Compose | **Required** | The only software prerequisite |

**Never forward the admin console's 9090 to the public internet** —
reach it from the LAN (or an SSH tunnel) only.

## Three steps

```sh
# 1. Download the compose file into an empty directory
curl -O https://raw.githubusercontent.com/springeye/opentunnel-go/main/docker-compose.prod.yml

# 2. Pull the image and start
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d

# 3. Open http://<nas-lan-address>:9090/ in a browser (from the LAN)
#    and follow the setup wizard
```

The wizard steps and what you should see at each one are described in
[deploy-vps.md](deploy-vps.md#the-setup-wizard-step-by-step) — they
are identical on a NAS.

## You are now live

Visitor URLs carry the `:8443` suffix:
`https://<route>.<id>.tunnel.example.com:8443`. Point the CLI at the
same port and create a tunnel:

```sh
export OPENTUNNEL_API=https://tunnel.example.com:8443
opentunnel route add 4096
```

Client-side details — including the `:8443` the printed route URL
omits — are in
[Using your server → Non-standard ports](using.md#non-standard-ports-nas-deployments).

## Why links need `:8443`

On residential broadband, ISPs commonly block inbound ports 80/443/8080
— a NAS at home can never receive traffic on 443. That is why the
server's default shape is the correct permanent one for a NAS: **8443**
(relay + API) and **9090** (admin console, LAN only). Three practical
consequences follow:

- **The port is not optional.** Every URL you share must carry
  `:8443` — the CLI prints route and pairing links without a port, so
  append it by hand every time.
- **The pairing QR code does not work.** It encodes the port-less URL,
  which dead-ends on 443. Enter the full address with `:8443` by hand
  into the app instead of scanning.
- **The port-less URL cannot be fixed** unless you move the relay to a
  host where 443 is open (a VPS, or SNI passthrough on a router that
  supports it). On the NAS itself, there is nothing to configure.

**Router forward is what makes this work:** one rule, WAN `8443` → NAS
`8443` (see [Before you start](#before-you-start)). Verify from the
outside on your phone with Wi-Fi off: open
`https://<route>.<id>.tunnel.example.com:8443/` — if it loads over
mobile data, the outside world can reach you.

## If 443 is already taken on the NAS

Two ways out, one line each — details in the [reference
manual](deploy-reference.md):

- Change the relay's port (`TLS_LISTEN`), keeping the `:8443` URL
  suffix; or
- run an SNI-passthrough proxy in Docker on 443 — the repository
  ships [`docker-compose.passthrough.yml`](https://github.com/springeye/opentunnel-go/blob/main/docker-compose.passthrough.yml)
  (see [Passthrough in Docker](deploy-reference.md#passthrough-in-docker)).

**Warning:** the NAS's built-in reverse proxy (Synology DSM and
friends) cannot serve the tunnel domain — it terminates TLS and
breaks the blind-TLS model. What it can legitimately do, and the
Docker passthrough alternative, is in the [reference
manual](deploy-reference.md#the-nass-own-reverse-proxy-dsm--friends).

## Something went wrong?

See the [FAQ](faq.md) — including the entry for home broadband
without a public IPv4 (carrier-grade NAT).

---

Back to [deploy.md](deploy.md).
