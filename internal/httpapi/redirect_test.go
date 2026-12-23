// HTTP_MODE=redirect behavior, mirroring upstream http.rs
// serve_redirect.
package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// nonFollowing is a client that never follows the 301 out to https://.
var nonFollowing = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func TestRedirectHandler(t *testing.T) {
	srv := httptest.NewServer(RedirectHandler("example.test"))
	defer srv.Close()

	// /health answers 200 {"ok":true} without contacting a store.
	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("health body = %q", body)
	}

	// Everything else is a 301 to https://<domain><request-uri>,
	// preserving path and query.
	resp, err = nonFollowing.Get(srv.URL + "/some/page?x=1&y=2")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMovedPermanently {
		t.Fatalf("redirect status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "https://example.test/some/page?x=1&y=2" {
		t.Fatalf("location = %q", got)
	}

	// The bare root redirects to "https://<domain>/".
	resp, err = nonFollowing.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Location"); got != "https://example.test/" {
		t.Fatalf("root location = %q", got)
	}
}
