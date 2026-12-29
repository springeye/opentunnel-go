English | [简体中文](README.zh-CN.md)

# opentunnel-go

![CI](https://github.com/springeye/opentunnel-go/actions/workflows/ci.yml/badge.svg)
![License](https://img.shields.io/badge/license-MIT-blue.svg)

A single-binary Go reimplementation of the
[anomalyco/opentunnel](https://github.com/anomalyco/opentunnel) blind-TLS
tunnel server. It is fully interoperable with the official clients: the Rust
CLI, the `@opentunnel/client` SDK, and the hosted service's own protocol.

A blind-TLS tunnel gives a device behind NAT a public HTTPS URL without ever
seeing the traffic. The device (the *client*) holds the tunnel's private key
and terminates TLS locally; the server only relays encrypted records:

```text
visitor                          server                       your machine
   |                               |                               |
   |  TLS SNI: app.<id>.localhost  |                               |
   |  -------------------------->  :8443  SNI relay picks tunnel   |
   |                               |  --- open conn over WS --->   bridge
   |                               |                               |  TLS handshake
   |                               |     <== encrypted bytes ==>   |  (blind to server)
   |                               |                               |
   |                               |                          local app :4096
```

Differences from the upstream server: SQLite instead of MySQL and
Docker-based deployment. ACME issuance (`ISSUER=acme`, RFC 8555 with
DNS-01) is supported — see [docs/acme.md](docs/acme.md); the Cloudflare
DNS provider there is written against the upstream implementation but
still awaits verification with real credentials.

## Features

- **Blind-TLS tunneling** with full official-client interoperability:
  provisioning over the HTTP API, local-CA certificate signing, one
  bridge WebSocket per client session.
- **Standard ACME issuance** (`ISSUER=acme`, RFC 8555, DNS-01) with
  Let's Encrypt, ZeroSSL and other conformant CAs; durable issuance
  jobs that survive restarts, automatic renewals, and built-in DNS
  providers (Cloudflare, DNSPod, Aliyun, Route 53, Huawei, exec,
  challtestsrv). A local test CA (`ISSUER=local`) covers development
  with zero configuration.
- **Web admin console** with account auth (admin/operator/viewer),
  a browser-only setup and reconfiguration wizard, dashboard, tunnel
  operations, issuance jobs, JSONL export, log ring and live
  monitoring — English and Simplified Chinese.
- **Production hygiene**: rate limits, backpressure budgets,
  idle/half-close timeouts, trusted-proxy handling, online SQLite
  backups, forward-only schema migrations.
- **Differences from upstream**: SQLite (pure Go, CGO disabled)
  instead of MySQL, Docker-based development and deployment, and a
  web admin console replacing the upstream admin API and export. No
  mesh, analytics, or website; no PROXY protocol on the ingress
  (routes still support client-side `--proxy-protocol`).

## Quick start

**TL;DR: three commands and a browser wizard — see [Choose your deployment path](docs/deploy.md).**

```sh
docker compose up -d server
curl http://localhost:8080/health
```

The compose file interpolates every configuration variable from a
project-root `.env` file (template: [`.env.example`](.env.example);
`docker compose config` previews the result) — see
[Deploy › Self-hosting with Docker Compose and .env](docs/deploy.md).
That is the advanced path for skipping the setup wizard: leave `.env`
absent or empty and the wizard (`http://<host>:9090/setup`) owns the
configuration.

Point the official CLI at it (from the upstream repository) and expose a
local application on port 4096:

```sh
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

The CLI prints the route URL, `https://<route>.<id>.localhost:8443`. Most
systems resolve `*.localhost` to loopback, so a visitor works without any
DNS setup:

```sh
curl --resolve '<route>.<id>.localhost:8443:127.0.0.1' \
  --cacert data/local-ca.pem \
  https://<route>.<id>.localhost:8443/
```

Expose your local apps: installing the official CLI, pointing it at
your server (CA trust, corporate proxies), managing routes, PROXY
protocol, the TypeScript SDK and using it from an OpenCode session —
see [docs/using.md](docs/using.md).

## Documentation

This documentation is also available as a website:
<https://springeye.github.io/opentunnel-go/>

For VPS/NAS production deployment, three commands and a browser
wizard are all you need — see [Choose your deployment
path](docs/deploy.md). On a home broadband NAS, note that ISPs
commonly block inbound 80/443/8080, so the server runs on **8443**
permanently and every shared URL must carry `:8443` —
[why links need `:8443`](docs/deploy-nas.md#why-links-need-8443).

| Document | Contents |
| --- | --- |
| [docs/configuration.md](docs/configuration.md) | Every environment variable, default and meaning |
| [docs/acme.md](docs/acme.md) | Standard ACME issuance, DNS providers, CSR requirements, known-compatible CAs |
| [docs/admin-console.md](docs/admin-console.md) | Accounts, setup wizard, settings and reconfiguration, console pages |
| [docs/deploy.md](docs/deploy.md) | Choose your deployment path (LAN trial / VPS / NAS), plus a reference, operations and FAQ |
| [docs/using.md](docs/using.md) | Using your server from clients: install the CLI, point it at your server, routes, PROXY protocol, SDK, OpenCode |
| [CHANGELOG.md](CHANGELOG.md) | Release history |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Building, testing, contributing |
| [SECURITY.md](SECURITY.md) | Security policy and reporting |
| [LICENSE](LICENSE) | MIT license |
| Upstream [`docs/protocol.md`](https://github.com/anomalyco/opentunnel/blob/dev/docs/protocol.md) | The wire protocol (source of truth) |

## Interoperability baseline

- Official CLI: **v0.7.0**.
- Upstream server: [`anomalyco/opentunnel`](https://github.com/anomalyco/opentunnel)
  dev branch HEAD `2a550bf` (2026-12-17).
- The wire protocol follows upstream `docs/protocol.md`. When the
  upstream dev branch moves, re-run the conformance vectors in `spec/`
  and the end-to-end smoke below before claiming interoperability.

## End-to-end smoke

`e2e/smoke.sh` runs the official Rust CLI (v0.7.0) in a container against
this server, provisions a tunnel, attaches, and fetches the echo page
through the visitor path. Fetch the Linux x64 CLI binary first (kept out of
git via `.gitignore`):

```sh
gh release download v0.7.0 -R anomalyco/opentunnel \
  -p 'opentunnel-linux-x64.tar.gz' -D e2e
tar -xzf e2e/opentunnel-linux-x64.tar.gz -C e2e
sh e2e/smoke.sh
```

Standard Go commands work too (`go test ./...`, `go build`); a
container toolchain is an optional alternative — see
[CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT — see [LICENSE](LICENSE).
