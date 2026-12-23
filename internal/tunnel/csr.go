package tunnel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
)

// CSR parsing, mirroring crates/opentunnel-server/src/csr.rs:
// read the names a tunnel's certificate request asks for, after checking
// its signature.

// Request is a parsed CSR: the subject's common name and the DNS
// subject alternative names without duplicates (or the CN when there
// are none).
type Request struct {
	Hostname    string
	Identifiers []string
}

// ParseCSR accepts PEM or base64 DER, parses the PKCS#10 request,
// verifies its signature, and additionally requires the protocol's
// provisioning key: an ECDSA P-256 key signed with ECDSA-SHA256.
// It returns nil for anything that fails.
func ParseCSR(csr string) *Request {
	der, err := pemDER(csr)
	if err != nil {
		return nil
	}
	req, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil
	}
	if err := req.CheckSignature(); err != nil {
		return nil
	}
	// The protocol fixes the provisioning key: P-256, ECDSA-SHA256.
	if req.PublicKeyAlgorithm != x509.ECDSA || req.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		return nil
	}
	pub, ok := req.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil
	}
	hostname := req.Subject.CommonName
	var identifiers []string
	seen := map[string]bool{}
	for _, name := range req.DNSNames {
		if !seen[name] {
			seen[name] = true
			identifiers = append(identifiers, name)
		}
	}
	if len(identifiers) == 0 {
		identifiers = []string{hostname}
	}
	return &Request{Hostname: hostname, Identifiers: identifiers}
}

// pemDER extracts DER bytes from a PEM block or raw base64.
func pemDER(value string) ([]byte, error) {
	if strings.Contains(value, "-----BEGIN") {
		block, _ := pem.Decode([]byte(value))
		if block == nil {
			return nil, fmt.Errorf("no PEM block")
		}
		return block.Bytes, nil
	}
	der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, err
	}
	return der, nil
}

// CheckTunnelNames is the only names a tunnel's certificate may cover:
// <id>.<domain> (always) and *.<id>.<domain>. Err says what is wrong,
// mirroring upstream csr.rs check_tunnel_names.
func CheckTunnelNames(id, domain string, identifiers []string) error {
	if !ValidTunnelID(id) {
		return fmt.Errorf("%q is not a tunnel ID", id)
	}
	hostname := HostnameFor(id, domain)
	wildcard := "*." + hostname
	if len(identifiers) == 0 || len(identifiers) > 2 {
		return fmt.Errorf("%d names requested", len(identifiers))
	}
	for i, identifier := range identifiers {
		if !EqualFoldASCII(identifier, hostname) && !EqualFoldASCII(identifier, wildcard) {
			return fmt.Errorf("%q is not a name of tunnel %s", identifier, id)
		}
		for _, earlier := range identifiers[:i] {
			if EqualFoldASCII(earlier, identifier) {
				return fmt.Errorf("%q requested twice", identifier)
			}
		}
	}
	for _, identifier := range identifiers {
		if EqualFoldASCII(identifier, hostname) {
			return nil
		}
	}
	return fmt.Errorf("%s is not requested", hostname)
}

// EqualFoldASCII is strings.EqualFold, ASCII only, as upstream
// eq_ignore_ascii_case.
func EqualFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
