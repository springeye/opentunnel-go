English | [简体中文](configuration.zh-CN.md)

# Configuration

All configuration is environment variables; matching CLI flags exist and
win when both are set. The setup wizard additionally writes
`data/config.json` (see [admin-console.md](admin-console.md)).

**Priority** (highest first): explicitly set CLI flags > explicitly set
environment variables > non-empty values in the config file > built-in
defaults. The config file holds only the items the wizard collects
(domain, issuer, ACME email, DNS provider and its credentials, the
ACME directory/EAB fields, admin listen address); it is mode 0600
because it holds DNS credentials.

## How configuration works

Configuration reaches the server through three paths, in the order
you should prefer them:

1. **The web wizard (recommended).** The setup wizard on first run
   and **Settings → Reconfigure the server** afterwards collect
   everything in the browser — domain, CA preset, DNS provider and
   credentials, ACME email — and write `data/config.json` (see
   [admin-console.md](admin-console.md)). No shell needed.
2. **`config.json`.** The wizard's product. On startup it fills every
   item it covers that was not set explicitly.
3. **Explicit environment variables — the override path.** For
   automation, unattended installs and temporary overrides: an
   explicitly set variable **wins over** the config file (see the
   priority rule above), so env vars override what the wizard wrote.

The tables below are the complete reference for every variable;
the wizard-managed groups (ACME, DNS providers) note where the web
console configures the same fields.

## General

| Variable | Default | Meaning |
| --- | --- | --- |
| `OPENTUNNEL_DOMAIN` | `localhost` | Tunnel domain; `<route>.<id>.<domain>` hostnames |
| `TLS_LISTEN` | `:8443` | SNI relay listen address |
| `HTTP_LISTEN` | `:8080` | HTTP API listen address (`off` disables) |
| `HTTP_MODE` | `serve` | `serve` (whole app on this port) or `redirect` (`/health` stays 200, rest 301 to HTTPS) |
| `LOG_LEVEL` | `info` | Log verbosity (stderr log) |
| `LOG_FORMAT` | `json` | `json` (one object per line) or `text` |
| `DATABASE_FILE` | `./data/opentunnel.db` | SQLite database path |
| `TRUSTED_PROXY_RANGES` | `off` | CIDRs whose `CF-Connecting-IP` names the client; unset/off trusts none and uses the TCP peer address |
| `BUFFERED_BYTES_LIMIT` | `268435456` | Bytes of connection data held in memory at once |
| `CONFIG_FILE` | `config.json` next to the database file | Setup wizard configuration file |

## Certificates

| Variable | Default | Meaning |
| --- | --- | --- |
| `ISSUER` | `local` | Certificate issuer: `local` (insecure test CA, development) or `acme` (standard RFC 8555, see [acme.md](acme.md)) |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | unset | Explicit API-domain certificate; both or neither, wins over the issuer |
| `LOCAL_CA_FILE` | `./data/local-ca.pem` | Where the local CA certificate is written (`local` only) |
| `LOCAL_CA_VALIDITY_DAYS` | `90` | Locally signed certificate validity, clamped to at least 45 |

## Timeouts, rate limits and backpressure

| Variable | Default | Meaning |
| --- | --- | --- |
| `CONNECTION_IDLE_TIMEOUT_MS` | `900000` | Reset a carried connection quiet this long both ways |
| `HALF_CLOSE_TIMEOUT_MS` | `60000` | The other direction must move this long once either has ended |
| `CREATE_RATE_PER_HOUR` / `CREATE_RATE_BURST` | `30` / `10` | Tunnel creations per client address (IPv6 by /64); `0` disables |
| `ISSUANCE_RATE_PER_DAY` / `ISSUANCE_RATE_BURST` | `5` / `5` | New certificates (binds with a new CSR) per tunnel; `0` disables |
| `ISSUANCE_BACKLOG_LIMIT` | `200` | While more pending certificate jobs exist, create and bind answer 503; `0` disables |

## Admin console

| Variable | Default | Meaning |
| --- | --- | --- |
| `ADMIN_LISTEN` | `off` | Admin console listen address; `off` removes the console entirely (see [admin-console.md](admin-console.md)). Prod compose defaults to `:9090` |
| `LOG_RING_LEVEL` | `info` | Minimum level the admin console's in-memory log ring records (the stderr log follows `LOG_LEVEL` unchanged) |

## ACME (`ISSUER=acme`)

Same fields the web wizard configures on its email & CA step (CA
preset, EAB, contact email) — the table below is the env-var override
reference; the wizard's values land in `data/config.json`.

| Variable | Default | Meaning |
| --- | --- | --- |
| `ACME_URL` | Let's Encrypt production (`https://acme-v02.api.letsencrypt.org/directory`) | ACME directory URL |
| `ACME_EMAIL` | unset | ACME account contact (required with `acme`) |
| `ACME_EAB_KID` / `ACME_EAB_HMAC_KEY` | unset | External account binding (ZeroSSL); given together |
| `ACME_ACCOUNT_KEY_JWK` | unset | The account's P-256 private JWK; generated and stored when unset |
| `ACME_CA_BUNDLE` | unset | Extra PEM roots for the ACME server's endpoint (Pebble) |
| `ACME_DNS_PROPAGATION_TIMEOUT_MS` | `10000` | Wait for public resolvers to see the TXT records; `0` skips |
| `ACME_POLL_INTERVAL_MS` | `5000` | Pause between authorization/order polls |
| `ISSUANCE_CONCURRENCY` | `4` | ACME orders at once; one slot kept for renewals |
| `ISSUANCE_RETRY_DELAY_MS` | `15000` | Delay before the second issuance attempt; doubles per attempt with jitter, capped at an hour |

## DNS providers

Same fields the web wizard configures on its DNS-provider step
(provider and credentials, collected per provider) — the table below
is the env-var override reference.

| Variable | Default | Meaning |
| --- | --- | --- |
| `DNS_PROVIDER` | `cloudflare` | `cloudflare`, `dnspod`, `aliyun`, `route53`, `huawei` — Cloudflare, Aliyun, Route 53 and Huawei are LIVE-UNTESTED; DNSPod was verified with real credentials (Let's Encrypt production) — `exec` (a hook executable), or `challtestsrv` (Pebble's test DNS) |
| `DNS_HOOK` | unset | With `exec`: executable run as `<hook> create\|delete <name> <value>` |
| `CHALLTESTSRV_URL` | unset | With `challtestsrv`: pebble-challtestsrv management URL |
| `CLOUDFLARE_ZONE_ID` / `CLOUDFLARE_API_TOKEN` | unset | Required with the Cloudflare provider |
| `DNSPOD_ID` / `DNSPOD_KEY` | unset | Required with the DNSPod provider (a DNSPod token's ID and key) |
| `ALIYUN_ACCESS_KEY_ID` / `ALIYUN_ACCESS_KEY_SECRET` | unset | Required with the Aliyun provider (an AccessKey pair) |
| `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` (+ `AWS_SESSION_TOKEN`, `AWS_ROUTE53_HOSTED_ZONE_ID`) | unset | Required with the Route 53 provider (an AccessKey pair, optional session token, and the hosted zone ID) |
| `HUAWEI_ACCESS_KEY` / `HUAWEI_SECRET_KEY` (+ `HUAWEI_ZONE_ID`) | unset | Required with the Huawei provider (an AK/SK pair and the zone ID) |
