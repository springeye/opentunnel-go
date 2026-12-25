#!/usr/bin/env bash
# Regenerate the admin-console screenshots in website/static/screenshots/.
# Re-run this after any admin-console UI change; it is idempotent: it
# tears down any previous demo stack, starts a fresh throwaway one
# (Pebble ACME, synthetic data only: tunnel.example.com,
# admin@example.com), captures 6 PNGs, and removes the demo stack.
#
# Everything runs in containers through wslc (the reference container
# engine here); on a standard docker host replace `wslc` with `docker`.
# Outputs land in website/static/screenshots/ and are committed.
set -euo pipefail
export MSYS_NO_PATHCONV=1   # git-bash: keep --entrypoint /app and /data mounts intact
cd "$(dirname "$0")/.."

repo="$(pwd -W 2>/dev/null || pwd)"      # Windows-style path for mounts
data="$repo/.screenshot-data"            # throwaway demo database
out="$repo/website/static/screenshots"
proxy="${HTTPS_PROXY:-http://127.0.0.1:7897}"

server="opentunnel-demo-server"
node_c="screenshot-node"
demo_containers="$server $node_c pebble challtestsrv"

cleanup() {
  for c in $demo_containers; do wslc remove --force "$c" >/dev/null 2>&1 || true; done
}
trap cleanup EXIT

echo "== cleaning up any previous demo stack"
cleanup
mkdir -p "$out"
rm -rf "$data"; mkdir -p "$data"

echo "== ensuring images"
echo "== building the server image fresh (screenshots must reflect the current UI)"
wslc build --build-arg GOPROXY=https://goproxy.cn,direct -t opentunnel-go:dev .
for img in ghcr.io/letsencrypt/pebble:latest ghcr.io/letsencrypt/pebble-challtestsrv:latest; do
  wslc inspect "$img" >/dev/null 2>&1 || HTTPS_PROXY="$proxy" wslc pull "$img"
done
wslc inspect node:22-bookworm >/dev/null 2>&1 || {
  wslc pull docker.1ms.run/library/node:22-bookworm \
    || wslc pull docker.m.daocloud.io/library/node:22-bookworm
  wslc tag docker.1ms.run/library/node:22-bookworm node:22-bookworm 2>/dev/null \
    || wslc tag docker.m.daocloud.io/library/node:22-bookworm node:22-bookworm
}

echo "== starting demo stack (Pebble ACME, challtestsrv DNS)"
wslc network create opentunnel-acme >/dev/null 2>&1 || true
wslc run -d --name challtestsrv --network opentunnel-acme \
  --entrypoint /app ghcr.io/letsencrypt/pebble-challtestsrv:latest \
  -dnsserver :8053 -management :8055 -http01 "" -https01 "" -tlsalpn01 "" -doh "" >/dev/null
wslc run -d --name pebble --network opentunnel-acme \
  -v "$repo/pebble-config-eab.json:/test/config/pebble-config-eab.json" \
  -v "$repo/testdata/pebble-tls-cert.pem:/certs/pebble-tls-cert.pem" \
  -v "$repo/testdata/pebble-tls-key.pem:/certs/pebble-tls-key.pem" \
  --entrypoint /app ghcr.io/letsencrypt/pebble:latest \
  -config /test/config/pebble-config-eab.json -dnsserver challtestsrv:8053 >/dev/null
wslc run -d --name "$server" --network opentunnel-acme \
  -p 127.0.0.1:9090:9090 -p 127.0.0.1:8080:8080 \
  -v "$data:/data" \
  -v "$repo/testdata/pebble-tls-cert.pem:/certs/pebble-tls-cert.pem:ro" \
  -e OPENTUNNEL_DOMAIN=tunnel.example.com \
  -e ADMIN_LISTEN=:9090 \
  -e ISSUER=acme \
  -e ACME_URL=https://pebble:14000/dir \
  -e ACME_EMAIL=admin@example.com \
  -e ACME_EAB_KID=kid-1 \
  -e ACME_EAB_HMAC_KEY=zWNDZM6eQGHWpSRTPal5eIUYFTu7EajVIoguysqZ9wG44nMEtx3MUAsUDkMTQ12W \
  -e DNS_PROVIDER=challtestsrv \
  -e CHALLTESTSRV_URL=http://challtestsrv:8055 \
  -e ACME_CA_BUNDLE=/certs/pebble-tls-cert.pem \
  opentunnel-go:dev >/dev/null

echo "== waiting for the server"
for i in $(seq 1 60); do
  if wslc exec "$server" wget -qO- http://127.0.0.1:8080/health 2>/dev/null | grep -q '"ok"'; then
    break
  fi
  [ "$i" = 60 ] && { echo "server did not become healthy"; exit 1; }
  sleep 2
done

echo "== installing playwright in the capture container (cached)"
wslc volume create opentunnel-screenshot-npm >/dev/null 2>&1 || true
wslc volume create opentunnel-screenshot-browsers >/dev/null 2>&1 || true
wslc run -d --name "$node_c" --network opentunnel-acme \
  -v "$repo:/repo" \
  -v opentunnel-screenshot-npm:/root/.npm \
  -v opentunnel-screenshot-browsers:/root/.cache/ms-playwright \
  -w /repo/website -e OUT_DIR=/repo/website/static/screenshots \
  node:22-bookworm sleep infinity >/dev/null

wslc exec -w /repo/website "$node_c" bash -c "printf 'deb http://mirrors.ustc.edu.cn/debian bookworm main\ndeb http://mirrors.ustc.edu.cn/debian bookworm-updates main\n' > /etc/apt/sources.list && apt-get update -qq >/dev/null && npm install --no-save playwright >/dev/null && PLAYWRIGHT_DOWNLOAD_HOST=https://cdn.npmmirror.com/binaries/playwright npx playwright install chromium --with-deps"

echo "== capturing screenshots"
wslc exec -w /repo/website \
  -e ADMIN_BASE=http://opentunnel-demo-server:9090 \
  -e API_BASE=http://opentunnel-demo-server:8080 \
  -e OUT_DIR=/repo/website/static/screenshots \
  "$node_c" node screenshot.mjs

echo "== stopping the demo stack"
cleanup
echo "done: $out"
