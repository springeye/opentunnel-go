package tunnel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"testing"
)

// csrFor builds a PKCS#10 CSR as the official clients do: ECDSA P-256,
// ECDSA-SHA256, CN=<hostname>, SANs <hostname> and *.<hostname>.
func csrFor(t *testing.T, hostname string, sans ...string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	if len(sans) == 0 {
		sans = []string{hostname, "*." + hostname}
	}
	template := &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: hostname},
		DNSNames:           sans,
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		t.Fatalf("create CSR: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func TestParseCSRTunnelRequest(t *testing.T) {
	csr := csrFor(t, "abc.opentunnel.test")
	got := ParseCSR(csr)
	if got == nil {
		t.Fatal("ParseCSR returned nil for a valid tunnel CSR")
	}
	want := &Request{
		Hostname:    "abc.opentunnel.test",
		Identifiers: []string{"abc.opentunnel.test", "*.abc.opentunnel.test"},
	}
	if got.Hostname != want.Hostname || len(got.Identifiers) != 2 {
		t.Fatalf("ParseCSR = %+v, want %+v", got, want)
	}
	if got.Identifiers[0] != want.Identifiers[0] || got.Identifiers[1] != want.Identifiers[1] {
		t.Fatalf("identifiers = %v, want %v", got.Identifiers, want.Identifiers)
	}
}

func TestParseCSRRejects(t *testing.T) {
	for name, csr := range map[string]string{
		"garbage": "garbage",
		"empty":   "",
		"tampered": func() string {
			// Flip a byte in a valid CSR's DER.
			valid := csrFor(t, "abc.test")
			block, _ := pem.Decode([]byte(valid))
			block.Bytes[len(block.Bytes)-1] ^= 1
			return string(pem.EncodeToMemory(block))
		}(),
		"rsa-key": func() string {
			key, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatalf("rsa key: %v", err)
			}
			der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
				Subject:            pkix.Name{CommonName: "abc.test"},
				DNSNames:           []string{"abc.test"},
				SignatureAlgorithm: x509.SHA256WithRSA,
			}, key)
			if err != nil {
				t.Fatalf("rsa CSR: %v", err)
			}
			return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
		}(),
	} {
		if got := ParseCSR(csr); got != nil {
			t.Errorf("ParseCSR(%s) = %+v, want nil", name, got)
		}
	}
}

func TestParseCSRSANOnlyHostname(t *testing.T) {
	// Without SANs the identifiers fall back to the CN.
	csr := csrFor(t, "abc.test", "abc.test")
	got := ParseCSR(csr)
	if got == nil || len(got.Identifiers) != 1 || got.Identifiers[0] != "abc.test" {
		t.Fatalf("ParseCSR = %+v, want identifiers [abc.test]", got)
	}
}

func TestCheckTunnelNames(t *testing.T) {
	domain := "opentunnel.test"
	hostname := "abc." + domain
	wildcard := "*." + hostname
	for _, ok := range [][]string{{hostname}, {hostname, wildcard}} {
		if err := CheckTunnelNames("abc", domain, ok); err != nil {
			t.Errorf("CheckTunnelNames(%v) = %v, want nil", ok, err)
		}
	}
	for _, bad := range [][]string{
		{domain},
		{wildcard},
		{"xyz." + domain},
		{hostname, "xyz." + domain},
		{},
		{hostname, hostname},
		{hostname + ".evil.com"},
	} {
		if err := CheckTunnelNames("abc", domain, bad); err == nil {
			t.Errorf("CheckTunnelNames(%v) = nil, want error", bad)
		}
	}
	for _, id := range []string{"", "ABC", "a.b", "-a", "a-"} {
		if err := CheckTunnelNames(id, domain, []string{id + "." + domain}); err == nil {
			t.Errorf("CheckTunnelNames(id=%q) = nil, want error", id)
		}
	}
}

func TestCertificateStateJSON(t *testing.T) {
	// Key order and shape per protocol.md.
	for _, tc := range []struct {
		state CertificateState
		want  string
	}{
		{CertificateState{Type: CertStateIssuing}, `{"type":"issuing"}`},
		{CertificateState{Type: CertStateChallenge, Token: "t", Key: "k"}, `{"type":"challenge","token":"t","key":"k"}`},
		{CertificateState{Type: CertStateReady, Certificate: "C", Chain: "CH", Expiry: "E"}, `{"type":"ready","certificate":"C","chain":"CH","expiry":"E"}`},
		{CertificateState{Type: CertStateFailed, Reason: "r"}, `{"type":"failed","reason":"r"}`},
	} {
		got, err := json.Marshal(tc.state)
		if err != nil {
			t.Fatalf("marshal %+v: %v", tc.state, err)
		}
		if string(got) != tc.want {
			t.Errorf("marshal = %s, want %s", got, tc.want)
		}
	}
	// Round trip.
	var state CertificateState
	if err := json.Unmarshal([]byte(`{"type":"challenge","token":"t","key":"k"}`), &state); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if state.Type != CertStateChallenge || state.Token != "t" || state.Key != "k" {
		t.Fatalf("state = %+v", state)
	}
}

func TestRecordRoundTrip(t *testing.T) {
	// The upstream record.rs test record, in the Durable Object's shape.
	exported := `{
		"version": 1,
		"id": "abcdefghijkl",
		"hostname": "abcdefghijkl.opentunnel.xyz",
		"tokenHash": "00ff",
		"state": "online",
		"createdAt": "2026-10-01T00:00:00.000Z",
		"certificateID": "cert_1",
		"certificate": {"id": "cert_1", "state": {"type": "ready", "certificate": "C", "chain": "CH", "expiry": "2026-12-30T00:00:00.000Z"}},
		"certificateCsr": "CSR",
		"certificateIdentifiers": ["abcdefghijkl.opentunnel.xyz", "*.abcdefghijkl.opentunnel.xyz"],
		"lastConnectedAt": "2026-10-02T00:00:00.000Z",
		"renewal": {"certificateID": "cert_2", "startedAt": "2026-10-03T00:00:00.000Z"}
	}`
	rec, err := UnmarshalRecord(exported)
	if err != nil {
		t.Fatalf("UnmarshalRecord: %v", err)
	}
	if rec.ID != "abcdefghijkl" || rec.IsDeleted() {
		t.Fatalf("record = %+v", rec)
	}
	// A renewal alongside the current certificate counts as issuing
	// (the `issuing` derived column; upstream store.rs record_flags).
	if !rec.Issuing() {
		t.Fatalf("record with a renewal not marked issuing: %+v", rec)
	}
	if rec.ReadyExpiry() != "2026-12-30T00:00:00.000Z" {
		t.Fatalf("ReadyExpiry = %q", rec.ReadyExpiry())
	}
	again, err := MarshalRecord(rec)
	if err != nil {
		t.Fatalf("MarshalRecord: %v", err)
	}
	rec2, err := UnmarshalRecord(again)
	if err != nil {
		t.Fatalf("re-unmarshal: %v", err)
	}
	second, _ := MarshalRecord(rec2)
	if again != second {
		t.Fatalf("round trip changed the record:\n%s\n%s", again, second)
	}
}
