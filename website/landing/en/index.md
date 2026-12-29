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

  # Rendered between the hero and the feature grid by the theme's
  # home-hero-after slot (see website/.vitepress/theme/).
  heroImage: /screenshots/dashboard.png
  heroImageAlt: OpenTunnel admin console dashboard
  heroImageCaption: The admin console dashboard, running on synthetic demo data.

features:
  - title: Try it on your LAN
    details: Run the server on any machine in your local network with the built-in local CA. No domain, no DNS, no certificate purchases.
    link: /docs/deploy-lan
  - title: Deploy on a VPS
    details: One binary and Docker Compose on a cheap VPS with a domain gives you real certificates via ACME, fully automated.
    link: /docs/deploy-vps
  - title: Use it from your clients
    details: Install the official CLI or SDK, point it at your server, and expose a local app — including straight from an OpenCode session.
    link: /docs/using
  - title: Self-host at home
    details: Expose your home NAS or homelab services through your own tunnel server, keeping traffic private end to end.
    link: /docs/deploy-nas
---
