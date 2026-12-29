[English](using.md) | [简体中文](using.zh-CN.md)

# Using your server from clients

Deploying the server gets you the relay. To actually expose an
application, a client runs on the machine that hosts the app: the
official CLI, or the `@opentunnel/client` TypeScript SDK from inside
your own process.

Three concepts, briefly:

- **Tunnel** — one device identity. The client generates a key pair,
  the server signs its certificate, and the tunnel gets a hostname
  (`<id>.<domain>`).
- **Route** — a name under that hostname (`<route>.<id>.<domain>`)
  mapped to a local `host:port` target on your machine.
- **Local TLS termination** — the visitor's TLS session ends on *your*
  machine, which holds the private key. The server only relays
  encrypted records and never sees plaintext.

**Warning: a route URL is a capability URL, not an authenticated
endpoint.** Anyone who knows the URL can reach the application
> behind it — there is no login prompt on the tunnel itself. Treat
> every URL you print or send in a chat as public: use unguessable
> route names, put your own auth in front of the application, and
> remove the route when you are done.

## Install the official CLI

```bash
curl -fsSL https://opentunnel.xyz/install | sh   # Linux and macOS
brew install anomalyco/tap/opentunnel               # macOS (Homebrew)
yay -S opentunnel-bin                                # Arch Linux (AUR)
npm install -g opentunnel                                   # npm launcher package
cargo install opentunnel-cli                        # from source, any platform
```

Prebuilt binaries are published for **Linux and macOS** on x64 and
arm64. There is no official Windows build: on Windows, install inside
WSL, or compile with `cargo install opentunnel-cli` from a Rust
toolchain.

## Point the CLI at your server

The CLI defaults to the hosted service at `opentunnel.xyz`. For
your own deployment, set `OPENTUNNEL_API` to the server's API
address — the `https://<domain>` you deployed, or `http://<lan-ip>:8080`
when the server runs in compose's `serve` HTTP mode on a LAN:

```bash
export OPENTUNNEL_API=https://tunnel.example.com
# or on a LAN trial:
export OPENTUNNEL_API=http://192.168.1.10:8080
```

Which certificate the API presents decides whether you need one more
setting:

- **`ISSUER=local`** (the default test CA): the API and route
  certificates are signed by the server's local CA, which no system
  trusts by default. Point the client at it — it is written to
  `data/local-ca.pem` next to the database on the server; copy that
  file to your machine:

  ```bash
  opentunnel --ca-cert /path/to/local-ca.pem route add 4096
  # or export OPENTUNNEL_CA_CERT=/path/to/local-ca.pem once
  ```

  `up` and `route add` register the background service with that file,
  so it keeps trusting the CA after a restart.

- **`ISSUER=acme`**: certificates come from a public CA (Let's
  Encrypt, ZeroSSL, …) and are trusted by every client out of the box.
  No `--ca-cert` needed.

### Corporate proxies

If your machine reaches the internet through a TLS-inspecting corporate
proxy whose CA is already installed system-wide, the CLI trusts it via
the OS store — no configuration. `SSL_CERT_FILE` / `SSL_CERT_DIR`
replace the OS store when set.

For a CA that is not in the OS store, pass `--ca-cert` (or
`OPENTUNNEL_CA_CERT`) with a PEM file as shown above. For HTTP
proxies, the CLI follows `HTTPS_PROXY` (for an `https://` API),
`HTTP_PROXY` (for an `http://` API), then `ALL_PROXY`, minus hosts in
`NO_PROXY`:

```bash
HTTPS_PROXY=http://user:pass@proxy.corp:3128 opentunnel up
```

Only `http://` and `https://` proxies are supported; a SOCKS proxy
stops the tunnel with an error. A systemd or launchd service does not
inherit your shell's variables — put them in
`~/.config/environment.d/proxy.conf` (systemd) or use
`launchctl setenv` (macOS), then restart with
`opentunnel down && opentunnel up`.

## Manage routes

```bash
opentunnel route add 3000                       # <random>.<hostname> → 127.0.0.1:3000
opentunnel route add 3000 --name api            # api.<hostname> instead of a random name
opentunnel route add 127.0.0.1:8080 --name @    # the hostname itself
opentunnel route remove api
opentunnel route list
opentunnel status                        # tunnel, routes, and connection
opentunnel up                            # connect without adding a route
opentunnel down                          # stop the background service
opentunnel serve                         # foreground, for containers and debugging
opentunnel delete --yes                  # delete the tunnel for good
```

