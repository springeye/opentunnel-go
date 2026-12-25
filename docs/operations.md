[English](operations.md) | [简体中文](operations.zh-CN.md)

# Operations

Day-to-day running of a deployed server: reconfiguration, accounts,
backups, restore, upgrades and rollback. For the initial deployment
see [deploy.md](deploy.md); for ports, proxies and DNS topology see
[deploy-reference.md](deploy-reference.md).

## Changing the configuration later

Everything the setup wizard collected can be changed afterwards from
the console: sign in as an **admin**, open **Settings** (`/settings`)
and use **Reconfigure the server**. The wizard comes prefilled with
the current values; credential fields stay empty ("already
configured — leave empty to keep") so secrets never echo back, and
empty submits keep the stored values. Apply rewrites
`data/config.json`, audits the change and restarts the server; after
signing in again you land on the progress page (saved → restarting →
issuing → ready/failed).

The email & CA step doubles as the **certificate-authority switch**:
the preset dropdown covers Let's Encrypt production and staging,
**Google Trust Services** (production and test), **ZeroSSL** (paste
the EAB Key ID and HMAC key from the ZeroSSL console, Dashboard →
Developers → ACME) and **SSL.com** — the latter three all require
external account binding (GTS's EAB credentials come free via
`gcloud publicca`; SSL.com is a paid CA) — plus any custom ACME
directory; every preset sets the directory URL automatically.
Switching CAs re-registers the ACME account with the new directory
on restart; existing certificates stay valid, renewals go through
the new CA.

**Changing the domain** invalidates every existing tunnel hostname —
tunnels live under `<random>.<domain>`, so the old hostnames and
their DNS records stop applying. Existing tunnels keep their records,
but clients must create new tunnels under the new domain. The review
page repeats this warning before you apply.

**Reissuing the server certificate**: Settings also has a manual
**Reissue the certificate now** button (`ISSUER=acme` only) — useful
after a CA switch or a revoked certificate. It orders through the job
queue and never interrupts serving: the old certificate stays live
until the new one is installed.

## Admin console in production

Production compose ships the console on `:9090` (published) with
**account login** — no token. The first visit to `/setup` creates the
admin account and walks through the configuration wizard (see
[admin-console.md](admin-console.md), "Accounts and the setup wizard").

- Keep 9090 firewalled, or publish it as `127.0.0.1:9090:9090` in an
  override file so only local processes reach it; access it through
  an SSH tunnel otherwise.
- The console's own listener is plain HTTP. Terminate TLS in front
  (a reverse proxy such as nginx/Caddy with a certificate) when it is
  reached over a network.
- Accounts: `admin` (everything, user management), `operator` (tunnel
  operations + all views), `viewer` (read-only). Admins manage them
  on the `/users` page.
- `ADMIN_LISTEN=off` in an override file removes the console
  entirely.
- The wizard writes `data/config.json` (mode 0600) — it holds DNS
  credentials, so treat it like a secret: it is inside `data/`, which
  the backup section below covers.

**Lost the admin password?** Stop the server (cleanest), then
in the container: `opentunnel-server reset user [-all] [-yes]`.
With zero accounts the setup wizard reopens and the next
registration is the new admin. The reset command shares the SQLite
store safely (WAL + busy timeout), so a short overlap with a
running server is tolerable, but prefer stop → reset → start.

## Backups and restore

Everything persistent lives in `./data/`: the SQLite database
(`data/opentunnel.db`, WAL mode), the setup wizard's
`data/config.json` (mode 0600, holds the DNS provider credentials)
and, under `ISSUER=local` only, the local
CA. Under `ISSUER=acme` the database additionally holds the ACME
account key (a P-256 JWK generated on first use when
`ACME_ACCOUNT_KEY_JWK` is unset):

- **A leaked database means a leaked ACME account key.** Whoever holds
  it can act as your account at the ACME provider (request/revoke
  certificates for your account). Keep backups mode 0600, never commit
  or upload them anywhere unprotected, and treat `data/` itself the
  same way on the host.
- **Losing the database loses all issuance state**: tunnels, stored
  CSRs, the ACME account key, the jobs. Certificates already issued
  remain valid until expiry on the clients, but the server cannot
  renew them (a fresh database starts a fresh ACME account). Back up
  regularly.

### Backup (one click in the admin console — the primary path)

Sign in to the admin console as an **admin** and open **Backups**
(`/backups`): click **Create backup** and the server takes a
consistent online snapshot of the database (`VACUUM INTO`, no
downtime) into `data/backups/<timestamp>-opentunnel.db`,
then lists it with a **Download** link — take the file off the
server through your browser. At most the most recent **5** snapshots
are kept (creating a new one deletes the oldest). This is the
recommended path: no shell, no extra containers, works on any NAS
with a browser.

Keep the output directory (and every downloaded snapshot) out of any
public or synced location — a leaked database means a leaked ACME
account key (see the warning above).

### Backup (server-side script — the alternative for cron jobs)

For scheduled or fully unattended backups, the server-side script
still exists:

```sh
scripts/backup.sh          # writes data-backups/<timestamp>-opentunnel.db
```

The script uses sqlite3's `.backup` command in a temporary container,
so the snapshot is consistent even while the server is writing (WAL).
Prefer the console's Backups page for everyday use; use this when a
cron job must take the snapshot without anyone clicking a button.

### Restore

```sh
docker compose -f docker-compose.prod.yml stop server
# replace the database and remove stale WAL side files
mv data/backups-copy.db data/opentunnel.db      # the snapshot to restore
rm -f data/opentunnel.db-wal data/opentunnel.db-shm
docker compose -f docker-compose.prod.yml up -d server
```

Restoring a snapshot older than the current database rolls back tunnel
identities and issuance state to that moment; clients keep their local
identity and re-attach, and certificates recorded as issued in the
snapshot resume renewing normally.

### Data directory permissions

The image runs the server as a **non-root user** (`app`, the Alpine
system account, uid/gid 100 — verify with `docker compose -f
docker-compose.prod.yml exec server id` if it matters for your setup).
Files the container creates in the bind mount are owned by that uid,
so on the host:

- if `data/` is not writable by uid 100, run `chown -R 100:100 data`
  once before starting (or `chown -R 100:100` after a restore);
- otherwise no manual `chown` is needed.

Independently of ownership, restrict `data/` and `data-backups/` to
the user running Docker Compose: `chmod 700 data data-backups` and
keep backups at `0600` (the backup script does this for its own
output).

## Upgrading and rolling back

The Settings page of the admin console can **check for a new
version** (best-effort query of the GitHub releases API); the upgrade
action itself is still performed on the server, following the steps
below. Image registries and tag pinning are described in
[deploy-reference.md](deploy-reference.md#images-and-version-pinning).

### Upgrade

```sh
# 1. Back up first — mandatory. The upgrade may apply SQLite schema
#    migrations, and the backup is the only rollback path for the data.
#    Either click Create backup on the console's Backups page or run:
scripts/backup.sh

# 2. Move to the new version: bump the pinned tag in the compose file
#    (or override), then pull the new image
docker compose -f docker-compose.prod.yml pull

# 3. Recreate the container
docker compose -f docker-compose.prod.yml up -d server

# 4. Watch startup and issuance
docker compose -f docker-compose.prod.yml logs -f server
```

### Schema migrations

The store uses versioned migrations (`internal/store/store.go`): a
`schema_migrations` table records the applied version, and every start
applies pending migrations in order (versions 1–6 exist today; version 6 added the certificate jobs'
directory column; all
have been additive — new tables/columns, no rewrites). Reopening an
already-migrated database is a no-op. Migrations are **forward-only**:
there are no down migrations. Rollback of the binary after a schema
bump has worked so far only because the migrations were additive — an
older binary reading a newer schema is not guaranteed to work with
future migrations. This is why the backup in step 1 is mandatory: if
an upgrade must be undone after a schema migration, restore the
database snapshot from before it.

### Rollback

```sh
# 1. Stop and roll the image back: set the pinned tag in the compose
#    file (or override) back to the previous release, then
docker compose -f docker-compose.prod.yml stop server
docker compose -f docker-compose.prod.yml pull

# 2. If the failed version migrated the schema (check the logs for
#    "migration"), restore the pre-upgrade database snapshot
#    (see "Backups and restore" above); otherwise skip this.
rm -f data/opentunnel.db-wal data/opentunnel.db-shm   # only with the restore
cp data-backups/<timestamp>-opentunnel.db data/opentunnel.db

# 3. Start again
docker compose -f docker-compose.prod.yml up -d server
```

---

Back to [deploy.md](deploy.md).
