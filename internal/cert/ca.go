// Package cert implements the ISSUER=local path: an insecure local
// test CA stored in the database that signs tunnel and API-domain
// certificates directly (upstream issuer.rs LocalCa; the ACME path is
// out of scope here).
package cert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"

	"github.com/springeye/opentunnel-go/internal/store"
)

// metaKey is the store key holding the CA (upstream meta key "test_ca").
const metaKey = "test_ca"

// MinValidityDays is the floor for LOCAL_CA_VALIDITY_DAYS. Renewals
// are scheduled RenewBefore (30 days) before expiry, spread over one
// more day; a validity at or below that makes renewAt land in the
// past (or immediately after each renewal), so every scan would renew
// again in a loop. Upstream avoids the same bug with
// `renew_at.max(now + spread)` at scheduling time; clamping the
// validity keeps the alarm comfortably in the future instead.
const MinValidityDays = 45

// Issued is one signed certificate: the leaf PEM, the chain without
// the leaf (upstream acme.rs chain_from_pem: pems[1..]), and the
// leaf's expiry.
type Issued struct {
	Certificate string
	Chain       string
	Expiry      time.Time
}

// LocalCa is the insecure test CA whose key lives in the database.
// Never use it in production: anyone with the database can mint
// certificates its clients trust.
type LocalCa struct {
	key          *ecdsa.PrivateKey
	certPEM      string
	cert         *x509.Certificate
	validityDays int
}

// LoadLocalCA loads the CA from the store, creating it on first use
// (upstream LocalCa::load; a swap_meta race is impossible here: one
// process owns the database).
// LoadLocalCA loads the CA from the store, creating it on first use
// (upstream LocalCa::load; a swap_meta race is impossible here: one
// process owns the database). Validity floors are the config's job
// (see config clampLocalCAValidity) and the alarm-time floor in
// issue.go; tests drive renewals with short validities past this
// path.
func LoadLocalCA(ctx context.Context, st *store.Store, validityDays int) (*LocalCa, error) {
	stored, found, err := st.GetMeta(ctx, metaKey)
	if err != nil {
		return nil, err
	}
	if !found {
		created, err := createCA(validityDays)
		if err != nil {
			return nil, err
		}
		if err := st.SetMeta(ctx, metaKey, created); err != nil {
			return nil, err
		}
		stored = created
	}
	split := strings.Index(stored, "-----BEGIN CERTIFICATE-----")
	if split < 0 {
		return nil, fmt.Errorf("the stored local test CA has no certificate")
	}
	return parseCA(stored[:split], stored[split:], validityDays)
}

// createCA generates a P-256 self-signed CA and returns its stored
// form: key PEM followed by certificate PEM, as upstream does.
func createCA(validityDays int) (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate CA key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return "", err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "OpenTunnel insecure test CA"},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
		// Unconstrained (upstream BasicConstraints::Unconstrained).
		MaxPathLen: -1,
		KeyUsage:   x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return "", fmt.Errorf("self-sign CA: %w", err)
	}
	return pemEncode(key) + pemEncodeDER("CERTIFICATE", der), nil
}

// parseCA reconstructs a LocalCa from its stored PEMs.
func parseCA(keyPEM, certPEM string, validityDays int) (*LocalCa, error) {
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		return nil, fmt.Errorf("the stored local test CA has no key")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA key: %w", err)
	}
	certBlock, _ := pem.Decode([]byte(certPEM))
	if certBlock == nil {
		return nil, fmt.Errorf("parse CA certificate")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA certificate: %w", err)
	}
	return &LocalCa{key: key, certPEM: certPEM, cert: cert, validityDays: validityDays}, nil
}

// CertificatePEM is the CA certificate in PEM form.
func (ca *LocalCa) CertificatePEM() string { return ca.certPEM }

// LeafSpec names one certificate: DNS names plus optional IP
// addresses (the API domain on localhost gets loopback IPs).
type LeafSpec struct {
	DNSNames  []string
	IPAddress []net.IP
}

// Issue signs a stored CSR for identifiers (the service.Issuer
// interface; DNS names only, as tunnel certificates are).
func (ca *LocalCa) Issue(identifiers []string, csr string) (*Issued, error) {
	return ca.SignLeaf(LeafSpec{DNSNames: identifiers}, csr)
}

// SignLeaf signs csr for spec: the identifiers replace the request's
// SANs, and the validity is now-5m .. now+validityDays (upstream
// LocalCa::sign). The chain is the CA certificate alone.
func (ca *LocalCa) SignLeaf(spec LeafSpec, csr string) (*Issued, error) {
	der, err := pemDER(csr)
	if err != nil {
		return nil, fmt.Errorf("invalid CSR: %w", err)
	}
	request, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, fmt.Errorf("invalid CSR: %w", err)
	}
	if err := request.CheckSignature(); err != nil {
		return nil, fmt.Errorf("invalid CSR: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	notAfter := now.AddDate(0, 0, ca.validityDays)
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      request.Subject,
		NotBefore:    now.Add(-5 * time.Minute),
		NotAfter:     notAfter,
		DNSNames:     spec.DNSNames,
		IPAddresses:  spec.IPAddress,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyAgreement,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, template, ca.cert, request.PublicKey, ca.key)
	if err != nil {
		return nil, fmt.Errorf("signing the request: %w", err)
	}
	return &Issued{
		Certificate: pemEncodeDER("CERTIFICATE", leafDER),
		Chain:       ca.certPEM,
		Expiry:      notAfter,
	}, nil
}

// pemDER extracts DER bytes from a PEM block or raw base64 (same
// formats the API accepts for stored CSRs).
func pemDER(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if strings.Contains(value, "-----BEGIN") {
		block, _ := pem.Decode([]byte(value))
		if block == nil {
			return nil, fmt.Errorf("no PEM block")
		}
		return block.Bytes, nil
	}
	der, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, err
	}
	return der, nil
}

// randomSerial is 16 random bytes with the top bit clear, a valid
// positive serial (upstream crypto::random_bytes::<16>).
func randomSerial() (*big.Int, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	b[0] &= 0x7f
	return new(big.Int).SetBytes(b[:]), nil
}

func pemEncode(key *ecdsa.PrivateKey) string {
	der, _ := x509.MarshalECPrivateKey(key)
	return pemEncodeDER("EC PRIVATE KEY", der)
}

func pemEncodeDER(kind string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}
