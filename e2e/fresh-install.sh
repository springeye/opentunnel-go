#!/bin/sh
# Fresh-install regression: the "three commands and a browser wizard"
# path, the exact deployment a first-time user makes.
#
#   1. no .env, no data/: `docker compose -f docker-compose.prod.yml
#      up -d` must boot WITHOUT fatal errors, on the local test CA,
#      with the setup wizard reachable on :9090/setup,
#   2. simulate the wizard writing data/config.json (domain + acme +
#      dnspod credentials), recreate the container with the same empty
#      environment, and assert the file's configuration applies
#      ("configuration loaded from config file", issuer=acme accepted,
#      no local-CA fallback),
#   3. tear down.
#
# Run with `sh e2e/fresh-install.sh` (needs Docker; publishes 8443/9090
# on the host, so nothing else may hold them).
set -eu

cd "$(dirname "$0")/.."

# Runs docker compose with every wizard-owned variable stripped from
# the operator's shell; the compose file itself supplies the
# empty-string passthrough, so the server sees no explicit value.
compose_prod() {
  (
    unset ISSUER ACME_EMAIL ACME_EAB_KID ACME_EAB_HMAC_KEY \
      DNS_PROVIDER DNS_HOOK CHALLTESTSRV_URL \
      OPENTUNNEL_DOMAIN CLOUDFLARE_ZONE_ID CLOUDFLARE_API_TOKEN \
      DNSPOD_ID DNSPOD_KEY ALIYUN_ACCESS_KEY_ID ALIYUN_ACCESS_KEY_SECRET \
      AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN \
      AWS_ROUTE53_HOSTED_ZONE_ID HUAWEI_ACCESS_KEY HUAWEI_SECRET_KEY \
      HUAWEI_ZONE_ID ACME_ACCOUNT_KEY_JWK ACME_CA_BUNDLE ACME_URL
    docker compose -f docker-compose.prod.yml "$@"
  )
}

compose_prod down --remove-orphans >/dev/null 2>&1 || true
rm -rf data

echo "--- boot 1: zero environment, fresh data/ ---"
compose_prod up -d --build server

echo "--- waiting for the server ---"
OK=0
i=0
while [ "$i" -lt 60 ]; do
  if curl -fsS -o /dev/null http://127.0.0.1:9090/setup; then
    OK=1
    break
  fi
  i=$((i + 1))
  sleep 2
done
[ "$OK" = 1 ] || {
  echo "FAIL: /setup never answered on :9090" >&2
  compose_prod logs server >&2 || true
  exit 1
}
CODE=$(curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:9090/setup)
[ "$CODE" = "200" ] || { echo "FAIL: /setup returned $CODE" >&2; exit 1; }
compose_prod logs server | grep -q 'local CA' || {
  echo "FAIL: server did not boot on the local CA" >&2
  exit 1
}
if compose_prod logs server | grep -q 'fatal'; then
  echo "FAIL: server logged a fatal on the fresh boot:" >&2
  compose_prod logs server | grep fatal >&2
  exit 1
fi
echo "boot 1 OK: no fatal, local CA, /setup 200"

echo "--- boot 2: wizard config.json survives the rebuild ---"
# What the setup wizard writes (real deployments use the browser; the
# file format and the overlay semantics are identical).
mkdir -p data
cat > data/config.json <<'EOF'
{
  "issuer": "acme",
  "domain": "wizard.example.com",
  "acme_email": "wizard@example.com",
  "dns_provider": "dnspod",
  "dnspod_id": "id-value",
  "dnspod_key": "key-value"
}
EOF
compose_prod up -d --no-deps --force-recreate server

OK=0
i=0
while [ "$i" -lt 60 ]; do
  LOGS=$(compose_prod logs server 2>/dev/null || true)
  if printf '%s' "$LOGS" | grep -q 'configuration loaded from config file'; then
    OK=1
    break
  fi
  case "$(printf '%s' "$LOGS" | grep -c 'fatal')" in
    0) ;;
    *) echo "FAIL: server fatal after the rebuild:" >&2
       printf '%s\n' "$LOGS" | grep fatal >&2
       exit 1 ;;
  esac
  i=$((i + 1))
  sleep 2
done
[ "$OK" = 1 ] || {
  echo "FAIL: config.json never applied after the rebuild" >&2
  compose_prod logs server >&2 || true
  exit 1
}
compose_prod logs server | grep -q 'configuration loaded from config file' || {
  echo "FAIL: rebuilt server did not log the config file load" >&2
  exit 1
}
if compose_prod logs server | grep -q 'INSECURE local test CA'; then
  echo "FAIL: rebuilt server still on the local CA, config.json issuer ignored" >&2
  exit 1
fi
echo "boot 2 OK: config.json applied (acme issuer, no local-CA fallback, no fatal)"

compose_prod down --remove-orphans >/dev/null 2>&1 || true
rm -rf data
echo "PASS"
