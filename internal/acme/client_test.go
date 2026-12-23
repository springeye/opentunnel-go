package acme

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The RFC 7638 thumbprint of a fixed key, computed independently in
// the test.
func TestThumbprintMatchesRFC7638(t *testing.T) {
	jwk := `{"kty":"EC","crv":"P-256","x":"MKBCTNIcKUSDii11ySs3526iDZ8AiTo7Tu6KPAqv7D4","y":"4Etl6SRW2YiLUrN5vfvVHuhp7x8PxltmWWlbbM4IFyM","d":"870MB6gfuTJ4HtUnUvYMyJr5sZkmM4hXbUezM2abXNo"}`
	key, err := AccountKey(jwk)
	if err != nil {
		t.Fatalf("AccountKey: %v", err)
	}
	// Verified with an independent SHA-256/base64url implementation
	// (Python) over the RFC 7638 canonical input.
	want := "cn-I_WNMClehiVp51i_0VpOENW1upEerA8sEam5hn-s"
	if key.thumbprint != want {
		t.Fatalf("thumbprint = %q, want %q", key.thumbprint, want)
	}
}

func TestAccountKeyRejectsNonP256(t *testing.T) {
	for _, jwk := range []string{
		`{"kty":"RSA"}`,
		`{"kty":"EC","crv":"P-256","x":"AA","y":"AA","d":"AA"}`,
		`not json`,
	} {
		if _, err := AccountKey(jwk); err == nil || !Classify(err).Permanent {
			t.Fatalf("AccountKey(%q) = %v, want a permanent error", jwk, err)
		}
	}
}

func TestGeneratedAccountKeyRoundTrips(t *testing.T) {
	jwk, err := GenerateAccountJWK()
	if err != nil {
		t.Fatalf("GenerateAccountJWK: %v", err)
	}
	key, err := AccountKey(jwk)
	if err != nil {
		t.Fatalf("AccountKey: %v", err)
	}
	if len(key.thumbprint) != 43 {
		t.Fatalf("thumbprint length = %d, want 43 (base64url of 32 bytes)", len(key.thumbprint))
	}
}

// The EAB JWS verifies with the HMAC key: protected.payload signed by
// HMAC-SHA256, payload is the account's public JWK.
func TestExternalAccountBindingVerifies(t *testing.T) {
	jwk, _ := GenerateAccountJWK()
	key, err := AccountKey(jwk)
	if err != nil {
		t.Fatal(err)
	}
	secret := b64url.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	binding, err := ExternalAccountBinding(key, "kid-1", secret, "https://pebble/dir")
	if err != nil {
		t.Fatalf("ExternalAccountBinding: %v", err)
	}
	protected, _ := b64url.DecodeString(binding["protected"].(string))
	payload, _ := b64url.DecodeString(binding["payload"].(string))
	signature, _ := b64url.DecodeString(binding["signature"].(string))
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(protected, &header); err != nil {
		t.Fatal(err)
	}
	if header.Alg != "HS256" || header.Kid != "kid-1" || header.URL != "https://pebble/dir" {
		t.Fatalf("protected header = %+v", header)
	}
	var public map[string]string
	if err := json.Unmarshal(payload, &public); err != nil {
		t.Fatal(err)
	}
	if public["kty"] != "EC" || public["d"] != "" {
		t.Fatalf("EAB payload must be the public JWK, got %+v", public)
	}
	raw, err := b64url.DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmacSHA256(raw, []byte(binding["protected"].(string)+"."+binding["payload"].(string)))
	if string(mac) != string(signature) {
		t.Fatal("EAB signature does not verify with the HMAC key")
	}
}

func TestExternalAccountBindingRejectsNonBase64(t *testing.T) {
	jwk, _ := GenerateAccountJWK()
	key, _ := AccountKey(jwk)
	if _, err := ExternalAccountBinding(key, "kid", "not base64!!", "https://x/dir"); err == nil ||
		!Classify(err).Permanent {
		t.Fatal("want a permanent error for a non-base64url HMAC key")
	}
}

