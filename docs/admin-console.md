English | [简体中文](admin-console.zh-CN.md)

# Admin console

The server ships a small web management console on its own port.
`ADMIN_LISTEN` defaults to `off`, and with `off` the console does not
exist at all — no listener, no routes. Production compose defaults to
`:9090` with the port published; dev compose keeps it off:

```sh
ADMIN_LISTEN=:9090 ./opentunnel-server
```

## Screenshots

The screenshots below are captured from a throwaway demo stack filled
only with synthetic data (`tunnel.example.com`, `admin@example.com`);
see `website/screenshot.sh` for how to regenerate them.

![Dashboard](/screenshots/dashboard.png)
*Dashboard — tunnel table and traffic cards.*

![New tunnel](/screenshots/tunnels.png)
*Creating a tunnel: the server hands out a random hostname and a one-time token.*

![Tunnel detail](/screenshots/tunnel-detail.png)
*Tunnel detail — certificate state, connection token and actions.*

![Jobs](/screenshots/jobs.png)
*Certificate issuance and renewal jobs.*

![Settings](/screenshots/settings.png)
*Settings — server certificate, domain and CA environment.*

![Backups](/screenshots/backups.png)
*Backups — export and restore the server's data.*

## Accounts and the setup wizard

There is no shared token. The console authenticates with **username +
password** accounts (PBKDF2-HMAC-SHA256, 210k rounds, random salt;
minimum length 8) in three roles:

| Role | Permissions |
| --- | --- |
| `admin` | everything, including creating and deleting accounts |
| `operator` | create/delete/renew tunnels; view dashboard, jobs, logs, live monitor, export |
| `viewer` | read-only (dashboard, jobs, logs, live monitor, export) |

First visit: with **zero accounts**, every console page redirects to
`/setup`. There you create the first account — it becomes the
`admin`. Afterwards `/setup` is permanently closed (404) unless every
account is deleted again.

Right after the account step the **setup wizard** collects (for
browser-only NAS/panel deployments, no shell needed):

1. the public domain,
2. the DNS provider (cloudflare / dnspod / aliyun / route53 / huawei
   / exec) and its credential fields, shown per provider,
3. the ACME contact email,
4. a confirmation summary.

A four-step indicator shows where you are and what is done, submit
buttons show a spinner while the request runs, and validation errors
appear inline with the reason.

Apply writes `data/config.json` (mode 0600) and the server
**re-executes itself** with the new configuration; the apply page
then follows the progress live (configuration saved → restarting →
issuing → issued, polling `/setup/status/json`; it keeps retrying
through the restart's dead window and says so instead of going
blank), and the public `/setup/status` page reports the certificate
state until it is ready (with the expiry). Choosing "Skip" keeps the
insecure local test CA — `local` needs zero configuration and never
uses the wizard.

Under Docker Compose, `docker-compose.yml` forwards `ADMIN_LISTEN`
from your shell (default off; pwsh:
`$env:ADMIN_LISTEN=":9090"`); production compose ships it on with
9090 published.

Sign in at `http://<host>:9090/login`. The session is a random
HttpOnly `SameSite=Lax` cookie backed by an in-memory table (24 h
sliding expiry); every form carries a per-session CSRF token and all
responses carry `X-Frame-Options: DENY`,
`X-Content-Type-Options: nosniff` and `Cache-Control: no-store`.

## Interface language and look

The console speaks **English and Simplified Chinese**; the default is
Chinese. Switch with the 中文 / English control in the page head
(stored in an `admin_lang` cookie). Every page shares one design
system (sidebar navigation, cards, semantic state badges — green
ready/online, amber issuing/pending, red failed — and inline alerts).
Actions the current role cannot perform are not rendered at all.
Write operations answer with a toast (green success, red failure with
the reason) and busy buttons show a spinner; the jobs page refreshes
itself every few seconds whenever it is open.

## Settings, reissue and reconfiguration