`route add` creates the tunnel if needed, starts the background
service, and prints the route URL. A route name is either `@` (the
tunnel hostname itself) or a single lowercase DNS label — `api` gives
`https://api.<id>.<domain>`.

Re-adding the same target (or the same `--name`) with different
options updates that route: `opentunnel route add 3000` after a
PROXY-protocol route turns the header off again.

Every command takes `--profile <name>` (or `OPENTUNNEL_PROFILE`) and
defaults to the `default` profile. A profile is one tunnel, so one URL
per device is the norm; apps using `@opentunnel/client` add their
own routes to the same tunnel. Where systemd (Linux) or launchd
(macOS) is available, the service is registered to start at login as
`opentunnel-<profile>.service` / `xyz.opentunnel.<profile>`;
elsewhere it runs as a plain background process until reboot. It
reconnects with backoff, applies route edits within a few seconds, and
picks up renewed certificates without dropping connections. Its log is
shown by `opentunnel status`.

Files and logs (XDG layout; defaults are `~/.config`,
`~/.local/share`, `~/.local/state`):

```text
~/.config/opentunnel/<profile>.toml                 declarative route config, safe to commit
~/.local/share/opentunnel/<profile>/                identity and credentials — never commit
~/.local/state/opentunnel/<profile>/daemon.log      service log
~/.local/state/opentunnel/<profile>/last-error.json last failure, for diagnosing
```

## PROXY protocol

```bash
opentunnel route add 3000 --proxy-protocol v2   # v1 or v2
```

`--proxy-protocol` writes a PROXY protocol header with the visitor's
address and port before each connection's data, leaving the data
unchanged. Use it when the target application needs to see the
visitor's real IP (for logging, rate limiting, or access control) and
is configured to expect the header. The target must listen on
loopback; an application that does not parse the header will see it as
garbage prefix bytes.

## TypeScript SDK

`@opentunnel/client` does the same from inside a Node, Bun or Deno
process — TLS terminates in your process, no separate binary:

```ts
import { create } from "@opentunnel/client"

const client = create({ api: "https://tunnel.example.com" })
const connection = await client.tunnel.connect({
  routes: { api: "127.0.0.1:3000" },
})
console.log(connection.urls.api) // https://api.<id>.tunnel.example.com
```

`connect` resolves once the bridge first attaches and reconnects with
backoff until `connection.close()`. `connection.setRoutes({ … })`
edits routes at runtime. With `ISSUER=local`, the runtime must trust
the server's local CA (for Node:
`NODE_EXTRA_CA_CERTS=/path/to/local-ca.pem`); corporate-proxy
considerations are in the SDK README. The SDK shares the on-disk
layout with the CLI, so a tunnel created by one can be used by the
other.

## Exposing a dev server from an OpenCode session

You have OpenCode running an agent on a project with a dev server
(say, Vite on port 5173) and want to show the result to someone — a
colleague, or your own phone. Ask the agent to:

1. **Expose the port** — the agent runs:

   ```bash
   OPENTUNNEL_API=https://tunnel.example.com \
   OPENTUNNEL_CA_CERT=/path/to/local-ca.pem \
   opentunnel route add 5173 --name preview
   ```

   (omit `--name preview` for an unguessable random route, omit the
   `CA` variable when the server uses `ISSUER=acme`).

2. **Share the printed URL** — the command prints
   `https://preview.<id>.tunnel.example.com`. Send it to the person,
   or open it on your phone: it now serves your local dev server.

3. **Clean up when done** — the URL works for as long as the route
   exists, so have the agent run:

   ```bash
   opentunnel route remove preview
   ```

**Warning: the dev server is now on the public internet.** Anyone holding the
> URL can use it — including frameworks' HMR websockets and any
> debug endpoints the dev server exposes. Prefer random route names,
> keep the session short, and always `route remove` when finished.

## Pair the OpenCode web UI and app (`opencode pair`)

The previous section exposes **a port** for someone to look at. Pairing
exposes **the OpenCode agent itself**: `opencode pair` prints a one-time
link (single use, expires after 5 minutes) that connects a browser or
the OpenCode app to the OpenCode server running on your machine.
Opening the link logs the browser in with a session cookie and loads
the web UI; the app pairs by scanning a QR code or pasting the link
into its server address field. Paired sessions stay logged in until you
change the server password (the cookie itself expires after 400 days).

**Local pairing.** The server listens on localhost only — port
**28894** on Windows (49374 on macOS, Linux and WSL); `opencode service
status` prints the current address. Behind SSH, forward the port with
`ssh -L` and open the printed link locally:

```bash
opencode pair
```

