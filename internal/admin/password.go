// Password hashing and the role/capability matrix (M9). The hash is
// PBKDF2-HMAC-SHA256 (RFC 2898) implemented on the standard library
// only, stored as
//
//	pbkdf2$sha256$<iterations>$<salt-base64>$<hash-base64>
//
// with a random 16-byte salt and at least pbkdf2Iterations rounds.
// Passwords only have to be at least minPasswordLength characters:
// this is a self-hosted admin console behind the operator's own
// firewall, so the bar is deliberately low, not a bank.
package admin

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// pbkdf2Iterations is the PBKDF2 round count (OWASP 2023 guidance
	// for PBKDF2-HMAC-SHA256 is 600,000; 210,000 keeps login under a
	// fraction of a second on the small VPS/NAS hardware this server
	// targets while staying far above brute-force reach).
	pbkdf2Iterations = 210_000
	// pbkdf2KeyLen is the derived key length in bytes.
	pbkdf2KeyLen = 32
	// pbkdf2SaltLen is the random salt length in bytes.
	pbkdf2SaltLen = 16
	// minPasswordLength is the only password complexity rule.
	minPasswordLength = 8
)

// ErrWeakPassword is the create/change-password form's minimum.
var ErrWeakPassword = fmt.Errorf("password must be at least %d characters", minPasswordLength)

// pbkdf2Key is PBKDF2-HMAC-SHA256 (RFC 2898 section 5.3): iterated
// HMAC rounds with an escalating block index folded into each block.
func pbkdf2Key(secret, salt []byte, iterations, keyLen int) []byte {
	prf := hmac.New(sha256.New, secret)
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	block := make([]byte, hashLen)
	u := make([]byte, hashLen)
	buf := make([]byte, 4)
	for n := 1; n <= blocks; n++ {
		// U1 = PRF(secret, salt || INT(n))
		buf[0] = byte(n >> 24)
		buf[1] = byte(n >> 16)
		buf[2] = byte(n >> 8)
		buf[3] = byte(n)
		prf.Reset()
		prf.Write(salt)
		prf.Write(buf)
		u = u[:hashLen]
		copy(u, prf.Sum(nil))
		copy(block, u)
		for i := 2; i <= iterations; i++ {
			prf.Reset()
			prf.Write(u)
			u = u[:hashLen]
			copy(u, prf.Sum(nil))
			for j := range block {
				block[j] ^= u[j]
			}
		}
		out = append(out, block...)
	}
	return out[:keyLen]
}

// HashPassword encodes a password in the stored pbkdf2$… format.
func HashPassword(secret string) (string, error) {
	if len(secret) < minPasswordLength {
		return "", ErrWeakPassword
	}
	salt := make([]byte, pbkdf2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := pbkdf2Key([]byte(secret), salt, pbkdf2Iterations, pbkdf2KeyLen)
	return fmt.Sprintf("pbkdf2$sha256$%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword checks a password against its stored hash in constant
// time. Any malformed stored hash fails closed.
func VerifyPassword(secret, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 5 || parts[0] != "pbkdf2" || parts[1] != "sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[2])
	if err != nil || iterations < 1 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2Key([]byte(secret), salt, iterations, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// Role names.
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// Capability names — one per console route group.
const (
	CapDashboard   = "dashboard"     // tunnel list and tunnel detail pages
	CapTunnelWrite = "tunnels:write" // create, delete, renew tunnels
	CapJobs        = "jobs"          // the jobs page
	CapExport      = "export"        // records export download
	CapLogs        = "logs"          // log viewer and tail
	CapLive        = "live"          // live monitor and stats
	CapUsersManage = "users:manage"  // create and delete accounts
	CapSettings    = "settings"      // the settings page, reissue and reconfiguration (M11)
)

// ErrForbidden is returned by the capability check for a role that
// does not hold the capability.
var ErrForbidden = errors.New("forbidden")

// roleAllows is the permission matrix (M9): admin does everything
// including user management; operator works tunnels, views everything
// else; viewer is strictly read-only. Unknown roles allow nothing.
func roleAllows(role, capability string) bool {
	switch role {
	case RoleAdmin:
		return true
	case RoleOperator:
		return capability != CapUsersManage && capability != CapSettings
	case RoleViewer:
		switch capability {
		case CapDashboard, CapJobs, CapExport, CapLogs, CapLive:
			return true
		}
		return false
	}
	return false
}
