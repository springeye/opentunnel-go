# opentunnel-go

A single-binary Go reimplementation of the
[anomalyco/opentunnel](https://github.com/anomalyco/opentunnel) blind-TLS
tunnel server. It is fully interoperable with the official clients: the Rust
CLI, the `@opentunnel/client` SDK, and the hosted service's own protocol.

A blind-TLS tunnel gives a device behind NAT a public HTTPS URL without ever
seeing the traffic. The device (the *client*) holds the tunnel's private key
and terminates TLS locally; the server only relays encrypted records:

```text
visitor                          server                       your machine
   |                               |                               |
   |  TLS SNI: app.<id>.localhost  |                               |
   |  -------------------------->  :8443  SNI relay picks tunnel   |
   |                               |  --- open conn over WS --->   bridge
   |                               |                               |  TLS handshake
   |                               |     <== encrypted bytes ==>   |  (blind to server)
   |                               |                               |
   |                               |                          local app :4096
```

Differences from the upstream server: SQLite instead of MySQL, Docker-based
deployment, and no ACME issuer yet (`ISSUER` only supports `local`).

## Quick start

```sh
docker compose up -d server
curl http://localhost:8080/health
```

Point the official CLI at it (from the upstream repository) and expose a
local application on port 4096:

```sh
export OPENTUNNEL_API=http://localhost:8080
opentunnel --ca-cert data/local-ca.pem route add 4096
```

The CLI prints the route URL, `https://<route>.<id>.localhost:8443`. Most
systems resolve `*.localhost` to loopback, so a visitor works without any
DNS setup:

```sh
curl --resolve '<route>.<id>.localhost:8443:127.0.0.1' \
  --cacert data/local-ca.pem \
  https://<route>.<id>.localhost:8443/
```

## Official client interoperability

The server speaks the same protocol as `anomalyco/opentunnel` (see
upstream `docs/protocol.md`): provisioning over the HTTP API with a
client-generated P-256 key and CSR, certificate signing by the local CA, and
one bridge WebSocket per client session using the `opentunnel`
subprotocol at `/api/tunnel/:id/connect`.

With `HTTP_MODE=serve` (the compose default), the plaintext API on `:8080`
serves the whole app, which is the upstream local-development convention:
set `OPENTUNNEL_API=http://localhost:8080` and trust
`data/local-ca.pem` via `--ca-cert` (or `OPENTUNNEL_CA_CERT`). For production
on a real domain, map `:443` to `:8443`, keep `HTTP_MODE=redirect` (it
answers `/health` and 301s everything else to HTTPS), and use ACME — which
this implementation does not yet support; the local CA signs everything.

## Configuration

All configuration is environment variables; matching CLI flags exist and
win when both are set.

| Variable | Default | Meaning |
| --- | --- | --- |
| `OPENTUNNEL_DOMAIN` | `localhost` | Tunnel domain; `<route>.<id>.<domain>` hostnames |
| `TLS_LISTEN` | `:8443` | SNI relay listen address |
| `HTTP_LISTEN` | `:8080` | HTTP API listen address (`off` disables) |
| `HTTP_MODE` | `serve` | `serve` (whole app on this port) or `redirect` (`/health` stays 200, rest 301 to HTTPS) |
| `LOG_LEVEL` | `info` | Log verbosity |
| `LOG_FORMAT` | `json` | `json` (one object per line) or `text` |
| `DATABASE_FILE` | `./data/opentunnel.db` | SQLite database path |
| `ISSUER` | `local` | Certificate issuer; only `local` (ACME v2 planned) |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | unset | Explicit API-domain certificate; both or neither, wins over the local CA |
| `LOCAL_CA_FILE` | `./data/local-ca.pem` | Where the local CA certificate is written |
| `LOCAL_CA_VALIDITY_DAYS` | `90` | Locally signed certificate validity, clamped to at least 45 |
| `CONNECTION_IDLE_TIMEOUT_MS` | `900000` | Reset a carried connection quiet this long both ways |
| `HALF_CLOSE_TIMEOUT_MS` | `60000` | The other direction must move this long once either has ended |
| `CREATE_RATE_PER_HOUR` / `CREATE_RATE_BURST` | `30` / `10` | Tunnel creations per client address (IPv6 by /64); `0` disables |
| `ISSUANCE_RATE_PER_DAY` / `ISSUANCE_RATE_BURST` | `5` / `5` | New certificates (binds with a new CSR) per tunnel; `0` disables |
| `ISSUANCE_BACKLOG_LIMIT` | `200` | While more certificates are `issuing`, create and bind answer 503; `0` disables |
| `TRUSTED_PROXY_RANGES` | `off` | CIDRs whose `CF-Connecting-IP` names the client; unset/off trusts none and uses the TCP peer address |
| `BUFFERED_BYTES_LIMIT` | `268435456` | Bytes of connection data held in memory at once |

## Differences from upstream

- **SQLite** (`modernc.org/sqlite`, pure Go) instead of MySQL.
- **`ISSUER` only `local`**: no ACME v2 / DNS-01 yet (planned).
- **No** mesh (multiple regions), analytics, admin API, export, or website.
- **No PROXY protocol on the ingress**: `TRUSTED_PROXY_RANGES` defaults to
  `off` and `CF-Connecting-IP` is ignored unless trusted ranges are set.
  Routes themselves still support client-side `--proxy-protocol`.
- **Docker-based** development and deployment; the host needs no Go
  toolchain.

## Development

Everything runs in containers — never run `go` on the host:

```sh
docker compose run --rm test sh -c "go vet ./... && go test ./... -count=1 -timeout 300s"
docker compose run --rm -e CGO_ENABLED=1 test sh -c \
  "apk add --no-cache gcc musl-dev >/dev/null 2>&1 && go test -race ./... -count=1 -timeout 600s"
docker build -t opentunnel-go:dev .
docker compose up -d server
```

With [go-task](https://github.com/go-task/task) installed, the same commands
are `task test / vet / build / up / down / logs / debug` (`task race` runs
the race build). The conformance vectors from upstream `docs/protocol.md`
live in `spec/` and are exercised by the tests.

### End-to-end smoke with the official CLI

`e2e/smoke.sh` runs the official Rust CLI (v0.7.0) in a container against
this server, provisions a tunnel, attaches, and fetches the echo page
through the visitor path. Fetch the Linux x64 CLI binary first (kept out of
git via `.gitignore`):

```sh
gh release download v0.7.0 -R anomalyco/opentunnel \
  -p 'opentunnel-linux-x64.tar.gz' -D e2e
tar -xzf e2e/opentunnel-linux-x64.tar.gz -C e2e
sh e2e/smoke.sh
```

## License

MIT — see [LICENSE](LICENSE).
