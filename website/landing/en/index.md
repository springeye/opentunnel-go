---
layout: home

hero:
  name: OpenTunnel-go
  text: Blind-TLS tunnel server in a single binary
  tagline: Devices behind NAT get a public HTTPS URL. The server relays your traffic without ever being able to read it.
  actions:
    - theme: brand
      text: Get started
      link: /docs/deploy
    - theme: alt
      text: GitHub
      link: https://github.com/springeye/OpenTunnel-go

features:
  - title: Try it on your LAN
    details: Run the server on any machine in your local network with the built-in local CA. No domain, no DNS, no certificate purchases.
    link: /docs/deploy-lan
  - title: Deploy on a VPS
    details: One binary and Docker Compose on a cheap VPS with a domain gives you real certificates via ACME, fully automated.
    link: /docs/deploy-vps
  - title: Self-host at home
    details: Expose your home NAS or homelab services through your own tunnel server, keeping traffic private end to end.
    link: /docs/deploy-nas
---
