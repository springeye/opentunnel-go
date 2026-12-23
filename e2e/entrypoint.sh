#!/bin/sh
# e2e client container entrypoint: serve the local echo application the
# tunnel points at, then stay up while e2e/smoke.sh drives the CLI.
set -eu

mkdir -p /var/www
cat > /var/www/index.html <<EOF
hello from the opentunnel-go e2e echo
EOF

# busybox httpd lives in busybox-extras on modern alpine.
apk add --no-cache busybox-extras >/dev/null 2>&1 || true
if ! command -v httpd >/dev/null 2>&1; then
  echo "httpd unavailable" >&2
  exit 1
fi

# The binary arrives over a Windows bind mount without the exec bit;
# copy it into a writable location and fix the mode once.
cp /usr/local/bin/opentunnel /tmp/otbin
chmod +x /tmp/otbin

# Runtime dir the CLI requires (0700, owned by the current user).
mkdir -p "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"

exec httpd -f -p 4096 -h /var/www
