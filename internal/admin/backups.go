// The backups page (admin only, CapSettings): one-click online SQLite
// backups through VACUUM INTO, a browser download of the snapshot
// files, and a simple keep-the-newest-N retention policy. Snapshots
// land in backups/ next to the database file (data/backups/ in the
// container, inside the bind mount), so they persist like the rest of
// data/.
package admin

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// maxBackups is the retention policy: creating a new snapshot deletes
// the oldest ones beyond this count.
const maxBackups = 5

// backupNameRe is the strict whitelist for snapshot file names: a UTC
// timestamp of digits and dashes plus the fixed suffix. Anything else
// (in particular anything containing dots, slashes or "..") is
// rejected before it can reach the filesystem — no path traversal.
var backupNameRe = regexp.MustCompile(`^[0-9T-]+-opentunnel\.db$`)

const backupSuffix = "-opentunnel.db"

// backupNameLayout is the UTC timestamp inside the file name: only
// digits, dashes and T (the download whitelist's alphabet).
const backupNameLayout = "2006-01-02T150405"

// backupDir is the directory the snapshots live in, next to the
// database file so it rides the same bind mount.
func (s *Server) backupDir() string {
	return filepath.Join(filepath.Dir(s.dbFile), "backups")
}

// backupFile is one row of the backups list.
type backupFile struct {
	Name    string
	Size    string
	ModMS   int64
	ModTime string
}

// listBackups reads the backup directory, newest first.
func (s *Server) listBackups() []backupFile {
	entries, err := os.ReadDir(s.backupDir())
	if err != nil {
		return nil
	}
	var out []backupFile
	for _, e := range entries {
		if e.IsDir() || !backupNameRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, backupFile{
			Name:    e.Name(),
			Size:    formatBytes(info.Size()),
			ModMS:   info.ModTime().UnixMilli(),
			ModTime: fmtMS(info.ModTime().UnixMilli()),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModMS > out[j].ModMS })
	return out
}

// pruneBackups deletes the oldest snapshot files beyond maxBackups.
// Non-matching names are left alone.
func pruneBackups(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type named struct {
		name string
		mod  int64
	}
	var kept []named
	for _, e := range entries {
		if e.IsDir() || !backupNameRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		kept = append(kept, named{e.Name(), info.ModTime().UnixMilli()})
	}
	if len(kept) <= maxBackups {
		return
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].mod > kept[j].mod })
	for _, old := range kept[maxBackups:] {
		os.Remove(filepath.Join(dir, old.name)) //nolint:errcheck
	}
}

// handleBackups is GET /backups: the snapshot list and the create
// button (with the ?created=<name> success note or ?err=<reason>).
func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	tr := func(key string) string { return s.tr(r, key) }
	s.render(w, http.StatusOK, "backups.html", map[string]any{
		"Layout":  s.baseFor(r, tr("title_backups"), "/backups"),
		"Rows":    s.listBackups(),
		"CSRF":    s.session(r).csrf,
		"Created": r.URL.Query().Get("created"),
		"Err":     r.URL.Query().Get("err"),
	})
}

// handleBackupsCreate is POST /backups/create: run VACUUM INTO into a
// fresh timestamped file, prune the directory to the newest
// maxBackups files, and go back to the page with the name.
func (s *Server) handleBackupsCreate(w http.ResponseWriter, r *http.Request) {
	const back = "/backups"
	fail := func(err error) {
		s.audit(r.Context(), slog.LevelWarn, "backup create", s.actorName(r), "-", "failed", "err", err)
		http.Redirect(w, r, back+"?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
	}
	dir := s.backupDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
		return
	}
	name := time.Now().UTC().Format(backupNameLayout) + backupSuffix
	target := filepath.Join(dir, name)
	// VACUUM INTO requires the target not to exist (a fresh UTC
	// timestamp guarantees that) and produces a consistent snapshot
	// even while the server writes (WAL). Escape the SQL literal.
	sql := fmt.Sprintf("VACUUM INTO '%s'", strings.ReplaceAll(target, "'", "''"))
	if _, err := s.store.DB().ExecContext(r.Context(), sql); err != nil {
		s.audit(r.Context(), slog.LevelWarn, "backup create", s.actorName(r), name, "failed", "err", err)
		os.Remove(target) //nolint:errcheck
		http.Redirect(w, r, back+"?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	pruneBackups(dir)
	s.audit(r.Context(), slog.LevelInfo, "backup create", s.actorName(r), name, "ok")
	http.Redirect(w, r, back+"?created="+url.QueryEscape(name), http.StatusSeeOther)
}

// handleBackupsDownload is GET /backups/download?name=<name>: stream
// the snapshot as an attachment. The name is whitelist-checked before
// it touches a path, so no traversal is possible.
func (s *Server) handleBackupsDownload(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !backupNameRe.MatchString(name) {
		http.Error(w, "invalid backup name", http.StatusBadRequest)
		return
	}
	f, err := os.Open(filepath.Join(s.backupDir(), name)) // #nosec G304 — name whitelisted above
	if err != nil {
		http.Error(w, "backup not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.Error(w, "backup not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}
