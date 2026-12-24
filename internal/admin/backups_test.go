// The backups page (GET/POST /backups*, admin only) and the Settings
// page's About block with the update check: VACUUM INTO snapshot
// creation, the download whitelist (no path traversal), the keep-5
// retention policy, the role gate, and the update check's three
// outcomes (up to date, new version, GitHub unreachable).
package admin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

// newBackupServer is a console wired with a real database file (so
// VACUUM INTO has a source) and an admin account. The returned store
// path is the database file's path.
func newBackupServer(t *testing.T, mut func(*Options)) (*httptest.Server, *store.Store, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "data", "opentunnel.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	opts := Options{
		Store:        st,
		Tunnels:      service.NewService(st, "tunnel.example.com"),
		Domain:       "tunnel.example.com",
		DatabaseFile: dbPath,
		Version:      "dev",
	}
	if mut != nil {
		mut(&opts)
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("admin.New: %v", err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	mustCreateUser(t, st, testUsername, RoleAdmin)
	return httpSrv, st, dbPath
}

func TestBackupPageGating(t *testing.T) {
	srv, st, _ := newBackupServer(t, nil)
	admin := loginAs(t, srv, st, RoleAdmin)
	resp, err := admin.Get(srv.URL + "/backups")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /backups (admin) = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(body, zhCatalog["backups_create"]) || !strings.Contains(body, zhCatalog["backups_empty"]) {
		t.Fatalf("backups page %q lacks the create button or the empty state", body)
	}
	// The sidebar shows the entry for the admin.
	if !strings.Contains(body, `href="/backups"`) {
		t.Fatalf("backups page %q lacks the sidebar entry", body)
	}
	// Operator and viewer answer 403.
	for _, role := range []string{RoleOperator, RoleViewer} {
		client := loginAs(t, srv, st, role)
		resp, err := client.Get(srv.URL + "/backups")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("GET /backups (%s) = %d, want 403", role, resp.StatusCode)
		}
	}
}

func TestBackupCreateListDownload(t *testing.T) {
	srv, st, dbPath := newBackupServer(t, nil)
	admin := loginAs(t, srv, st, RoleAdmin)
	csrf := setupCSRF(t, admin, srv, "/backups")

	resp := form(t, srv, "/backups/create", url.Values{"csrf": {csrf}}, admin)
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, "/backups?created=") {
		t.Fatalf("create = %d (%s), want 303 /backups?created=…", resp.StatusCode, loc)
	}
	name := strings.TrimPrefix(loc, "/backups?created=")
	if unescaped, err := url.QueryUnescape(name); err == nil {
		name = unescaped
	}
	dir := filepath.Join(filepath.Dir(dbPath), "backups")
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Fatalf("snapshot file missing: %v", err)
	}

	// The page lists it.
	page, err := admin.Get(srv.URL + "/backups")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(page)
	page.Body.Close()
	if !strings.Contains(body, name) {
		t.Fatalf("backups page %q does not list %q", body, name)
	}

	// The download is an attachment whose content is a real SQLite
	// database (VACUUM INTO produced it).
	dl, err := admin.Get(srv.URL + "/backups/download?name=" + url.QueryEscape(name))
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Body.Close()
	raw, err := io.ReadAll(dl.Body)
	if err != nil {
		t.Fatal(err)
	}
	if dl.StatusCode != http.StatusOK {
		t.Fatalf("download = %d", dl.StatusCode)
	}
	if cd := dl.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("download disposition = %q, want attachment", cd)
	}
	if !strings.HasPrefix(string(raw), "SQLite format 3\x00") {
		t.Fatalf("downloaded %d bytes do not start with the SQLite magic", len(raw))
	}
}

func TestBackupDownloadRejectsTraversal(t *testing.T) {
	srv, st, _ := newBackupServer(t, nil)
	admin := loginAs(t, srv, st, RoleAdmin)
	for _, name := range []string{
		"../../opentunnel.db",
		"..%2F..%2Fopentunnel.db",
		"2026-01-01T00:00:00-opentunnel.db-wal",
		"evil.php",
		"",
	} {
		resp, err := admin.Get(srv.URL + "/backups/download?name=" + url.QueryEscape(name))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusNotFound {
			t.Fatalf("download %q = %d, want 400/404", name, resp.StatusCode)
		}
	}
}

