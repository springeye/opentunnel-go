// The local CA: creation, signing and the shapes upstream issuer.rs
// LocalCa produces.
package cert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"testing"
	"time"
)

func testCSR(t *testing.T, sans ...string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: sans[0]},
		DNSNames:           sans,
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func newCA(t *testing.T) *LocalCa {
	t.Helper()
	ca, err := LoadLocalCA(t.Context(), newTestStore(t), 90)
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func TestLoadCreatesOnceAndReloads(t *testing.T) {
	st := newTestStore(t)
	first, err := LoadLocalCA(t.Context(), st, 90)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadLocalCA(t.Context(), st, 90)
	if err != nil {
		t.Fatal(err)
	}
	if first.CertificatePEM() != second.CertificatePEM() {
		t.Fatal("reloading the store produced a different CA")
	}
}

func TestSignsLeafWithUpstreamShape(t *testing.T) {
	ca := newCA(t)
	issued, err := ca.SignLeaf(LeafSpec{DNSNames: []string{"id.example.test", "*.id.example.test"}}, testCSR(t, "id.example.test"))
	if err != nil {
		t.Fatal(err)
	}
	leafBlock, _ := pem.Decode([]byte(issued.Certificate))
	if leafBlock == nil {
		t.Fatal("no leaf PEM")
	}
	leaf, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.DNSNames) != 2 || leaf.DNSNames[0] != "id.example.test" {
		t.Fatalf("DNS names = %v", leaf.DNSNames)
	}
	// Validity: not_before now-5m, not_after now+90d (upstream
	// LocalCa::sign), with slack for test time and ASN.1 second
	// truncation.
	now := time.Now()
	if leaf.NotBefore.After(now.Add(-3*time.Minute)) || leaf.NotBefore.Before(now.Add(-7*time.Minute)) {
		t.Fatalf("not before = %v, want now-5m", leaf.NotBefore)
	}
	want := now.AddDate(0, 0, 90)
	if diff := leaf.NotAfter.Sub(want); diff < -time.Hour || diff > time.Hour {
		t.Fatalf("not after = %v, want %v (+/- 1h)", leaf.NotAfter, want)
	}
	if !issued.Expiry.Truncate(time.Second).Equal(leaf.NotAfter) {
		t.Fatalf("expiry = %v, want %v", issued.Expiry, leaf.NotAfter)
	}
	// The chain is the CA certificate alone (chain_from_pem: pems[1..]).
	if issued.Chain != ca.CertificatePEM() {
		t.Fatal("chain is not the CA certificate")
	}
	// The leaf verifies against the CA.
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots}); err != nil {
		t.Fatalf("leaf does not verify against the CA: %v", err)
	}
	if leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatal("leaf lacks the digital signature key usage")
	}
	if leaf.ExtKeyUsage == nil || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Fatalf("ext key usage = %v", leaf.ExtKeyUsage)
	}
}

func TestLocalhostAPICertificateHasLoopbackIPs(t *testing.T) {
	ca := newCA(t)
	spec := LeafSpec{
		DNSNames:  []string{"localhost"},
		IPAddress: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	issued, err := ca.SignLeaf(spec, testCSR(t, "localhost"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(issued.Certificate))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(cert.DNSNames) != 1 || cert.DNSNames[0] != "localhost" {
		t.Fatalf("DNS names = %v", cert.DNSNames)
	}
	if len(cert.IPAddresses) != 2 || !cert.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Fatalf("IP addresses = %v", cert.IPAddresses)
	}
}

func TestSignRejectsGarbageCSR(t *testing.T) {
	ca := newCA(t)
	if _, err := ca.SignLeaf(LeafSpec{DNSNames: []string{"x"}}, "not a csr"); err == nil {
		t.Fatal("accepted garbage")
	}
}
