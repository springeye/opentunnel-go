// The ACME account key: a P-256 key carried as a private JWK, its
// RFC 7638 thumbprint, and the external account binding JWS
// (upstream acme.rs account_key / key_from_pair /
// external_account_binding and crypto.rs).
package acme

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
)

// b64url is base64url without padding, as JOSE and ACME use.
var b64url = base64.RawURLEncoding

// Key is the ACME account key with everything signing needs.
type Key struct {
	private *ecdsa.PrivateKey
	jwk     map[string]string
	// thumbprint is the base64url SHA-256 of the RFC 7638 JWK
	// (the required members, lexicographic, no whitespace).
	thumbprint string
}

// GenerateAccountJWK makes a fresh P-256 private JWK, for persisting
// the account key on first use (upstream generate_account_jwk).
func GenerateAccountJWK() (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generating an account key failed: %w", err)
	}
	return jwkFromKey(key), nil
}

// jwkFromKey formats a P-256 key as a private JWK.
func jwkFromKey(key *ecdsa.PrivateKey) string {
	return fmt.Sprintf(
		`{"kty":"EC","crv":"P-256","x":%q,"y":%q,"d":%q}`,
		b64url.EncodeToString(key.PublicKey.X.FillBytes(make([]byte, 32))),
		b64url.EncodeToString(key.PublicKey.Y.FillBytes(make([]byte, 32))),
		b64url.EncodeToString(key.D.FillBytes(make([]byte, 32))),
	)
}

// AccountKey reads the account key from its P-256 private JWK
// (upstream account_key). An invalid JWK is a permanent error.
func AccountKey(jwk string) (*Key, error) {
	invalid := func() error {
		return PermanentError("ACME_ACCOUNT_KEY_JWK is not a P-256 private JWK")
	}
	var raw struct {
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		X   string `json:"x"`
		Y   string `json:"y"`
		D   string `json:"d"`
	}
	if err := json.Unmarshal([]byte(jwk), &raw); err != nil {
		return nil, invalid()
	}
	if raw.Kty != "EC" || raw.Crv != "P-256" {
		return nil, invalid()
	}
	read := func(s string) ([]byte, error) {
		b, err := b64url.DecodeString(s)
		if err != nil || len(b) != 32 {
			return nil, invalid()
		}
		return b, nil
	}
	x, err := read(raw.X)
	if err != nil {
		return nil, err
	}
	y, err := read(raw.Y)
	if err != nil {
		return nil, err
	}
	d, err := read(raw.D)
	if err != nil {
		return nil, err
	}
	private := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)},
		D:         new(big.Int).SetBytes(d),
	}
	// Verify the pair is consistent (a wrong point is rejected here,
	// as ring's from_private_key_and_public_key rejects one).
	if !private.Curve.IsOnCurve(private.X, private.Y) {
		return nil, invalid()
	}
	return keyFromPair(private), nil
}

// keyFromPair derives the JWK and thumbprint.
func keyFromPair(private *ecdsa.PrivateKey) *Key {
	x := b64url.EncodeToString(private.X.FillBytes(make([]byte, 32)))
	y := b64url.EncodeToString(private.Y.FillBytes(make([]byte, 32)))
	// RFC 7638: the required members in lexicographic order.
	input := fmt.Sprintf(`{"crv":"P-256","kty":"EC","x":%q,"y":%q}`, x, y)
	sum := sha256.Sum256([]byte(input))
	return &Key{
		private:    private,
		jwk:        map[string]string{"crv": "P-256", "kty": "EC", "x": x, "y": y},
		thumbprint: b64url.EncodeToString(sum[:]),
	}
}

// es256Sign signs input as ES256 (ECDSA P-256 SHA-256), returning the
// fixed-width r||s form JOSE uses (not the ASN.1 DER Go produces).
func (k *Key) es256Sign(input []byte) (string, error) {
	digest := sha256.Sum256(input)
	r, s, err := ecdsa.Sign(rand.Reader, k.private, digest[:])
	if err != nil {
		return "", fmt.Errorf("signing an ACME request failed: %w", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return b64url.EncodeToString(sig), nil
}

// ExternalAccountBinding builds the EAB JWS: the account's public JWK,
// MACed with the HMAC key the CA issued for kid (upstream
// external_account_binding; RFC 8555 section 7.3.4).
func ExternalAccountBinding(k *Key, kid, hmacKey, url string) (map[string]any, error) {
	secret, err := b64url.DecodeString(hmacKey)
	if err != nil {
		return nil, PermanentError("ACME_EAB_HMAC_KEY is not base64url")
	}
	protected := mustB64JSON(map[string]string{"alg": "HS256", "kid": kid, "url": url})
	payload := mustB64JSON(k.jwk)
	mac := hmacSHA256(secret, []byte(protected+"."+payload))
	return map[string]any{
		"protected": protected,
		"payload":   payload,
		"signature": b64url.EncodeToString(mac),
	}, nil
}

// pemDER returns the DER of the first PEM block (upstream pem_der).
func pemDER(pemText string) ([]byte, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, PermanentError("CSR is not PEM")
	}
	return block.Bytes, nil
}

// marshalPEMCertificate formats DER as a 64-column PEM certificate.
func marshalPEMCertificate(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
