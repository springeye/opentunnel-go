package acme

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net/url"
	"testing"
	"time"
)

func reasonError(text string) error { return errors.New(text) }

func duration(d time.Duration) *time.Duration { return &d }

func newInt(raw []byte) *big.Int { return new(big.Int).SetBytes(raw) }

func newSessionForTest(t *testing.T, directory, kid string) *session {
	t.Helper()
	parsed, err := url.Parse(directory)
	if err != nil {
		t.Fatal(err)
	}
	jwk, _ := GenerateAccountJWK()
	key, err := AccountKey(jwk)
	if err != nil {
		t.Fatal(err)
	}
	return &session{
		client:   &Client{key: key},
		origin:   parsed,
		newNonce: directory + "/newNonce",
		kid:      kid,
	}
}

// csrPEM makes a PEM certificate request for name with key.
func csrPEM(t *testing.T, key *ecdsa.PrivateKey, name string) string {
	t.Helper()
	request := &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: name},
		DNSNames: []string{name},
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, request, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

// selfSignedPEM issues a self-signed certificate for key covering
// a.test (notAfter in the future), as PEM.
func selfSignedPEM(t *testing.T, key *ecdsa.PrivateKey) string {
	t.Helper()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "a.test"},
		DNSNames:     []string{"a.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func pemDEROf(t *testing.T, pemText string) []byte {
	t.Helper()
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		t.Fatal("no PEM block")
	}
	return block.Bytes
}
