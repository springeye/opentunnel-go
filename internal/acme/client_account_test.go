// Registration regression (M11 CA switching): a stored account key
// (ACME_ACCOUNT_KEY_JWK or the meta-table copy) must never skip the
// newAccount registration. ACME accounts are per directory: the same
// key is registered with every CA it is used against, and the client
// keeps the account URL in memory only, so a process restart (as
// after the reconfiguration wizard rewrites the config against a new
// CA) always registers anew — with Let's Encrypt, ZeroSSL, or any
// other directory.
package acme

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/springeye/opentunnel-go/internal/dns"
)

type noopProvider struct{}

func (noopProvider) CreateTXT(name, value string) (dns.TxtRecord, error) {
	return dns.TxtRecord{}, nil
}
func (noopProvider) DeleteTXT(dns.TxtRecord) bool { return true }

// newRegistrationServer is a minimal ACME directory: it counts
// newAccount posts and fails every order with a permanent problem, so
// Issue stops right after the registration.
func newRegistrationServer(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var registrations atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/dir", func(w http.ResponseWriter, r *http.Request) {
		// Same-origin URLs only (checkURL refuses cross-origin ones).
		base := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"newNonce":   base + "/newNonce",
			"newAccount": base + "/newAccount",
			"newOrder":   base + "/newOrder",
		})
	})
	mux.HandleFunc("/newNonce", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Replay-Nonce", "nonce-1")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/newAccount", func(w http.ResponseWriter, r *http.Request) {
		registrations.Add(1)
		w.Header().Set("Replay-Nonce", "nonce-2")
		w.Header().Set("Location", "https://ca.invalid/acct/1")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("{}"))
	})
	mux.HandleFunc("/newOrder", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Replay-Nonce", "nonce-3")
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"type":"urn:ietf:params:acme:error:rejectedIdentifier","detail":"test stop"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// Rewrite the directory URL to the test server's origin.
	return srv, &registrations
}

// ecdsaKeyForTest makes a P-256 key for CSR building.
func ecdsaKeyForTest() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

func TestIssueRegistersEvenWithAPresetAccountKey(t *testing.T) {
	srv, registrations := newRegistrationServer(t)
	jwk, err := GenerateAccountJWK()
	if err != nil {
		t.Fatal(err)
	}
	directory := srv.URL + "/dir"
	client, err := New(Config{
		Directory:     directory,
		Email:         "ops@example.com",
		AccountKeyJWK: jwk,
	}, noopProvider{})
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsaKeyForTest()
	if err != nil {
		t.Fatal(err)
	}
	// The order is refused, but only after the account registration.
	if _, err := client.Issue(context.Background(), []string{"a.test"}, csrPEM(t, key, "a.test"), nil); err == nil {
		t.Fatal("Issue unexpectedly succeeded")
	}
	if n := registrations.Load(); n != 1 {
		t.Fatalf("newAccount calls = %d, want exactly 1", n)
	}
	// A fresh client with the same stored key (the restart path)
	// registers again: accounts live per directory, in memory.
	client2, err := New(Config{
		Directory:     directory,
		Email:         "ops@example.com",
		AccountKeyJWK: jwk,
	}, noopProvider{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client2.Issue(context.Background(), []string{"a.test"}, csrPEM(t, key, "a.test"), nil); err == nil {
		t.Fatal("second Issue unexpectedly succeeded")
	}
	if n := registrations.Load(); n != 2 {
		t.Fatalf("newAccount calls = %d, want 2 (registration is never skipped)", n)
	}
}

// The directory URL named by the config is what the client fetches:
// switching CAs (a different ACME_URL) points registration and orders
// at the new CA.
func TestIssueUsesTheConfiguredDirectory(t *testing.T) {
	srv, registrations := newRegistrationServer(t)
	jwk, _ := GenerateAccountJWK()
	client, err := New(Config{
		Directory:     srv.URL + "/dir",
		Email:         "ops@example.com",
		AccountKeyJWK: jwk,
	}, noopProvider{})
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsaKeyForTest()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = client.Issue(context.Background(), []string{"a.test"}, csrPEM(t, key, "a.test"), nil)
	if n := registrations.Load(); n != 1 {
		t.Fatalf("newAccount calls = %d, want 1", n)
	}
}
