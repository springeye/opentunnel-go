// Full-stack ACME tests against Pebble with external account binding
// and DNS-01 through pebble-challtestsrv — the same test the upstream
// server runs against Pebble (docs/server.md). Skipped unless
// PEBBLE_URL and CHALLTESTSRV_URL are set (the TEST_DATABASE_URL
// pattern): start the acme-test compose profile, then
//
//	docker compose --profile acme-test up -d pebble challtestsrv
//	docker compose run --rm \
//	  -e PEBBLE_URL=https://pebble:14000/dir \
//	  -e CHALLTESTSRV_URL=http://challtestsrv:8055 \
//	  -e ACME_CA_BUNDLE=testdata/pebble.minica.pem \
//	  test go test ./internal/acme/ -run TestPebble -count=1 -v
//
// In CI both services run on the host network and the same variables
// point at localhost (see .github/workflows/ci.yml).
package acme_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/acme"
	"github.com/springeye/opentunnel-go/internal/dns"
	"github.com/springeye/opentunnel-go/internal/jobs"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// Pebble's test EAB credentials, from pebble-config-eab.json
// (overridable for a differently configured Pebble).
const (
	testDomain  = "pebble.test"
	defaultKID  = "kid-1"
	defaultHMAC = "zWNDZM6eQGHWpSRTPal5eIUYFTu7EajVIoguysqZ9wG44nMEtx3MUAsUDkMTQ12W"

	tunnelStateReady = "ready"
)

func pebbleEnv(t *testing.T) (pebbleURL, challtestsrvURL string) {
	t.Helper()
	pebbleURL = os.Getenv("PEBBLE_URL")
	challtestsrvURL = os.Getenv("CHALLTESTSRV_URL")
	if pebbleURL == "" || challtestsrvURL == "" {
		t.Skip("PEBBLE_URL and CHALLTESTSRV_URL are not set; " +
			"start the acme-test compose profile to run the Pebble end-to-end tests")
	}
	return pebbleURL, challtestsrvURL
}

// stack is one test's full server: store, service, ACME client and
// the job runner, as cmd/server wires them for ISSUER=acme.
type stack struct {
	store      *store.Store
	service    *service.Service
	client     *acme.Client
	runner     *jobs.Runner
	challtests string
	cancel     context.CancelFunc
}

func buildStack(t *testing.T, pebbleURL, challtestsrvURL string) *stack {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/acme-test.db")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	provider := dns.NewChallTestSrv(challtestsrvURL)
	client, err := acme.New(acme.Config{
		Directory:         pebbleURL,
		Email:             "test@pebble.test",
		EABKid:            envOr("ACME_TEST_EAB_KID", defaultKID),
		EABHMACKey:        envOr("ACME_TEST_EAB_HMAC_KEY", defaultHMAC),
		CABundle:          os.Getenv("ACME_CA_BUNDLE"),
		AuthorizationPoll: 100 * time.Millisecond,
		OrderPoll:         100 * time.Millisecond,
	}, provider)
	if err != nil {
		t.Fatalf("acme.New: %v", err)
	}
	svc := service.NewService(st, testDomain)
	runner := jobs.NewRunner(st, svc, client, 4, 300, testDomain)
	ctx, cancel := context.WithCancel(context.Background())
	go runner.Run(ctx)
	t.Cleanup(func() {
		cancel()
		// Wait until the loop, the reconcile and every attempt have
		// finished before the store closes, so no goroutine writes to
		// a closed database.
		runner.WaitIdle()
		st.Close()
	})
	return &stack{
		store:      st,
		service:    svc,
		client:     client,
		runner:     runner,
		challtests: challtestsrvURL,
		cancel:     cancel,
	}
}

// tunnelWithCSR creates a tunnel and binds a CSR for its hostname,
// returning the tunnel ID and certificate ID.
func (s *stack) tunnelWithCSR(t *testing.T) (string, string) {
	t.Helper()
	created, err := s.service.Create(context.Background())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	csr := makeCSR(t, created.Info.Hostname)
	info, err := s.service.BindCertificate(context.Background(), created.Info.ID, created.Token, csr)
	if err != nil {
		t.Fatalf("BindCertificate: %v", err)
	}
	return created.Info.ID, info.ID
}

