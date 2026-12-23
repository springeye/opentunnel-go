#!/bin/sh
# End-to-end smoke: run the official CLI (Rust) against opentunnel-go
# in containers and fetch the echo page through the visitor path.
#
#   1. start the server container on a fresh data/,
#   2. start the client container (echo app on :4096 + the official CLI),
#   3. `opentunnel route add 4096 --name e2e`: provisions the tunnel
#      (HTTP API + local CA certificate) and attaches via the bridge
#      WebSocket,
#   4. read the printed route URL,
#   5. curl the tunnel through the server's SNI relay (:8443) from the
#      visitor container, asserting the echo page.
#
# Prerequisite: the Linux x64 CLI binary at e2e/opentunnel
# (see README, "Official client interoperability"). Run with `sh e2e/smoke.sh`.
set -eu

cd "$(dirname "$0")/.."

rm -rf data
docker compose --profile e2e down --remove-orphans >/dev/null 2>&1 || true

docker compose up -d --build server
docker compose --profile e2e up -d client visitor

# Provision and attach with the official CLI (OPENTUNNEL_API and
# OPENTUNNEL_CA_CERT come from the compose service environment).
echo "--- official CLI: route add + status ---"
OUT=$(mktemp)
docker compose --profile e2e exec -T client sh -c '
  otbin() { [ -x /tmp/otbin ] && { /tmp/otbin "$@"; return; }; opentunnel "$@"; }
  otbin route add 4096 --name e2e
  sleep 2
  otbin status
' | tee "$OUT"

# The route URL is printed by route add.
URL=$(grep -o "https://[A-Za-z0-9.-]*\.localhost\(:[0-9]*\)\?" "$OUT" | head -n 1 || true)
HOST=$(printf '%s' "$URL" | sed 's#https://##; s#:[0-9]*$##')
if [ -z "$HOST" ]; then
  echo "FAIL: no route URL found in CLI output" >&2
  exit 1
fi
echo "route URL: $URL (host: $HOST)"

# Visitor path: through the SNI relay on :8443, trusting the local CA.
echo "--- visitor curl ---"
# CURLOPT_RESOLVE needs an IP address, not a hostname.
SERVER_IP=$(docker compose --profile e2e exec -T visitor getent hosts server | awk '{print $1; exit}')
# //ca.pem: the double slash survives the MSYS path conversion that would
# otherwise rewrite the container path to a Windows one.
RESULT=$(docker compose --profile e2e exec -T visitor \
  curl -sS --resolve "$HOST:8443:$SERVER_IP" --cacert //ca.pem \
  "https://$HOST:8443/")
printf '%s\n' "$RESULT"
printf '%s\n' "$RESULT" | grep -q 'e2e echo' || {
  echo "FAIL: echo page not served through the tunnel" >&2
  exit 1
}

echo "--- server attach evidence ---"
docker compose logs server | grep -E 'bridge attached|local CA issued' | head -n 5 || true

docker compose --profile e2e down --remove-orphans >/dev/null 2>&1 || true
echo "PASS"