For local use the server is tuned with
`opencode service set hostname/port/password/cors`, and `opencode serve`
runs a standalone foreground server if you prefer not to use the
session-managed one.

**Remote pairing through your own server.** `opencode pair --remote`
pairs via the remote address, so you can reach your agent from
anywhere. By default it goes through the public relay `opentunnel.xyz`;
to use your own OpenTunnel server, set `OPENTUNNEL_API` in **two
places** — pairing creates the tunnel from your shell, and the
background server connects to it:

```bash
opencode service set env OPENTUNNEL_API https://tunnel.example.com
OPENTUNNEL_API=https://tunnel.example.com opencode pair --remote
```

- The first `--remote` run asks for confirmation ("your OpenCode
  server will be exposed to the public internet; traffic is end-to-end
  encrypted; connecting requires the server password"). Non-interactive
  terminals must pass `--yes`.
- **NAS deployments with non-standard ports: append `:8443` to the
  printed pairing link by hand** — the same rule as route URLs, see
  [Non-standard ports](#non-standard-ports-nas-deployments). Or skip
  the hand-editing: once the tunnel is online, `pair --url` prints a
  fresh link that already carries the port, with a QR code that scans
  — see [the Tip on fresh ported pairing
  links](#tip-fresh-ported-pairing-links).
- One device keeps a single tunnel, and it is bound to the relay that
  created it. To switch relays, clear the old identity first — see
  [Moving to another relay](#moving-to-another-relay).
- Turn remote access off with `opencode service set remote false`.

Finally, when your OpenCode server sits behind a reverse proxy or is
reachable at some other public HTTP(S) address, pass `--url <url>` to
`opencode pair` and the printed pairing link uses that address instead.

### Moving to another relay

The client identity `opencode pair --remote` creates and persists (in
`~/.local/share/opentunnel/default/` — same shape on Windows)
does **not** record which relay it belongs to. Point a new `pair
--remote` at a different relay with that old identity and it asks the
new relay about a tunnel that does not exist there:
`TunnelNotFoundError` retried every 30 s by the background server
(visible in `opencode.log`, `role=server`, as
"remote access tunnel unavailable; retrying …"), until the shell gives
up with `Error: Timed out waiting for the remote tunnel`. So when you
switch relays, clear the identity bound to the old one first:

1. Official way: with `OPENTUNNEL_API` pointing at the **old** relay
   (unset means the public relay), run
   `opentunnel delete --yes` — it removes the tunnel and
   clears the local identity.
2. No CLI on this machine (Windows without one installed): rename the
   `~/.local/share/opentunnel/default` directory — e.g. to
   `default.old-<relay>` — as a reversible backup. Delete it later once
   nothing needs it.
3. Point **both** places at the new relay: `opencode service set env
   OPENTUNNEL_API https://new-relay.example.com:8443`, then `opencode
   service start` (`set` stops the service; without `start` the change
   never takes effect), and run the pair command in the **same
   terminal** with the same `OPENTUNNEL_API` prefix.
4. Run `opencode pair --remote` again.

The tunnel left behind on the old relay is harmless: with nothing
connecting to it the device simply shows offline there, and its
certificate expires on its own.

### Switching back to the official relay

The same three steps in reverse — "delete the old tunnel (optional) →
align the two `OPENTUNNEL_API` places → pair again" — work in both
directions, to your own server or back to the official `opentunnel.xyz`:

1. Delete the tunnel on your own relay:
   `opentunnel delete --yes` with `OPENTUNNEL_API` pointing at
   your server (say, `https://tunnel.example.com:8443`). No CLI
   installed? Skip this — the tunnel left on your own server is
   harmless (offline with no client connected; its certificate dies
   after 90 days on its own).
2. Clear the service override:
   `opencode service set env OPENTUNNEL_API ""` (an empty value falls
   back to the official relay), then `opencode service start`.
3. In a **fresh terminal** (make sure no `OPENTUNNEL_API` residue is
   left in the shell: `Remove-Item Env:OPENTUNNEL_API` in PowerShell),
   run `opencode pair --remote --yes` — the tunnel is back on
   `opentunnel.xyz`.

If it reports "Tunnel not found", the local identity is still stuck on
the old relay: `opencode service set remote false`, rename the
`~/.local/share/opentunnel/default` directory as a backup,
then run pair again for a brand-new tunnel. The `--url` override and
the NAS `:8443` notes above apply here exactly as elsewhere.

### Troubleshooting: Timed out waiting for the remote tunnel

In the order that matters:

1. **Are the two `OPENTUNNEL_API` values the same relay?** Pairing
   creates the tunnel from your shell; the background server connects
   to it. If they point at different relays the tunnel is built on one
   and searched on the other — with zero reaction in the target
   server's logs. Fix: `opencode service set env OPENTUNNEL_API …`,
   `opencode service start` (`set` stops the service — `start` is not
   optional), and verify with `echo $env:OPENTUNNEL_API` (PowerShell)
   in the **same terminal** before running `pair --remote` again.
2. **First-time certificate issuance can outlast pair's patience.**
   Issuance continues in the background on the server — just run
   `opencode pair --remote` **again**: with the identity already
   persisted and the certificate ready, the second run connects
   instantly.
3. **The machine has no working IPv6:** give the background server a
   proxy — `opencode service set env HTTPS_PROXY
   http://127.0.0.1:7897` plus `opencode service set env NO_PROXY
   localhost,127.0.0.1`, then `opencode service start` (this is the
   remedy the error message itself suggests).
4. **Look at the evidence:** run with `--print-logs --log-level
   debug`, and check `opencode.log` (`role=server` entries). A line
   like "remote access tunnel unavailable; retrying …
   TunnelNotFoundError" repeating every ~30 s means the identity and
   the relay disagree — go back to
   [Moving to another relay](#moving-to-another-relay).

## Non-standard ports (NAS deployments)

On a NAS, ports 80 and 443 are usually taken by the vendor's own
panel, so the server runs on the default non-standard ports: **8443**
(the TLS relay and the API share it) and **9090** (the admin console).
Note this is not only a convenience choice: residential ISPs commonly
block inbound 80/443/8080, so on a home broadband NAS port 8443 is a
**permanent** arrangement, not a temporary workaround. For the same
reason the pairing QR code (which encodes a port-less URL) cannot work
there — enter the full `:8443` address by hand. Deploying the server
on a NAS is covered in
[NAS deployment](deploy-nas.md); this section is what changes for
clients.

- **`OPENTUNNEL_API` must carry the port.** With the prod compose
  (single-port mode):
  `export OPENTUNNEL_API=https://tunnel.example.com:8443`. On a LAN
  `serve` trial: `export OPENTUNNEL_API=http://192.168.1.10:8080`.
- **URLs printed by the CLI omit the port.** `route add` prints
  `https://<route>.<id>.tunnel.example.com` without a port — append
  `:8443` by hand before opening it in a browser or sharing it (say,
  `https://e2e.<id>.tunnel.example.com:8443/`). The pairing link
  printed by OpenCode's `pair --remote` needs the same manual fix.
- **The CA trust path is unchanged.** Under `ISSUER=local`, point
  `--ca-cert` / `OPENTUNNEL_CA_CERT` at the server's
  `data/local-ca.pem` exactly as shown above; under `ISSUER=acme`,
  browsers and the CLI trust the certificates automatically.
- **Remote access needs one router forward**: WAN `8443` → NAS
  `8443`. Never forward `9090` to the internet — reach the admin
  console from the LAN or an SSH tunnel only. Pure LAN use needs no
  forwarding at all.
- One caveat on `--proxy-protocol` routes: the header the client
  writes toward your application records the destination port with
  the upstream protocol's 443 semantics, so on a non-standard relay
  port it does not match the `:8443` the visitor actually dialed
  (background in
  [the deployment reference](deploy-reference.md#proxy-protocol-on-the-ingress)).

### Tip: fresh ported pairing links

Hand-appending `:8443` to every printed link works, but for pairing
links there is a cleaner way — verified on a real NAS deployment with
the `opencode` CLI:

1. Finish configuration and the first pairing with
   `opencode pair --remote --yes`; the tunnel comes online. (If
   first-time certificate issuance outlasts pair's patience, issuance
   continues in the background on the server — just run the command
   again.)
2. With the tunnel online, run
   `opencode pair --url https://<route>.<id>.<domain>:8443` — the
   full tunnel base address **with** the port. It reuses the online
   tunnel and prints a **fresh one-time pairing link that carries the
   port**, together with a scannable QR code encoding that same
   ported address — so scanning the QR code to pair works after all.

## See also

- **[FAQ](faq.md)** — including client-side questions
- **[Deploy reference](deploy-reference.md)** — every environment
  variable the server takes, including `OPENTUNNEL_DOMAIN`,
  `HTTP_LISTEN`, `HTTP_MODE`
- **[Operations](operations.md)** — backups, upgrades,
  reconfiguration, accounts
- Upstream client documentation: the CLI's and SDK's READMEs in the
  [upstream repository](https://github.com/anomalyco/opentunnel)
  remain the authority on client behavior.
