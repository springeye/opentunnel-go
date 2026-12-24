// The Settings page's update check (admin only): the server asks the
// GitHub releases API for the latest published release, compares it
// with the running binary's version (a plain numeric semver
// comparison, no network client tricks), and answers JSON the page's
// button renders inline. Results are cached for an hour; the check is
// best-effort — offline or rate-limited deployments just get the
// failure text.
package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// releasesURL is the GitHub API endpoint queried for the latest
// release. A package variable so tests can point it at a stub.
var releasesURL = "https://api.github.com/repos/springeye/opentunnel-go/releases/latest"

// updateCheckTimeout bounds the whole request; GitHub answering
// slower than this is reported as a failed check.
const updateCheckTimeout = 5 * time.Second

// updateCheckCacheTTL is how long a successful answer is reused.
const updateCheckCacheTTL = time.Hour

// updateClient is the HTTP client the check uses (a variable so tests
// can slow it down to exercise the timeout path).
var updateClient = &http.Client{Timeout: updateCheckTimeout}

// updateResult is the JSON the POST /settings/update-check endpoint
// answers with.
type updateResult struct {
	Latest     string `json:"latest"`
	Current    string `json:"current"`
	UpToDate   bool   `json:"upToDate"`
	ReleaseURL string `json:"releaseURL"`
	Error      string `json:"error,omitempty"`
}

// The one-hour cache of the last successful check (failures are never
// cached, so a transient outage retries on the next click).
var (
	updateMu       sync.Mutex
	updateCachedAt time.Time
	updateCached   updateResult
)

// githubRelease is the fields the releases/latest response carries
// that we read.
type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

// fetchLatestRelease queries the releases API (best effort).
func fetchLatestRelease() (githubRelease, error) {
	req, err := http.NewRequest(http.MethodGet, releasesURL, nil)
	if err != nil {
		return githubRelease{}, err
	}
	// GitHub requires a User-Agent on API requests.
	req.Header.Set("User-Agent", "opentunnel-go")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := updateClient.Do(req)
	if err != nil {
		return githubRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return githubRelease{}, fmt.Errorf("github api status %d", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return githubRelease{}, err
	}
	return rel, nil
}

// compareVersions compares two dotted version strings numerically,
// ignoring a leading "v" and padding missing segments with zero.
// Returns -1 when a < b, 0 when equal, 1 when a > b. Non-numeric
// segments compare as zero.
func compareVersions(a, b string) int {
	nums := func(v string) []int {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		parts := strings.Split(v, ".")
		out := make([]int, len(parts))
		for i, p := range parts {
			n, _ := strconv.Atoi(strings.TrimSpace(p))
			out[i] = n
		}
		return out
	}
	as, bs := nums(a), nums(b)
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		var av, bv int
		if i < len(as) {
			av = as[i]
		}
		if i < len(bs) {
			bv = bs[i]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

// handleUpdateCheck is POST /settings/update-check: the CSRF and
// admin gates come from the auth middleware; the body is the JSON
// result, always HTTP 200 (the error travels in the payload).
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	result := s.checkUpdate()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(result)
}

// checkUpdate runs the comparison with the cache applied.
func (s *Server) checkUpdate() updateResult {
	current := s.version
	if current == "" {
		current = "dev"
	}
	updateMu.Lock()
	cached, fresh := updateCached, time.Since(updateCachedAt) < updateCheckCacheTTL
	updateMu.Unlock()
	if fresh {
		out := cached
		out.Current = current
		out.UpToDate = compareVersions(current, out.Latest) >= 0
		return out
	}
	rel, err := fetchLatestRelease()
	if err != nil {
		return updateResult{Current: current, Error: err.Error()}
	}
	out := updateResult{
		Latest:     strings.TrimPrefix(rel.TagName, "v"),
		ReleaseURL: rel.HTMLURL,
		Current:    current,
	}
	out.UpToDate = compareVersions(current, out.Latest) >= 0
	updateMu.Lock()
	updateCached, updateCachedAt = out, time.Now()
	updateMu.Unlock()
	return out
}
