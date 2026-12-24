// M12: the jobs table's directory column — schema v6, the persisted
// directory read back on the jobs page's rows, and the upgrade from a
// pre-M12 (v5) database.
package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrationV6RecordsDirectory(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if v, err := st.Version(ctx); err != nil || v != 6 {
		t.Fatalf("version = %d, %v; want 6", v, err)
	}
	job := jobFixture("cert_dir1")
	job.Directory = "https://acme-staging-v02.api.letsencrypt.org/directory"
	if _, err := st.AddJob(ctx, job, 500); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	rows, err := st.AllJobs(ctx, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("AllJobs: %v, %d rows", err, len(rows))
	}
	row := rows[0]
	if row.Directory != job.Directory {
		t.Fatalf("directory = %q, want %q", row.Directory, job.Directory)
	}
	if len(row.Identifiers) != 2 || row.Identifiers[1] != "*.tunnel123.example.test" {
		t.Fatalf("identifiers = %v", row.Identifiers)
	}
	if row.UpdatedAtMS == 0 {
		t.Fatal("updated_at missing on the row")
	}
}

func TestMigrationFromV5LeavesDirectoryEmpty(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	// Build a v5 database (pre-M12), then let Open upgrade it.
	legacy, err := openMigrated(path, 5)
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st.Close()
	if v, err := st.Version(ctx); err != nil || v != 6 {
		t.Fatalf("upgraded version = %d, %v; want 6", v, err)
	}
	// A job queued without a directory (the pre-M12 shape, and any
	// job under the local CA) reads back empty.
	if _, err := st.AddJob(ctx, jobFixture("cert_legacy"), 500); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	rows, _ := st.AllJobs(ctx, 10)
	if len(rows) != 1 || rows[0].Directory != "" {
		t.Fatalf("legacy job directory = %v, want empty (%d rows)", rows, len(rows))
	}
}

func TestJobsForTunnelListsNewestFirst(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	for _, id := range []string{"cert_t1", "cert_t2"} {
		if _, err := st.AddJob(ctx, jobFixture(id), 500); err != nil {
			t.Fatalf("AddJob %s: %v", id, err)
		}
	}
	// cert_t2 was inserted second, so it is the newer row only if its
	// created_at is newer; give it one.
	if _, err := st.db.ExecContext(ctx, `UPDATE jobs SET created_at = 2_000 WHERE certificate_id = 'cert_t2'`); err != nil {
		t.Fatal(err)
	}
	rows, err := st.JobsForTunnel(ctx, "tunnel123", 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("JobsForTunnel: %v, %d rows", err, len(rows))
	}
	if rows[0].CertificateID != "cert_t2" {
		t.Fatalf("newest first violated: %s then %s", rows[0].CertificateID, rows[1].CertificateID)
	}
}