The **Settings** page (`/settings`, admin only — operator and viewer
never see the nav item or the page) shows the effective configuration:
the public domain, the issuer mode, the certificate authority
(production/staging badge), the DNS provider, the stored server
certificate with its expiry, and whether `config.json` was applied at
startup. An **About** block at the top shows the server's version
(stamped at release build time; source builds report `dev`) and the
database schema version, next to a **Check for update** button: it
asks GitHub's releases API for the latest published release and
answers "Up to date", a new-version note with a link to the release,
or a failure text. The check is **best-effort** — it fails on offline
or restricted networks (and cached answers are reused for an hour).
The button only informs; upgrading is still done on the server (see
the deployment guide's [Upgrading and rolling
back](operations.md#upgrading-and-rolling-back)). It offers two actions:

- **Reissue the certificate now** — orders a fresh certificate for
  the API domain through the job queue (`POST /settings/reissue`,
  audited). The current certificate keeps serving until the new one
  is installed at job completion, so a reissue never interrupts
  service. Needs `ISSUER=acme` (the local test CA and explicit
  certificate files have nothing to reissue); starting twice while a
  job is already in flight answers "already pending".
- **Reconfigure the server** — the same four-step wizard as the
  first-run setup, under `/reconfigure`, prefilled with the current
  `config.json` values. Credential fields are never echoed back:
  configured ones show "already configured — leave empty to keep",
  and an empty submit keeps the stored value. Apply rewrites the
  config file (anything the wizard does not collect, like
  `admin_listen`, survives), audits the change, restarts the server,
  and the progress page — admin-gated this time, sign in again after
  the restart and you land right back on it — follows the same
  saved → restarting → issuing → ready/failed states.

The certificate-authority step replaces the old staging checkbox with
a **CA preset dropdown**:

| Preset | Writes |
| --- | --- |
| Let's Encrypt (production) — default | clears `acme_url` / EAB |
| Let's Encrypt (staging — test) | `acme_url` = the LE staging directory |
| Google Trust Services (production) | `acme_url` = GTS's production ACME directory (set automatically); requires the **EAB fieldset** — free credentials via `gcloud publicca` (Public CAs) |
| Google Trust Services (test) | `acme_url` = GTS's test ACME directory (set automatically); same EAB requirement |
| ZeroSSL | `acme_url` = ZeroSSL's ACME directory (set automatically), requires **EAB Key ID** + **EAB HMAC key** (generate them in the ZeroSSL console under Dashboard → Developers → ACME) |
| SSL.com | `acme_url` = SSL.com's ACME directory (set automatically); requires the EAB fieldset (a paid CA) |
| Custom | your own `acme_url` (https://), EAB optional |

One shared EAB fieldset serves every preset that needs external
account binding (ZeroSSL, both Google Trust Services presets,
SSL.com); each shows its own hint.

Switching CAs re-registers the ACME account with the new directory on
restart (ACME accounts are per directory; the account key is reused,
registration is never skipped). Existing certificates stay valid but
renewals then go through the new CA.

Changing the **domain** is the one-way door the wizard warns about on
the review page: tunnels live under `<random>.<domain>`, so a new
domain invalidates every existing tunnel hostname and its DNS records
— clients must create new tunnels afterwards.

## Backups

The **Backups** page (`/backups`, admin only) takes one-click online
backups of the SQLite database: **Create backup** runs
`VACUUM INTO` — a consistent snapshot even while the server is
writing — into `data/backups/<UTC-timestamp>-opentunnel.db`,
answers with the file name, and lists every snapshot (file name,
size, age) with a **Download** link per row for taking the file off
the server through the browser. Retention is automatic: at most the
most recent **5** backups are kept, and creating a new one deletes
the oldest. The directory lives next to the database inside the
`data/` bind mount, so snapshots persist like the rest of the data.
To **restore**, follow "Backups and restore" in the
[operations manual](operations.md#backups-and-restore) — stop the server,
replace `data/opentunnel.db` with the snapshot, remove the
stale WAL side files and start again.

## Managing accounts

Admins manage operator/viewer accounts on the `/users` page (no open
registration). Lost the admin password? Use the CLI inside the
container (NAS panels usually have a "container command" box):

```sh
opentunnel-server reset user                # list accounts
opentunnel-server reset user -yes admin     # delete one account
opentunnel-server reset user -all -yes      # delete all: wizard reopens
```

With zero accounts left, the next console visit opens the setup
wizard and the first registration is the new admin. The command
shares the SQLite store safely (WAL + busy timeout), but stopping the
server first (`docker compose stop server`) is the cleanest
procedure.

<!-- screenshot: placeholder — dashboard at / with the tunnel table and top cards -->

## What it does

- **Dashboard** (`/`): one row per tunnel — hostname, live state,
  certificate state badge (challenge / issuing / renewing / ready /
  failed) with the ready expiry, attached-bridge flag, claimed routes,
  created and last-connected times — plus the top cards (tunnels
  online, active connections, pending jobs, rate-limited events).
- **Tunnel page** (`/tunnel/{id}`): certificate details (ID, state,
  chain summary and expiry), CSR identifiers, the tunnel's live bridge
  sessions and carried connections with per-direction byte counts, the
  raw record JSON, and the operations **Renew now** (forces one
  renewal of the stored CSR — re-signed in-process under
  `ISSUER=local`, a `renew` job under `acme`) and **Delete** (a
  second-confirmation page; soft-deletes the tunnel and closes its
  live bridges, exactly like the API's `DELETE`).
- **Create** (`/tunnels/new`): same logic as the API's
  `POST /api/tunnel`; the token is shown **once** on the success page.
- **Jobs** (`/jobs`): the durable issuance jobs — leading with the
  certificate's domains (the API domain for server jobs), each row
  badged with the CA environment the job was ordered against
  (production / staging / ZeroSSL / custom, recorded on the job row),
  the certificate expiry once issued, and the next retry
  as a relative time. Clicking a row expands the full error, exact
  timestamps (created / last attempt / next retry), certificate ID,
  tunnel ID and attempts. The page refreshes itself every few
  seconds while open. The tunnel detail page shows the same
  certificate information through the shared detail block.
- **Backups** (`/backups`): the one-click online snapshots described
  above — create, list, download, keep the newest 5.
- **Export** (`/export`): every stored record as JSONL — the same
  shape the upstream admin export produces, one `StoredTunnel` per
  line — as an attachment download.
- **Logs** (`/logs`): the in-memory ring buffer (1000 entries at
  `LOG_RING_LEVEL`, default info) with level filtering and incremental
  tailing. The stderr log's `LOG_LEVEL`/`LOG_FORMAT` are unchanged;
  the ring is a bypass subscription.
- **Live** (`/live`): a per-second chart of active connections and
  throughput (bytes/s), counters for carried bytes, connection
  opens/closes, resets by reason (client I/O, visitor stall, idle
  timeout, backlog) and job outcomes.

Keep the port firewalled: the accounts are the only thing between the
Internet and tunnel administration. The console is served over plain
HTTP — put it behind a TLS-terminating proxy on a real deployment.
