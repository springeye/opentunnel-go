// PBKDF2 hashing and the role matrix (M9).
package admin

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
)

func TestHashPasswordFormatAndVerify(t *testing.T) {
	hash := mustHash(t, "correct-horse-8")
	parts := strings.Split(hash, "$")
	if len(parts) != 5 || parts[0] != "pbkdf2" || parts[1] != "sha256" {
		t.Fatalf("hash = %q, want the pbkdf2$sha256$… format", hash)
	}
	iter, err := strconv.Atoi(parts[2])
	if err != nil || iter < 210000 {
		t.Fatalf("iterations = %v (%d), want >= 210000", parts[2], iter)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(salt) != 16 {
		t.Fatalf("salt = %q (%v), want 16 raw bytes", parts[3], err)
	}
	if !VerifyPassword("correct-horse-8", hash) {
		t.Fatalf("VerifyPassword rejected the correct password")
	}
	if VerifyPassword("wrong-horse-8", hash) {
		t.Fatalf("VerifyPassword accepted a wrong password")
	}
	if VerifyPassword("anything", "not-a-hash") || VerifyPassword("anything", "") {
		t.Fatalf("VerifyPassword accepted a malformed stored hash")
	}
}

func TestHashPasswordSaltIsFresh(t *testing.T) {
	a := mustHash(t, "same-pass-12")
	b := mustHash(t, "same-pass-12")
	if a == b {
		t.Fatalf("two hashes of one password are identical; the salt is not fresh")
	}
}

func TestHashPasswordRejectsShort(t *testing.T) {
	if _, err := HashPassword("short"); err != ErrWeakPassword {
		t.Fatalf("HashPassword(short) = %v, want ErrWeakPassword", err)
	}
}

func TestRoleMatrix(t *testing.T) {
	cases := []struct {
		role, cap  string
		want       bool
	}{
		{RoleAdmin, CapUsersManage, true},
		{RoleAdmin, CapTunnelWrite, true},
		{RoleAdmin, CapExport, true},
		{RoleOperator, CapTunnelWrite, true},
		{RoleOperator, CapUsersManage, false},
		{RoleOperator, CapDashboard, true},
		{RoleOperator, CapLogs, true},
		{RoleViewer, CapDashboard, true},
		{RoleViewer, CapJobs, true},
		{RoleViewer, CapExport, true},
		{RoleViewer, CapLogs, true},
		{RoleViewer, CapLive, true},
		{RoleViewer, CapTunnelWrite, false},
		{RoleViewer, CapUsersManage, false},
		{"mystery", CapDashboard, false},
		{"", CapDashboard, false},
	}
	for _, c := range cases {
		if got := roleAllows(c.role, c.cap); got != c.want {
			t.Fatalf("roleAllows(%q, %q) = %v, want %v", c.role, c.cap, got, c.want)
		}
	}
}