// ES256 signatures verify as ECDSA over P-256 SHA-256.
func TestES256SignatureVerifies(t *testing.T) {
	jwk, _ := GenerateAccountJWK()
	key, _ := AccountKey(jwk)
	signature, err := key.es256Sign([]byte("protected.payload"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := b64url.DecodeString(signature)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 64 {
		t.Fatalf("signature length = %d, want the fixed 64-byte r||s", len(raw))
	}
	digest := sha256.Sum256([]byte("protected.payload"))
	r := newInt(raw[:32])
	s := newInt(raw[32:])
	if !ecdsa.Verify(&key.private.PublicKey, digest[:], r, s) {
		t.Fatal("ES256 signature does not verify")
	}
}

func TestCheckURLOnlyAllowsTheDirectoryOrigin(t *testing.T) {
	// checkURL is a session method; exercise it through a session.
	s := &session{}
	// Simulated: build via newSessionForTest below.
	s = newSessionForTest(t, "https://acme.example/dir", "")
	for _, url := range []string{
		"https://acme.example/dir/order/1",
		"https://acme.example:443/dir/authz/2",
	} {
		if err := s.checkURL(url); err != nil {
			t.Fatalf("checkURL(%q) = %v, want nil", url, err)
		}
	}
	for _, url := range []string{
		"http://acme.example/dir/order/1",
		"https://169.254.169.254/latest/meta-data",
		"https://acme.example.evil.example/",
		"https://acme.example:8443/",
		"file:///etc/passwd",
		"not a url",
	} {
		if err := s.checkURL(url); err == nil {
			t.Fatalf("checkURL(%q) = nil, want an error", url)
		}
	}
}

func TestClassifyReasonMatchesUpstream(t *testing.T) {
	for _, reason := range []string{
		"ACME server returned no nonce (HTTP 503)",
		"ACME authorization ended in pending",
		"An identical record already exists.",
		"ACME request to https://ca/x failed | HTTP 502 | <html>",
		"fetching the ACME directory: connection reset",
	} {
		if !Classify(reasonError(reason)).Transient {
			t.Fatalf("Classify(%q) is not transient", reason)
		}
	}
	for _, reason := range []string{
		"acme:error:rejectedIdentifier: bad | HTTP 400",
		"ACME_EAB_KID and ACME_EAB_HMAC_KEY are required",
		"ACME_ACCOUNT_KEY_JWK is not a P-256 private JWK",
		"CSR is not PEM",
		"Certificate request refused: names",
	} {
		if !Classify(reasonError(reason)).Permanent {
			t.Fatalf("Classify(%q) is not permanent", reason)
		}
	}
	if Classify(reasonError("ACME authorization for x ended in invalid")).Permanent {
		t.Fatal("an invalid authorization is unknown, not permanent")
	}
	if !Classify(reasonError("acme:error:rateLimited: slow down | HTTP 429")).Transient {
		t.Fatal("rateLimited is transient")
	}
}

func TestClassifyTypedProblems(t *testing.T) {
	after := 90 * time.Second
	cases := []struct {
		err  error
		want func(Class) bool
	}{
		{&Problem{Status: 429, Kind: "urn:ietf:params:acme:error:rateLimited", RetryAfter: &after},
			func(c Class) bool { return c.Transient && c.After != nil && *c.After == after }},
		{&Problem{Status: 503}, func(c Class) bool { return c.Transient }},
		{&Problem{Status: 400, Kind: "urn:ietf:params:acme:error:badNonce"}, func(c Class) bool { return c.Transient }},
		{&Problem{Status: 400, Kind: "urn:ietf:params:acme:error:rejectedIdentifier"}, func(c Class) bool { return c.Permanent }},
		{&Problem{Status: 403, Kind: "urn:ietf:params:acme:error:unauthorized"}, func(c Class) bool { return !c.Transient && !c.Permanent }},
	}
	for _, c := range cases {
		if got := Classify(c.err); !c.want(got) {
			t.Fatalf("Classify(%v) = %+v", c.err, got)
		}
	}
}

func TestBackoffAndNextAttempt(t *testing.T) {
	const base = 15_000
	if got := Backoff(base, 1, 0); got != 7_500 {
		t.Fatalf("Backoff(base,1,0) = %d, want 7500", got)
	}
	if got := Backoff(base, 2, 0); got != 15_000 {
		t.Fatalf("Backoff(base,2,0) = %d, want 15000", got)
	}
	if got := Backoff(base, 3, 0); got != 30_000 {
		t.Fatalf("Backoff(base,3,0) = %d, want 30000", got)
	}
	if got := Backoff(base, 40, 0); got != MaxDelayMS/2 {
		t.Fatalf("Backoff(base,40,0) = %d, want MaxDelay/2", got)
	}
	for attempts := 1; attempts < 60; attempts++ {
		for _, jitter := range []float64{0, 0.3, 0.999} {
			if d := Backoff(base, attempts, jitter); d < 3_750 || d > MaxDelayMS {
				t.Fatalf("Backoff(%d,%d,%v) = %d out of range", base, attempts, jitter, d)
			}
		}
	}

	queued := int64(1_000_000)
	if _, ok := NextAttempt(Class{Permanent: true}, 1, base, queued, queued, 0); ok {
		t.Fatal("permanent failures are never retried")
	}
	if _, ok := NextAttempt(Class{}, Attempts, base, queued, queued, 0); ok {
		t.Fatal("unknown failures stop after Attempts")
	}
	if at, ok := NextAttempt(Class{Transient: true, After: duration(600 * time.Second)}, 1, base, queued, queued, 0); !ok || at != queued+600_000 {
		t.Fatalf("Retry-After honored: at=%d ok=%v", at, ok)
	}
	// A Retry-After longer than the cap is clamped to it.
	if at, _ := NextAttempt(Class{Transient: true, After: duration(24 * time.Hour)}, 1, base, queued, queued, 0); at != queued+MaxDelayMS {
		t.Fatalf("long Retry-After clamped: at=%d", at)
	}
	// Transient retries stop after the day-long window.
	now, attempts := queued, 1
	for {
		at, ok := NextAttempt(Class{Transient: true}, attempts, base, queued, now, 0.999_999)
		if !ok {
			break
		}
		now = at
		attempts++
	}
	if now-queued > RetryWindowMS || now-queued <= RetryWindowMS-MaxDelayMS {
		t.Fatalf("transient window: ran %d ms, want just under %d", now-queued, RetryWindowMS)
	}
	if attempts < 25 || attempts > 40 {
		t.Fatalf("attempts = %d, want 25..40", attempts)
	}
}

func TestChainFromPEMChecksTheCSRKey(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := selfSignedPEM(t, key)
	// A different CSR's key must be refused.
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	otherCSR := csrPEM(t, other, "x.test")
	if _, err := chainFromPEM(leaf+"\n"+leaf, pemDEROf(t, otherCSR)); err == nil ||
		!Classify(err).Permanent {
		t.Fatal("a certificate for another key is a permanent error")
	}
	issued, err := chainFromPEM(leaf+"\n"+leaf, pemDEROf(t, csrPEM(t, key, "a.test")))
	if err != nil {
		t.Fatalf("chainFromPEM: %v", err)
	}
	if !strings.HasPrefix(issued.Certificate, "-----BEGIN CERTIFICATE-----\n") ||
		!strings.HasSuffix(issued.Certificate, "-----END CERTIFICATE-----") {
		t.Fatalf("leaf PEM formatting: %q", issued.Certificate[:40])
	}
	if issued.Chain != issued.Certificate {
		t.Fatalf("chain = %q, want the rest of the chain", issued.Chain)
	}
	if issued.Expiry.IsZero() || issued.Expiry.Before(time.Now()) {
		t.Fatalf("expiry = %v, want the leaf's NotAfter", issued.Expiry)
	}
}

func TestParseJSONTransientOnBadBody(t *testing.T) {
	err := parseJSON([]byte("<html>"), "order", &order{})
	if !Classify(err).Transient {
		t.Fatal("a non-JSON 2xx body is transient")
	}
}

func TestPemAllDERConcatenates(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pemText := selfSignedPEM(t, key)
	der := pemAllDER(pemText + "\n" + pemText)
	if len(der) == 0 || len(pemAllDER("garbage")) != 0 {
		t.Fatal("pemAllDER should concatenate blocks and ignore garbage")
	}
}
