package acme

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
)

// hmacSHA256 signs with the EAB secret.
func hmacSHA256(secret, message []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write(message)
	return mac.Sum(nil)
}

// mustB64JSON base64url-encodes the compact JSON of a value.
func mustB64JSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic("json.Marshal of a marshable value failed: " + err.Error())
	}
	return b64url.EncodeToString(encoded)
}

// pemBlock returns the DER of the first PEM block in rest and the
// remainder after it.
func pemSplitDER(rest []byte) (der, remainder []byte) {
	block, rest := pem.Decode(rest)
	if block == nil {
		return nil, rest
	}
	return block.Bytes, rest
}
