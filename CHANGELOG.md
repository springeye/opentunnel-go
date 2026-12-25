# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- Deployment guide restructured into task-based path pages
  (LAN/VPS/NAS) with a separate reference and operations manual.

## [1.0.0] - 2026-12-24

Initial release: a single-binary Go reimplementation of the upstream
blind-TLS tunnel server, fully interoperable with the official client.

### Added

- **HTTP API and tunnel management**
  - Tunnel CRUD API with certificate binding and a consistent error
    contract, verified against upstream compatibility vectors.
  - SQLite storage (pure Go, CGO disabled) instead of the upstream's
    MySQL, plus online backup/restore scripts and a documented upgrade
    and rollback procedure with schema migration notes.

- **Bridge WebSocket**
  - Control and data framing (`attach`, `ping`, `open`, `end`,
    `reset`) with frame size limits and visitor plumbing, verified
    against upstream control/frame vectors.

- **SNI relay and certificate issuance**
  - TLS ClientHello SNI parser and the SNI relay listener on `:8443`.
  - Local CA issuer for self-signed operation: certificates are
    signed, renewed, and driven to `ready` automatically; the CA
    certificate is written where clients can fetch it.
  - `HTTP_MODE=redirect` so the plain-HTTP listener can answer
    `/health` and 301 everything else to HTTPS.

- **Standard ACME issuance (RFC 8555)**
  - A full ACME client with DNS-01 challenge support and durable,
    retrying certificate jobs (transient failures retry with
    exponential backoff; the server certificate is re-requested
    automatically after a failed issuance).
  - Built-in DNS providers: DNSPod, Aliyun, Route 53, Huawei Cloud,
    Cloudflare, a generic `exec` hook, and `challtestsrv` for tests.
  - End-to-end ACME tests against Pebble with external account
    binding, also run in CI.
  - CA presets in the admin console for Let's Encrypt (production and
    staging), ZeroSSL via external account binding, Google Trust
    Services, SSL.com, and custom ACME directories.

- **Rate limits, backpressure, and connection hygiene**
  - Per-client-address creation rate limits (IPv6 clients grouped by
    /64), per-tunnel issuance rate limits, and a 503 issuance backlog
    guard when too many certificate jobs are pending.
  - Buffered-bytes backpressure budgets, idle timeouts, and
    half-close timeouts for carried connections.

- **Web admin console**
  - Account authentication with three roles (admin, operator,
    viewer), PBKDF2-hashed passwords, and a first-visit setup wizard
    that writes the configuration file and restarts the server.
  - Dashboard with live counters, tunnel inspection and operations,
    certificate jobs with auto-refresh, data export, an in-memory log
    ring with a live monitor, and audit logging for admin actions.
  - Internationalization (English and Simplified Chinese) with a
    cookie/header language switch, and a redesigned UI shell that
    hides role-gated actions from unauthorized roles.
  - A settings page with a configuration summary and manual
    server-certificate reissue, plus a reconfiguration wizard with
    prefilled values, keep-empty credential merging, and a
    domain-change warning.
  - An enriched jobs list: directory and domain columns, CA
    environment badges, done-job expiry, relative times, and
    expandable full-detail rows; the tunnel detail page shows the
    matching certificate block.

- **Deployment and interoperability**
  - Multi-stage Dockerfile, compose files for local use and
    hardened production (redirect mode, admin console on its own
    port), and a production deployment guide.
  - End-to-end smoke tests against the official client CLI.
- Admin console backup page: one-click online snapshots (VACUUM INTO),
  browser downloads, automatic retention of the newest 5 backups
  (admin only).
- Settings page About block: application version and database schema
  version, plus a "Check for update" button (best-effort query of the
  GitHub releases API).

### Changed

- Storage uses SQLite instead of the upstream's MySQL; the on-disk
  schema is versioned and migrates forward on startup.

### Security

- Passwords are stored with PBKDF2; the legacy static admin token was
  replaced by account authentication, and a `reset user` CLI covers
  password recovery.
- Administrative actions are recorded in an audit log.
- Rate limits protect tunnel creation and certificate issuance from
  abuse.

[1.0.0]: https://github.com/springeye/opentunnel-go/releases/tag/v1.0.0
