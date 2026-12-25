English | [简体中文](acme.zh-CN.md)

# Standard ACME issuance

The server issues certificates through standard RFC 8555 ACME with
DNS-01 challenges — tested end-to-end against
[Pebble](https://github.com/letsencrypt/pebble) with external account
binding, and written against the upstream Rust server's client, so it
works with Let's Encrypt, ZeroSSL, Google Trust Services, SSL.com and
other conformant CAs.

## Configure it in the web console

Everything below is configured in the web console — no shell needed.
The setup wizard collects it on first run, and **Settings →
Reconfigure the server** changes it afterwards; both write
`data/config.json` (see [admin-console.md](admin-console.md) and
[configuration.md](configuration.md), "How configuration works").

The wizard's **email & certificate authority** step has:

- The **ACME contact email** — certificate expiry notices are sent
  there.
- A **CA preset dropdown** with seven entries: Let's Encrypt
  (production), Let's Encrypt (staging — test, untrusted
  certificates), Google Trust Services (production), Google Trust
  Services (test — untrusted certificates), ZeroSSL, SSL.com and
  Custom ACME directory. Each preset sets the ACME directory URL
  automatically.
- Presets whose ACME accounts require external account binding —
  ZeroSSL, both Google Trust Services entries and SSL.com — show two
  extra fields in the same form: **EAB Key ID** and **EAB HMAC key**
  (each preset's hint explains where to generate them, e.g. the
  ZeroSSL console's Dashboard → Developers → ACME). The custom
  preset asks for the directory URL instead.

The same wizard's **certificate issuance** step picks the **DNS
provider** from a dropdown and shows the credential fields that
provider needs — see [DNS providers](#dns-providers) below for the
exact field names.

After **Apply and restart**, the `/setup/status` page shows the
issuance progress until the first certificate is ready.

To change CA, DNS provider or domain later, use **Settings →
Reconfigure the server**: it is the same wizard, prefilled, keeping
any credential field you leave empty. Switching CA (or between
staging and production) means re-issuing: an account and certificates
from one directory are not valid in another.

For debugging, start against **"Let's Encrypt (staging — test,
untrusted certificates)"** in the CA dropdown: staging's rate limits
are generous and nothing real is at stake, but the certificates are
**not trusted by browsers**. While it applies, the setup status page
and the console badge the state as staging. Switch to the production
preset when done.

## DNS providers

The DNS-01 challenge needs temporary TXT records in your domain's
zone, so the server needs an API credential for your DNS provider.
Pick the provider in the wizard's certificate issuance step and fill
its credential fields (the field names below are the form's labels;
each maps to an environment variable of the same meaning — see
[configuration.md](configuration.md)):

- **Cloudflare** — the zone's REST API. Fields: **Zone ID** and
  **API token (Zone:DNS:Edit)**. **LIVE-UNTESTED**: written against
  the upstream provider line by line, but no real credentials were
  available to exercise it.
- **DNSPod** — DNSPod's traditional API. Fields: **Token ID** and
  **Token key**. **Verified with real credentials**, Let's Encrypt
  production, 2026-12.
- **Aliyun** — Aliyun DNS. Fields: **AccessKey ID** and
  **AccessKey secret**. **LIVE-UNTESTED**.
- **Route 53** — AWS Route 53. Fields: **AccessKey ID**,
  **Secret access key**, **Session token** (optional) and
  **Hosted zone ID**. **LIVE-UNTESTED**.
- **Huawei Cloud** — Huawei Cloud DNS. Fields: **Access key (AK)**,
  **Secret key (SK)** and **Zone ID**. **LIVE-UNTESTED**.
- **Exec** — your own script. Field: **Hook executable**, a script
  the server runs as `<hook> create|delete <name> <value>`; both
  operations must be idempotent.

One more provider, `challtestsrv` (Pebble's test DNS), exists for
testing but is not offered in the wizard dropdown — it is configured
through its environment variable (see
[configuration.md](configuration.md)). With any provider the server
waits up to ten seconds for public resolvers to see each challenge
record (configurable; `0` skips the wait).

## Issuance behavior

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
- The insecure local test CA (development and the end-to-end smoke
  test only) bypasses ACME entirely.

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
| Let's Encrypt | not required | 90 d | Default directory (`https://acme-v02.api.letsencrypt.org/directory`) |
| ZeroSSL | required | 90 d | `https://acme.zerossl.com/v2/DigitalCertificateServer` |
| Google Trust Services | required | 90 d | `https://dv.acme-v02.api.pki.goog/directory` |
| Buypass Go SSL | required | 180 d | `https://api.buypass.com/acme/directory` |
| SSL.com | required | 90 d | |
| Actalis | not required | 90 d | Free tier aimed at Italian customers |
| Sectigo / DigiCert / GlobalSign / Entrust | varies | varies | Commercial ACME on paid SKUs |
| step-ca / HashiCorp Vault PKI / EJBCA | n/a | your policy | Self-hosted standard ACME: point the custom directory preset at it; give the server its root with `ACME_CA_BUNDLE` (a PEM file) so the ACME directory connection is trusted, and give clients the same root — the official CLI via `--ca-cert` / `OPENTUNNEL_CA_CERT` (a CLI variable), visitors via their OS trust store |

## Environment variable overrides

Every field the wizard collects has an environment variable of the
same meaning — the issuer (`ISSUER`), the directory URL (`ACME_URL`),
the contact email (`ACME_EMAIL`), the EAB credentials
(`ACME_EAB_KID`/`ACME_EAB_HMAC_KEY`), the DNS provider
(`DNS_PROVIDER`) and each provider's credentials, and the DNS
propagation wait (`ACME_DNS_PROPAGATION_TIMEOUT_MS`). An explicitly
set variable **wins over** `data/config.json`, which makes them the
override path for automation and unattended installs. The complete
list with defaults lives in
[configuration.md](configuration.md).
