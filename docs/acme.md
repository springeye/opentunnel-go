English | [简体中文](acme.zh-CN.md)

# Standard ACME issuance (ISSUER=acme)

With `ISSUER=acme` the server issues certificates through standard
RFC 8555 ACME with DNS-01 challenges — tested end-to-end against
[Pebble](https://github.com/letsencrypt/pebble) with external account
binding, and written against the upstream Rust server's client, so it
works with Let's Encrypt, ZeroSSL, Google Trust Services, SSL.com and
other conformant CAs:

**The browser path comes first:** the setup wizard — and afterwards
Settings → Reconfigure — configures all of this in the web console:
the CA preset, its EAB credentials (where required), the DNS provider
and its credential fields, and the ACME contact email, writing
`data/config.json`. The environment variables shown below are the
override path (an explicitly set one wins over the config file). The
CA preset dropdown covers Let's Encrypt production and staging,
Google Trust Services (production and test), ZeroSSL and SSL.com,
each with its directory URL set automatically — see
[admin-console.md](admin-console.md) and
[configuration.md](configuration.md) ("How configuration works").

Override-path example (env):

```sh
# Let's Encrypt (production directory is the default ACME_URL)
ISSUER=acme \
ACME_EMAIL=you@example.com \
DNS_PROVIDER=cloudflare \
CLOUDFLARE_ZONE_ID=your-zone-id \
CLOUDFLARE_API_TOKEN=your-token \
./opentunnel-server
```

Override-path example (env):

```sh
# ZeroSSL (external account binding required)
ISSUER=acme \
ACME_URL=https://acme.zerossl.com/v2/DigitalCertificateServer \
ACME_EMAIL=you@example.com \
ACME_EAB_KID=your-key-id \
ACME_EAB_HMAC_KEY=your-hmac-key \
DNS_PROVIDER=exec \
DNS_HOOK=/usr/local/bin/dns-hook \
./opentunnel-server
```

- The ACME account key is a P-256 private JWK: preset
  `ACME_ACCOUNT_KEY_JWK` to keep the same CA account across
  deployments, or leave it unset and one is generated and stored in
  the database on first use.
- DNS providers (`DNS_PROVIDER`): `cloudflare` (the zone's REST API —
  **LIVE-UNTESTED**: written against the upstream provider line by
  line, but no real credentials were available to exercise it),
  `dnspod` (DNSPod's traditional API, token ID + key — **verified
  with real credentials**, Let's Encrypt production, 2026-12),
  `aliyun` (Aliyun DNS, an AccessKey pair — **LIVE-UNTESTED**),
  `route53` (AWS Route 53, an AccessKey pair + hosted zone ID —
  **LIVE-UNTESTED**),
  `huawei` (Huawei Cloud DNS, an AK/SK pair + zone ID —
  **LIVE-UNTESTED**),
  `exec` (`DNS_HOOK` is run as `<hook> create|delete <name> <value>`;
  both operations must be idempotent), or `challtestsrv`
  (`CHALLTESTSRV_URL`, Pebble's test DNS). The server waits up to
  `ACME_DNS_PROPAGATION_TIMEOUT_MS` (10 s, `0` skips) for public
  resolvers to see each challenge record.
- Issuance runs in durable jobs (a two-minute lease per job, the
  runner extending it while the order runs), so a restart resumes
  where it stopped. Transient failures (timeouts, 5xx, 429 with
  Retry-After, bad nonces, pending authorizations) retry with
  exponential backoff and jitter until one day after the job was
  queued (`ISSUANCE_RETRY_DELAY_MS`, 15 s base, at most an hour
  apart); permanent ones (a rejected identifier, a bad CSR, missing
  configuration) fail at once; anything unrecognized gets three
  attempts (`ISSUANCE_CONCURRENCY`, 4 — one slot kept for renewals).
- Renewals fire 30 days before expiry for tunnels active in the last
  90 days, spread over a day so certificates issued together do not
  renew together.
- The API domain's own certificate goes through the same jobs and is
  renewed like a tunnel's; `TLS_CERT_FILE`/`TLS_KEY_FILE` still win.
- `ISSUER=local` keeps signing everything with the insecure local
  test CA — for development and the end-to-end smoke test only.

## Let's Encrypt staging

For debugging, start against Let's Encrypt's staging directory — its
rate limits are generous and nothing real is at stake, but the
certificates are **not trusted by browsers**. In the wizard, pick
"Let's Encrypt (staging — test)" on the email & CA step: it writes
`acme_url` into `data/config.json`, and the setup status page and
the console badge the state as staging while it applies. The
environment-variable equivalent:

```sh
ISSUER=acme \
ACME_URL=https://acme-staging-v02.api.letsencrypt.org/directory \
ACME_EMAIL=you@example.com \
DNS_PROVIDER=cloudflare \
CLOUDFLARE_ZONE_ID=your-zone-id \
CLOUDFLARE_API_TOKEN=your-token \
./opentunnel-server
```

Switching between staging and production — or to another CA entirely
(ZeroSSL, Google Trust Services, SSL.com, custom) via the same
dropdown or the reconfiguration wizard — means rewriting the
configuration and re-issuing: an account and certificates from one
directory are not valid in the other.

## CSR requirements

A certificate bind's CSR must satisfy the provisioning-key rules of
the protocol (see upstream
[`docs/protocol.md`](https://github.com/anomalyco/opentunnel/blob/dev/docs/protocol.md)):

- The key must be **ECDSA P-256**, signed with **ECDSA-SHA256**.
  Ed25519 and RSA keys are rejected.
- The name must be `<tunnel-id>.<domain>` or its wildcard
  `*.<tunnel-id>.<domain>`. Custom tunnel names are not supported —
  the server assigns a random hostname at tunnel creation, and the
  CSR's name must match it.

Generate a matching key and CSR:

```sh
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 \
  -nodes -keyout tunnel-key.pem -out tunnel.csr \
  -subj "/CN=<tunnel-id>.<domain>"
```

## Known-compatible ACME CAs

The ACME client is standard RFC 8555 with DNS-01 and optional external
account binding, so any conformant CA should work. Verified against
Pebble end-to-end; the table below reflects the public CAs' free
offerings as of **2026-12-23**. Free-tier terms change over time —
check each CA's site. The automated tests only cover Pebble; using a
real CA needs a domain and DNS credentials to verify. The wizard's
CA preset dropdown covers Let's Encrypt production and staging,
Google Trust Services (production and test), ZeroSSL and SSL.com —
the directory URL is set automatically.

| CA | EAB | Max validity | Notes |
| --- | --- | --- | --- |
| Let's Encrypt | not required | 90 d | Default `ACME_URL` (`https://acme-v02.api.letsencrypt.org/directory`) |
| ZeroSSL | required | 90 d | `ACME_URL=https://acme.zerossl.com/v2/DigitalCertificateServer` |
| Google Trust Services | required | 90 d | `https://dv.acme-v02.api.pki.goog/directory` |
| Buypass Go SSL | required | 180 d | `https://api.buypass.com/acme/directory` |
| SSL.com | required | 90 d | |
| Actalis | not required | 90 d | Free tier aimed at Italian customers |
| Sectigo / DigiCert / GlobalSign / Entrust | varies | varies | Commercial ACME on paid SKUs |
| step-ca / HashiCorp Vault PKI / EJBCA | n/a | your policy | Self-hosted standard ACME: point `ACME_URL` at it; give the server its root with `ACME_CA_BUNDLE` (a PEM file) so the ACME directory connection is trusted, and give clients the same root — the official CLI via `--ca-cert` / `OPENTUNNEL_CA_CERT`, visitors via their OS trust store |
