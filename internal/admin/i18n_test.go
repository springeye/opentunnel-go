// i18n tests (M10): the two catalogs must cover exactly the same key
// set (no untranslated keys), the script-side table must only carry
// existing keys, and every page must render in both languages
// without a missing-translation marker.
package admin

import (
	"net/http"
	"sort"
	"strings"
	"testing"
)

func TestCatalogsCoverSameKeys(t *testing.T) {
	enKeys := make([]string, 0, len(enCatalog))
	for k := range enCatalog {
		enKeys = append(enKeys, k)
	}
	sort.Strings(enKeys)
	zhKeys := make([]string, 0, len(zhCatalog))
	for k := range zhCatalog {
		zhKeys = append(zhKeys, k)
	}
	sort.Strings(zhKeys)
	if len(enKeys) != len(zhKeys) {
		t.Fatalf("en has %d keys, zh has %d", len(enKeys), len(zhKeys))
	}
	for i, k := range enKeys {
		if zhKeys[i] != k {
			t.Fatalf("key sets diverge near %q vs %q", k, zhKeys[i])
		}
		if zhCatalog[k] == "" {
			t.Fatalf("zh catalog misses a value for %q", k)
		}
	}
	for _, k := range jsKeys {
		if _, ok := enCatalog[k]; !ok {
			t.Fatalf("js key %q is not in the catalogs", k)
		}
	}
}

func TestTranslateFallsBackToEnglish(t *testing.T) {
	if got := translate(LangZh, "nav_users"); got != "用户" {
		t.Fatalf("translate zh nav_users = %q", got)
	}
	if got := translate(LangEn, "nav_users"); got != "Users" {
		t.Fatalf("translate en nav_users = %q", got)
	}
	if got := translate(LangZh, "brand_sub"); got != "管理控制台" {
		t.Fatalf("translate zh brand_sub = %q", got)
	}
	// An unknown key is marked so a gap can never pass unnoticed.
	if got := translate(LangEn, "no_such_key"); !strings.HasPrefix(got, missing) {
		t.Fatalf("unknown key = %q, want the %q marker", got, missing)
	}
	// Formatting arguments.
	if got := translate(LangEn, "tunnel_title", "abc"); got != "Tunnel abc" {
		t.Fatalf("translate with arg = %q", got)
	}
}

// pageInLang fetches one page with a language cookie and fails on a
// missing-translation marker.
func pageInLang(t *testing.T, srv string, client *http.Client, path, lang string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv+path, nil)
	if err != nil {
		t.Fatalf("build %s: %v", path, err)
	}
	req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	body := bodyText(resp)
	status := resp.StatusCode
	resp.Body.Close()
	if strings.Contains(body, missing) {
		t.Fatalf("%s in %s renders a missing translation: %q", path, lang, body[maxInt(0, strings.Index(body, missing)-60):minInt(len(body), strings.Index(body, missing)+80)])
	}
	return status, body
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func TestPagesRenderInBothLanguages(t *testing.T) {
	srv, client, _ := newTestServer(t)
	id := createTunnelViaService(t, srv, client)
	for _, lang := range []string{LangEn, LangZh} {
		for _, path := range []string{"/", "/jobs", "/logs", "/live", "/users", "/tunnels/new", "/tunnel/" + id, "/tunnel/" + id + "/delete"} {
			status, _ := pageInLang(t, srv.URL, client, path, lang)
			if status != http.StatusOK {
				t.Fatalf("%s in %s = %d, want 200", path, lang, status)
			}
		}
	}
}

func TestLanguageSwitchSetsCookieAndRedirects(t *testing.T) {
	srv, client, _ := newTestServer(t)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/lang/zh-CN?back=/jobs", nil)
	resp2, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /lang: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusSeeOther || resp2.Header.Get("Location") != "/jobs" {
		t.Fatalf("/lang/zh-CN = %d (%s), want 303 /jobs", resp2.StatusCode, resp2.Header.Get("Location"))
	}
	// An off-site back value is ignored.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/lang/en?back=https://evil.example", nil)
	resp3, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /lang: %v", err)
	}
	resp3.Body.Close()
	if loc := resp3.Header.Get("Location"); loc != "/" {
		t.Fatalf("off-site back = %q, want /", loc)
	}
}
