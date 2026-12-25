#!/bin/sh
# Online backup of the server's SQLite database.
#
# The database runs in WAL mode, so a plain copy of the files can be
# torn. This script uses the sqlite3 `.backup` command inside a
# temporary container instead: it takes a consistent snapshot while the
# server keeps running. The runtime image has no sqlite3, so the
# snapshot runs on alpine with the sqlite package added on the fly.
#
# Usage: scripts/backup.sh
# Output: data-backups/<timestamp>-opentunnel.db
#
# Restore: stop the server, replace data/opentunnel.db (and remove
# data/opentunnel.db-wal / -shm), start the server. See
# docs/operations.md ("Backups and restore") for the full procedure and
# what the database contains (it holds the ACME account key).
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DATA_DIR="$ROOT/data"
BACKUP_DIR="$ROOT/data-backups"
DB_FILE="opentunnel.db"

if [ ! -f "$DATA_DIR/$DB_FILE" ]; then
    echo "no database at $DATA_DIR/$DB_FILE" >&2
    exit 1
fi
mkdir -p "$BACKUP_DIR"

STAMP="$(date +%Y%m%d-%H%M%S)"
OUT="$STAMP-$DB_FILE"

docker run --rm \
    -v "$DATA_DIR":/data \
    -v "$BACKUP_DIR":/backups \
    alpine:3.21 \
    sh -c "apk add --no-cache sqlite >/dev/null && sqlite3 /data/$DB_FILE \".backup '/backups/$OUT'\" && chmod 0600 /backups/$OUT"

echo "backup written to data-backups/$OUT"
