[English](faq.md) | [简体中文](faq.zh-CN.md)

# Deployment FAQ

Ordered as: before deploying → during → day-to-day operation.

## Before deploying

**Do I really need a domain?**
For real certificates via ACME, yes — the CA must reach a public
name you control. For the LAN trial with `ISSUER=local`, no: no
domain, no DNS, no credentials. See
[deploy-lan.md](deploy-lan.md).

**Do I need ports 80/443?**
No. The tunnel lives on **8443** by default (`TLS_LISTEN` can be any
free port). Visitor URLs then carry a `:8443` suffix. Port 443 only
matters if you want the clean, suffix-free URL form — see
[SNI passthrough](deploy-reference.md#behind-a-reverse-proxy-sni-passthrough)
or move the relay to 443.

**My home broadband has no public IPv4 — now what?**
Router port forwarding cannot work behind carrier-grade NAT. Use IPv6
or a tunneling service; both are outside the scope of this document
(see the note in
[port forwarding](deploy-reference.md#router-port-forwarding-do-you-need-it-nas)).

**Can my NAS's built-in reverse proxy serve the tunnel?**
No — it is TLS-terminating at the HTTP layer, which breaks the
blind-TLS model. See
[the NAS reverse proxy section](deploy-reference.md#the-nass-own-reverse-proxy-dsm--friends)
for what it can do (HTTPS in front of the console) and the Docker
passthrough alternative.

## During deployment

**The server refuses to start with `ACME_EMAIL is required`.**
You (or an old guide) explicitly set `ISSUER=acme` in the environment
or `.env` without the matching credentials. Two ways out: either
complete the ACME configuration (`ACME_EMAIL`, `DNS_PROVIDER` and its
credentials — see [docs/acme.md](acme.md)), or delete the `ISSUER`
line (and the other `ACME_*`/`DNS_*` lines) so nothing overrides the
wizard, and configure everything at `http://<host>:9090/setup` after
boot. The prod compose file passes empty strings for these variables
by default precisely so the wizard stays in charge; an empty value
never triggers the check. The startup error itself also offers the
wizard path.

**How do I configure a domain managed on DNSPod / Tencent Cloud?**
Pick `dnspod` in the setup wizard and paste a DNSPod token's ID
(`DNSPOD_ID`) and key (`DNSPOD_KEY`) — created at
console.dnspod.cn under Account → "Manage API Tokens". The `.env`
equivalent (advanced skip-the-wizard path):

```sh
ISSUER=acme
ACME_EMAIL=you@example.com
DNS_PROVIDER=dnspod
DNSPOD_ID=your-token-id
DNSPOD_KEY=your-token-key
```

Placeholders only — never commit real token IDs or keys.

**The setup wizard is stuck on "issuing certificate".**
Check, in order: the DNS provider credentials actually have DNS edit
permission; the domain's A record points at the server; retry with
the Let's Encrypt staging preset (generous limits); open the console
**Jobs** page for each task's state, error text and next retry — and
raise `ACME_DNS_PROPAGATION_TIMEOUT_MS` (e.g. `30000`) if the logs
show the propagation timeout WARN.

**The browser says the certificate is not trusted.**
That is inherent to the `ISSUER=local` LAN trial (self-signed local
CA). Two ways out: pass `data/local-ca.pem` to visitors
(`--cacert`), or move to `ISSUER=acme` with a real domain — see
[docs/acme.md](acme.md).

**The client says the tunnel hostname does not resolve.**
Tunnel visitor hostnames (`<route>.<id>.tunnel.example.com`) are
covered only by the **wildcard** DNS record (`*` → the server's IP) —
the plain domain A record is not enough. Wildcards are multi-level:
`*.tunnel.example.com` covers both `<id>.tunnel.example.com` and the
two-level visitor names (RFC 4592 closest-encloser synthesis;
[Cloudflare's wildcard
docs](https://developers.cloudflare.com/dns/manage-dns-records/reference/wildcard-dns-records/)
say the same — "Wildcards are multi-level by default"). Check that
the wildcard record exists at your DNS provider, then verify by
resolving a two-level name: `nslookup test.<id>.tunnel.example.com`
(or `dig +short test.<id>.tunnel.example.com`) must return the
server IP; if it does not, either the wildcard record is missing or
it has not propagated yet (wait out the TTL, or re-check the DNS
panel). Two things that also break resolution: a manual record for a
specific subdomain takes that name out of wildcard coverage (exact
records win — don't add stray records under the tunnel domain), and
on Cloudflare the tunnel records must be **DNS-only (grey cloud)** —
the orange-cloud proxy's free edge certificate covers only one
wildcard level, so two-level names fail TLS at the edge, and proxying
terminates TLS, destroying the blind-TLS model. Finally, open a
tunnel URL in a browser once and confirm it shows the tunnel's own
(Let's Encrypt) certificate. The full record table lives in
[DNS records](deploy-vps.md#dns-records) and
[DNS records for the domain](deploy-reference.md#dns-records-for-the-domain).

**The CLI cannot connect to the server.**
`OPENTUNNEL_API` must match your path: direct connection uses
`https://tunnel.example.com:8443` (with the port), behind SNI
passthrough it is `https://tunnel.example.com` (no port). On the
local CA you must also trust it:
`opentunnel --ca-cert data/local-ca.pem route add 4096`;
under ACME no `--ca-cert` is needed.

**A tunnel URL does not open on my NAS deployment.**
The most common cause is the URL missing the `:8443` suffix: the CLI
prints route URLs without a port, so append `:8443` by hand before
opening or sharing them — see
[Non-standard ports](using.md#non-standard-ports-nas-deployments).
For pairing links specifically there is a cleaner fix: once the
tunnel is online, `opencode pair --url
https://<route>.<id>.<domain>:8443` prints a fresh pairing link that
already carries the port, with a scannable QR code — see [the Tip on
fresh ported pairing
links](using.md#tip-fresh-ported-pairing-links).
If the hostname does not resolve, check the wildcard DNS record; if
nothing answers even with the port, check the router forward (WAN
8443 → NAS 8443) — see
[port forwarding](deploy-reference.md#router-port-forwarding-do-you-need-it-nas).

**The pairing QR code does not scan / the link has no port.**
On home broadband this is expected, not a bug: ISPs commonly block
inbound 80/443/8080, so your NAS can only be reached on **8443**, and
printed links and pairing QR codes carry no port. Do this instead of
scanning: append `:8443` to the printed link and enter the full
address into the app by hand. The background — why 8443 is permanent
on a NAS and how to verify outside reachability — is in
[Why links need `:8443`](deploy-nas.md#why-links-need-8443).

**The `pair --remote` pairing link does not open.**
`opencode pair --remote` is the OpenCode remote-pairing path — see
[Pair the OpenCode web UI and app](using.md#pair-the-opencode-web-ui-and-app-opencode-pair).
Check, in order: (1) `OPENTUNNEL_API` must be set in **both** places
when you use your own relay — `opencode service set env OPENTUNNEL_API
…` (the background server) *and* as a command prefix (`OPENTUNNEL_API=…
opencode pair --remote`, the pairing shell); a missing one is the most
common cause. (2) On a NAS deployment the printed link has no port —
append `:8443` by hand, same as route URLs. (3) The first `--remote`
run asks for confirmation; in a non-interactive terminal it must be
`opencode pair --remote --yes`, and without it the command exits before
printing any link.

**`pair --remote` says "Timed out waiting for the remote tunnel".**
Check in order: (1) the two `OPENTUNNEL_API` values — the pairing
shell and the background service — must point at the **same** relay;
set it with `opencode service set env OPENTUNNEL_API …`, then run
`opencode service start` (`set` stops the service), and verify in the
same terminal with `echo $env:OPENTUNNEL_API` before pairing again.
(2) If this was the first issuance on the server, the certificate may
still be issuing — run `pair --remote` again; it connects instantly
once the certificate is ready. (3) On a machine without working IPv6,
give the service a proxy (`opencode service set env HTTPS_PROXY …`
plus `NO_PROXY localhost,127.0.0.1`, then `service start`). (4) Run
with `--print-logs --log-level debug` and check `opencode.log`
(`role=server`): `TunnelNotFoundError` repeating every ~30 s means the
persisted identity belongs to another relay — see [Moving to another
relay](using.md#moving-to-another-relay) and the full [troubleshooting
checklist](using.md#troubleshooting-timed-out-waiting-for-the-remote-tunnel).

## Day-to-day operation

**How do I upgrade to a new version?**
Pull the new image (or `docker compose -f docker-compose.prod.yml up
-d --build server` to rebuild) and recreate the container — the full
procedure, including the mandatory pre-upgrade backup, is in
[operations.md](operations.md#upgrading-and-rolling-back). SQLite
schema migrations apply automatically on startup and are forward-only.

**How do I back up?**
Primary path: the admin console's **Backups** page — one click takes
an online snapshot, downloadable through the browser (no downtime,
the newest 5 are kept). Alternative: `scripts/backup.sh` takes a
consistent online snapshot into
`data-backups/` — details and restore steps in
[operations.md](operations.md#backups-and-restore). Everything
persistent lives in `./data/`.

**I forgot the admin console password.**
Stop the server, then:

```sh
docker compose -f docker-compose.prod.yml run --rm server \
  opentunnel-server reset user [-all] [-yes]
```

(or `docker compose -f docker-compose.prod.yml exec server opentunnel-server reset user`
while it runs — the reset CLI shares the SQLite store safely). With
zero accounts the setup wizard reopens and the next registration
becomes the admin. See
[operations.md](operations.md#admin-console-in-production).

**Can I get rid of the `:8443` in visitor URLs?**
Yes, two ways: put the relay itself on 443 (if the port is actually
free) or front it with an SNI-passthrough reverse proxy — both are
[SNI passthrough](deploy-reference.md#behind-a-reverse-proxy-sni-passthrough)
variants.

**Can I put Cloudflare CDN in front?**
Yes — see
[Cloudflare in front](deploy-reference.md#cloudflare-in-front) for
the proxied (mode A) and DNS-only (mode B) topologies and the
`TRUSTED_PROXY_RANGES` setting each needs.

---

Back to [deploy.md](deploy.md).
