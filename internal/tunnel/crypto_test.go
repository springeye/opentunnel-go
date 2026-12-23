package tunnel

import (
	"strings"
	"testing"
)

func TestHashTokenMatchesUpstream(t *testing.T) {
	// sha256("token") in hex, as crypto.subtle.digest produced it
	// (upstream crypto.rs tests).
	want := "3c469e9d6c5875d37a43f353d4f88e61fcf812c66eee3457465a40b0da4153e0"
	if got := HashToken("token"); got != want {
		t.Fatalf("HashToken(token) = %s, want %s", got, want)
	}
	if !TokenMatches("token", HashToken("token")) {
		t.Error("TokenMatches(token, hash) = false, want true")
	}
	if TokenMatches("other", HashToken("token")) {
		t.Error("TokenMatches(other, hash) = true, want false")
	}
	if TokenMatches("token", "short") {
		t.Error("TokenMatches with a different-length hash = true, want false")
	}
}

func TestSlugShape(t *testing.T) {
	for i := 0; i < 100; i++ {
		slug, err := Slug()
		if err != nil {
			t.Fatalf("Slug: %v", err)
		}
		if len(slug) != 12 {
			t.Fatalf("slug len = %d, want 12", len(slug))
		}
		for _, c := range slug {
			if !strings.ContainsRune(string(slugAlphabet), c) {
				t.Fatalf("slug %q has character %q outside the base32 alphabet", slug, c)
			}
		}
	}
}

func TestTokenShape(t *testing.T) {
	token, err := Token()
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	// rly_ + 32 bytes base64url unpadded = 4 + 43 characters.
	if !strings.HasPrefix(token, "rly_") || len(token) != 47 {
		t.Fatalf("token = %q, want rly_ + 43 base64url characters", token)
	}
	if strings.Contains(token, "=") || strings.ContainsAny(token, "+/") {
		t.Fatalf("token %q is not unpadded base64url", token)
	}
}