func TestBackupRetentionKeepsFive(t *testing.T) {
	srv, st, dbPath := newBackupServer(t, nil)
	admin := loginAs(t, srv, st, RoleAdmin)
	csrf := setupCSRF(t, admin, srv, "/backups")
	dir := filepath.Join(filepath.Dir(dbPath), "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed maxBackups older snapshots with staggered mtimes; the
	// pruning sorts by ModTime.
	base := time.Now().Add(-time.Hour)
	for i := 0; i < maxBackups; i++ {
		name := base.Add(time.Duration(i)*time.Minute).UTC().Format(backupNameLayout) + backupSuffix
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	form(t, srv, "/backups/create", url.Values{"csrf": {csrf}}, admin).Body.Close()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if backupNameRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	if len(names) != maxBackups {
		t.Fatalf("%d snapshots after pruning, want %d", len(names), maxBackups)
	}
	// The oldest seeded snapshot (i == 0) must have been deleted.
	oldest := base.UTC().Format(backupNameLayout) + backupSuffix
	for _, n := range names {
		if n == oldest {
			t.Fatal("the oldest snapshot survived the pruning")
		}
	}
}

// resetUpdateCache clears the update check's cache between tests.
func resetUpdateCache() {
	updateMu.Lock()
	updateCachedAt = time.Time{}
	updateMu.Unlock()
}

// stubServer answers every request with the given body/status.
func stubServer(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestUpdateCheckResults(t *testing.T) {
	srv, st, _ := newBackupServer(t, func(o *Options) { o.Version = "1.0.0" })
	admin := loginAs(t, srv, st, RoleAdmin)
	csrf := setupCSRF(t, admin, srv, "/settings")
	oldURL := releasesURL
	t.Cleanup(func() { releasesURL = oldURL; resetUpdateCache() })

	ask := func(resetCache bool) map[string]any {
		t.Helper()
		if resetCache {
			resetUpdateCache()
		}
		resp := form(t, srv, "/settings/update-check", url.Values{"csrf": {csrf}}, admin)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("update-check = %d", resp.StatusCode)
		}
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("update-check body: %v", err)
		}
		return out
	}

	// 1. Up to date.
	releasesURL = stubServer(t, http.StatusOK, `{"tag_name": "v1.0.0", "html_url": "https://example.com/rel"}`)
	out := ask(true)
	if out["upToDate"] != true || out["latest"] != "1.0.0" || out["current"] != "1.0.0" {
		t.Fatalf("up-to-date result = %v", out)
	}
	// The cache answers the second ask without touching the stub
	// (point the URL at a dead port; the cached result must hold).
	releasesURL = "http://127.0.0.1:1/none"
	out = ask(false)
	if out["upToDate"] != true || out["latest"] != "1.0.0" {
		t.Fatalf("cached result lost after the URL went dead: %v", out)
	}

	// 2. A newer release.
	releasesURL = stubServer(t, http.StatusOK, `{"tag_name": "v2.3.4", "html_url": "https://example.com/v234"}`)
	out = ask(true)
	if out["upToDate"] != false || out["latest"] != "2.3.4" || out["releaseURL"] != "https://example.com/v234" {
		t.Fatalf("new-version result = %v", out)
	}

	// 3. GitHub unreachable (connection refused) and a 500.
	releasesURL = "http://127.0.0.1:1/none"
	out = ask(true)
	if out["error"] == "" {
		t.Fatalf("unreachable GitHub produced %v, want an error", out)
	}
	releasesURL = stubServer(t, http.StatusInternalServerError, "nope")
	out = ask(true)
	if out["error"] == "" {
		t.Fatalf("github 500 produced %v, want an error", out)
	}
}

func TestSettingsPageShowsAboutBlock(t *testing.T) {
	srv, st, _ := newBackupServer(t, nil)
	admin := loginAs(t, srv, st, RoleAdmin)
	resp, err := admin.Get(srv.URL + "/settings")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(resp)
	resp.Body.Close()
	for _, want := range []string{zhCatalog["about_h"], "dev", zhCatalog["sum_schema"], zhCatalog["update_check_btn"]} {
		if !strings.Contains(body, want) {
			t.Fatalf("settings page %q misses %q", body, want)
		}
	}
	// The schema version row shows the store's real version (6 today).
	if !strings.Contains(body, "<td>6</td>") {
		t.Fatalf("settings page %q misses the schema version", body)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.0.0", "1.0.0", 0},
		{"1.2.3", "1.2.4", -1},
		{"2.0.0", "1.9.9", 1},
		{"1.0", "1.0.0", 0},
		{"dev", "99.0", -1},
		{"", "0.0.1", -1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Fatalf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