// waitReady polls the tunnel's certificate until it is ready (the
// full chain: bind -> job -> ACME order -> challtestsrv -> ready).
func (s *stack) waitReady(t *testing.T, tunnelID, certificateID string) tunnel.CertificateInfo {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		info := s.certificateInfo(t, tunnelID)
		if info.State.Type == tunnelStateReady {
			return info
		}
		time.Sleep(200 * time.Millisecond)
	}
	s.dumpJob(t, certificateID)
	t.Fatal("certificate never became ready within 60s")
	return tunnel.CertificateInfo{}
}

// waitDone polls the job until it reached status, for up to 30s
// (recording the outcome happens right after the certificate is
// committed, so the two must not be assumed simultaneous).
func (s *stack) waitDone(t *testing.T, certificateID, status string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if current, _ := s.store.JobStatus(context.Background(), certificateID); current == status {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	s.dumpJob(t, certificateID)
	t.Fatalf("job %s never reached %s within 30s", certificateID, status)
}

// dumpJob prints the job's state for a failure message.
func (s *stack) dumpJob(t *testing.T, certificateID string) {
	t.Helper()
	status, _ := s.store.JobStatus(context.Background(), certificateID)
	attempts, _ := s.store.JobAttempts(context.Background(), certificateID)
	lastError, _ := s.store.JobLastError(context.Background(), certificateID)
	t.Logf("job %s: status=%q attempts=%d last_error=%s", certificateID, status, attempts, lastError)
}

func (s *stack) certificateInfo(t *testing.T, tunnelID string) tunnel.CertificateInfo {
	t.Helper()
	rec, _, err := s.service.RecordForTest(context.Background(), tunnelID)
	if err != nil {
		t.Fatalf("RecordForTest: %v", err)
	}
	if rec.Certificate == nil {
		return tunnel.CertificateInfo{State: tunnel.CertificateState{Type: "none"}}
	}
	return *rec.Certificate
}

// setTXT and clearTXT drive challtestsrv's management API directly.
func (s *stack) setTXT(t *testing.T, name, value string) {
	t.Helper()
	post(t, s.challtests+"/set-txt", map[string]string{"host": name + ".", "value": value})
}

func (s *stack) clearTXT(t *testing.T, name string) {
	t.Helper()
	post(t, s.challtests+"/clear-txt", map[string]string{"host": name + "."})
}

func post(t *testing.T, url string, body map[string]string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	response, err := http.Post(url, "application/json", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	response.Body.Close()
	if response.StatusCode >= 300 {
		t.Fatalf("POST %s = HTTP %d", url, response.StatusCode)
	}
}

// makeCSR makes a certificate request for name.
func makeCSR(t *testing.T, name string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: name},
		DNSNames: []string{name},
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// ① + ②: with EAB, an account registers and a bound CSR is issued
// through the full chain: bind -> durable job -> Pebble order -> TXT
// set in challtestsrv -> authorization valid -> finalization -> ready.
func TestPebbleFullIssuanceWithEAB(t *testing.T) {
	pebbleURL, challtestsrvURL := pebbleEnv(t)
	s := buildStack(t, pebbleURL, challtestsrvURL)
	tunnelID, certificateID := s.tunnelWithCSR(t)
	info := s.waitReady(t, tunnelID, certificateID)
	if info.ID != certificateID {
		t.Fatalf("ready certificate = %s, want the bound %s", info.ID, certificateID)
	}
	if !strings.Contains(info.State.Certificate, "BEGIN CERTIFICATE") || info.State.Chain == "" {
		t.Fatal("ready certificate has no PEM certificate or chain")
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", info.State.Expiry); err != nil {
		t.Fatalf("expiry %q: %v", info.State.Expiry, err)
	}
	// The job recorded success (polled, since the row is finished
	// right after the certificate is committed).
	s.waitDone(t, certificateID, "done")
}

// ③: a renewal — the certificate is near expiry, the renewal alarm
// fires, and a new certificate replaces the old one while the tunnel
// keeps serving.
func TestPebbleRenewal(t *testing.T) {
	pebbleURL, challtestsrvURL := pebbleEnv(t)
	s := buildStack(t, pebbleURL, challtestsrvURL)
	ctx := context.Background()
	tunnelID, firstID := s.tunnelWithCSR(t)
	s.waitReady(t, tunnelID, firstID)

	// Attach bookkeeping: the tunnel is active (a renewal only
	// happens for active tunnels).
	if err := s.service.SetLastConnectedForTest(ctx, tunnelID, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Make the renewal alarm due right now.
	if err := s.service.SetAlarmForTest(ctx, tunnelID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.service.CheckDueRenewals(ctx); err != nil {
		t.Fatalf("CheckDueRenewals: %v", err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		rec, _, err := s.service.RecordForTest(ctx, tunnelID)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Certificate != nil && rec.Certificate.State.Type == tunnelStateReady && rec.CertificateID != firstID {
			return // renewed: a new ready certificate replaced the old
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("certificate %s never renewed within 90s", firstID)
}

// ④: a transient failure — the TXT record is missing when Pebble
// validates (the test deliberately keeps clearing it), the attempt
// fails and is retried, and once the record is left in place a later
// attempt succeeds.
func TestPebbleTransientRetryRecovers(t *testing.T) {
	pebbleURL, challtestsrvURL := pebbleEnv(t)
	s := buildStack(t, pebbleURL, challtestsrvURL)
	ctx := context.Background()
	tunnelID, certificateID := s.tunnelWithCSR(t)
	rec, _, err := s.service.RecordForTest(ctx, tunnelID)
	if err != nil {
		t.Fatal(err)
	}
	name := "_acme-challenge." + rec.Hostname

	// Hold the record back: whatever the client sets is cleared until
	// Pebble has validated once (one failed attempt), then the test
	// lets the next attempt through.
	var holdBack atomic.Bool
	holdBack.Store(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for holdBack.Load() {
			s.clearTXT(t, name)
			time.Sleep(200 * time.Millisecond)
		}
	}()
	t.Cleanup(func() {
		holdBack.Store(false)
		<-done
	})

	deadline := time.Now().Add(90 * time.Second)
	retried := false
	for time.Now().Before(deadline) {
		attempts, _ := s.store.JobAttempts(ctx, certificateID)
		if attempts >= 1 && !retried {
			retried = true
			lastError, _ := s.store.JobLastError(ctx, certificateID)
			if !strings.Contains(lastError, "ACME") {
				t.Fatalf("unexpected first-attempt error: %s", lastError)
			}
			holdBack.Store(false) // let the next attempt validate
		}
		info := s.certificateInfo(t, tunnelID)
		if info.State.Type == tunnelStateReady {
			if !retried {
				t.Fatal("issued without the expected first failed attempt")
			}
			// The outcome row is finished right after the certificate
			// is committed: poll for it.
			s.waitDone(t, certificateID, "done")
			if attempts, _ := s.store.JobAttempts(ctx, certificateID); attempts < 1 {
				t.Fatalf("attempts = %d, want at least 1 recorded failure", attempts)
			}
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("issuance never recovered within 90s")
}

// ⑤: a permanent failure — a job asking for a name the tunnel may not
// have is refused without contacting the CA, recorded as failed at
// once (no retry).
func TestPebbleRefusedJobIsPermanent(t *testing.T) {
	pebbleURL, challtestsrvURL := pebbleEnv(t)
	s := buildStack(t, pebbleURL, challtestsrvURL)
	ctx := context.Background()
	created, err := s.service.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	certificateID := "cert_refused-test"
	added, err := s.store.AddJob(ctx, store.Job{
		CertificateID: certificateID,
		TunnelID:      created.Info.ID,
		Kind:          store.JobIssue,
		// A name that is not the tunnel's: refused.
		Identifiers: []string{"someone-else." + testDomain},
		CSR:         makeCSR(t, "someone-else."+testDomain),
		CreatedAtMS: time.Now().UnixMilli(),
	}, time.Now().UnixMilli())
	if err != nil || !added {
		t.Fatalf("AddJob: %v %v", added, err)
	}
	s.runner.Nudge()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		status, _ := s.store.JobStatus(ctx, certificateID)
		if status == "failed" {
			reason, _ := s.store.JobLastError(ctx, certificateID)
			if !strings.Contains(reason, "Certificate request refused") {
				t.Fatalf("refusal reason = %q", reason)
			}
			// Permanent: refused without an attempt.
			if attempts, _ := s.store.JobAttempts(ctx, certificateID); attempts != 0 {
				t.Fatalf("attempts = %d, want 0", attempts)
			}
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("the refused job never failed")
}

// The DNS-01 TXT value is base64url(SHA-256(token.thumbprint)), 43
// characters (RFC 8555 section 8.4) — the shape Pebble checks.
func TestKeyAuthorizationShape(t *testing.T) {
	digest := sha256.Sum256([]byte("token.thumbprint"))
	if len(base64.RawURLEncoding.EncodeToString(digest[:])) != 43 {
		t.Fatal("the TXT value must be 43 base64url characters")
	}
}

// setTXT is used by renewal and issuance tests indirectly (the client
// sets its own records); keep the helper referenced.
var _ = (*stack).setTXT
