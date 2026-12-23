// Package tunnel holds the tunnel domain: records, identifiers and
// tokens, name validation, CSR parsing and the tunnel service. Shapes and
// algorithms mirror the upstream Rust/TS implementations exactly
// (crates/opentunnel-server/src/{crypto,record,csr}.rs and
// packages/protocol/src/names.ts), so records and API responses are
// byte-compatible with the official client.
package tunnel

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
)

// slugAlphabet is the base32 alphabet of tunnel IDs: lowercase letters
// and digits 2-7, as the upstream SLUG_ALPHABET.
var slugAlphabet = []byte("abcdefghijklmnopqrstuvwxyz234567")

// Slug returns a tunnel ID: 12 random base32 characters. Each character
// is one random byte masked to 5 bits, exactly as upstream crypto::slug.
func Slug() (string, error) {
	out := make([]byte, 12)
	if _, err := rand.Read(out); err != nil {
		return "", fmt.Errorf("random bytes: %w", err)
	}
	for i, b := range out {
		out[i] = slugAlphabet[b&31]
	}
	return string(out), nil
}

// Token returns a bearer token: `rly_` plus 32 random bytes in
// unpadded base64url, as upstream crypto::token.
func Token() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("random bytes: %w", err)
	}
	return "rly_" + base64URL(raw), nil
}

// HashToken returns the stored form of a token: lowercase hex SHA-256,
// as crypto.subtle.digest produced it.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TokenMatches reports whether token hashes to hash, compared in
// constant time.
func TokenMatches(token, hash string) bool {
	actual := HashToken(token)
	if len(actual) != len(hash) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(hash)) == 1
}

const base64URLAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// base64URL encodes data as unpadded base64url.
func base64URL(data []byte) string {
	var out []byte
	for i := 0; i < len(data); i += 3 {
		var chunk [3]byte
		n := copy(chunk[:], data[i:])
		b := uint32(chunk[0])<<16 | uint32(chunk[1])<<8 | uint32(chunk[2])
		out = append(out, base64URLAlphabet[b>>18&63], base64URLAlphabet[b>>12&63])
		if n > 1 {
			out = append(out, base64URLAlphabet[b>>6&63])
		}
		if n > 2 {
			out = append(out, base64URLAlphabet[b&63])
		}
	}
	return string(out)
}
