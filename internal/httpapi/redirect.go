// HTTP_MODE=redirect: port 80 answers health checks and redirects
// everything else to HTTPS, exactly as upstream http.rs
// serve_redirect does.
package httpapi

import (
	"encoding/json"
	"net/http"
)

// RedirectHandler answers /health with {"ok":true} and 301-redirects
// everything else to https://<domain><request-uri>. The response body
// is empty, the Location carries the path and query (upstream
// serve_redirect; path_and_query defaults to "/").
func RedirectHandler(domain string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(map[string]bool{"ok": true})
			return
		}
		w.Header().Set("Location", "https://"+domain+r.URL.RequestURI())
		w.WriteHeader(http.StatusMovedPermanently)
	})
}
