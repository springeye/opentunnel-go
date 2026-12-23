git add -A
git commit -F - <<'EOF'
test: Pebble end-to-end ACME issuance with external account binding

The acme-test compose profile runs Pebble and pebble-challtestsrv (both
distroless images: the endpoint certificate and the EAB configuration
are provided from the repo). Tests gated on PEBBLE_URL and
CHALLTESTSRV_URL (skip when unset, as TEST_DATABASE_URL does upstream)
run the real chain against Pebble: EAB account registration, bind ->
durable job -> order -> DNS-01 through challtestsrv -> certificate
ready; renewal through the alarm; a held-back TXT record failing one
attempt that a retry recovers from; and a job for names the tunnel may
not have refused permanently without contacting the CA.
EOF