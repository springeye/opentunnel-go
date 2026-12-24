// Durable certificate jobs and the API domain's certificate store,
// with the lease semantics of the upstream jobs table
// (crates/opentunnel-server/src/store.rs): a job is claimed
// with a conditional update that sets a two-minute lease, the runner
// extends the lease while the attempt runs, and only the lease holder
// may record the result. A single-node server keeps the same
// semantics so a restarted process takes its own jobs back at once,
// and future multi-instance deployments stay correct.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// LeaseMS is how long a job lease lasts; the runner extends it while
// the job runs (upstream LEASE_MS).
const LeaseMS int64 = 2 * 60 * 1000

// JobKind names what a job issues (upstream JobKind).
type JobKind string

const (
	JobIssue  JobKind = "issue"  // the first certificate for a CSR
	JobRenew  JobKind = "renew"  // a renewal alongside the current certificate
	JobServer JobKind = "server" // the API domain's own certificate
)

// ParseJobKind maps a stored kind; anything unrecognized is issue,
// as upstream JobKind::parse does.
func ParseJobKind(value string) JobKind {
	switch value {
	case "renew":
		return JobRenew
	case "server":
		return JobServer
	default:
		return JobIssue
	}
}

// Job is one durable issuance job.
type Job struct {
	CertificateID string
	// TunnelID is empty for the server's own certificates.
	TunnelID string
	Kind     JobKind
	// Directory is the ACME directory URL the job was queued against
	// (M12: the jobs page shows which CA each job used; empty for
	// jobs queued before M12 or without ACME).
	Directory   string
	Identifiers []string
	CSR         string
	Attempts    int
	CreatedAtMS int64
}

// migrateV6 adds the jobs table's directory column (M12): the ACME
// directory URL the job was queued against, kept on the row so the
// admin console can show which CA each job — past ones included —
// went through. Existing rows read back NULL ("" in Go).
func migrateV6(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `ALTER TABLE jobs ADD COLUMN directory TEXT NULL`)
	return err
}

// migrateV4 adds the durable jobs and server_certificates tables
// (upstream store.rs SCHEMA's jobs / server_certificates).
func migrateV4(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE jobs (
		certificate_id TEXT NOT NULL PRIMARY KEY,
		tunnel_id      TEXT NULL,
		kind           TEXT NOT NULL,
		identifiers    TEXT NOT NULL,
		csr            TEXT NOT NULL,
		status         TEXT NOT NULL,
		attempts       INT  NOT NULL DEFAULT 0,
		run_at         INT  NOT NULL,
		lease_owner    TEXT NULL,
		lease_until    INT  NULL,
		last_error     TEXT NULL,
		created_at     INT  NOT NULL,
		updated_at     INT  NOT NULL
	)`)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `CREATE INDEX jobs_due ON jobs (status, run_at)`)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `CREATE TABLE server_certificates (
		name         TEXT NOT NULL PRIMARY KEY,
		private_key  TEXT NOT NULL,
		csr          TEXT NOT NULL,
		certificate  TEXT NULL,
		chain        TEXT NULL,
		expiry       TEXT NULL,
		updated_at   INT  NOT NULL
	)`)
	return err
}

// AddJob queues a job to run at runAt; false when a job with the same
// certificate ID already exists (upstream add_job).
func (s *Store) AddJob(ctx context.Context, job Job, runAtMS int64) (bool, error) {
	identifiers, err := json.Marshal(job.Identifiers)
	if err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO jobs
		(certificate_id, tunnel_id, kind, identifiers, csr, directory, status, attempts, run_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?)`,
		job.CertificateID, nullable(job.TunnelID), string(job.Kind), string(identifiers), job.CSR, nullable(job.Directory),
		job.Attempts, runAtMS, job.CreatedAtMS, job.CreatedAtMS)
	if err != nil {
		if isUniqueViolation(err) {
			return false, nil
		}
		return false, fmt.Errorf("add job %s: %w", job.CertificateID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// JobStatus reads a job's status ("pending", "done", "failed",
// "abandoned"); empty when there is no such job.
func (s *Store) JobStatus(ctx context.Context, certificateID string) (string, error) {
	var status sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT status FROM jobs WHERE certificate_id = ?`, certificateID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("job status %s: %w", certificateID, err)
	}
	return status.String, nil
}

// JobPending reports whether the job is still queued.
func (s *Store) JobPending(ctx context.Context, certificateID string) (bool, error) {
	status, err := s.JobStatus(ctx, certificateID)
	return status == "pending", err
}

// PendingJobCount counts pending jobs cluster-wide, for the issuance
// backlog (upstream pending_jobs).
func (s *Store) PendingJobCount(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE status = 'pending'`).Scan(&count)
	return count, err
}

// DueJobIDs lists pending jobs due at nowMS that nobody else holds an
// unexpired lease on, soonest first (upstream due_job_ids).
func (s *Store) DueJobIDs(ctx context.Context, owner string, nowMS int64, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT certificate_id FROM jobs
		WHERE status = 'pending' AND run_at <= ?
		  AND (lease_until IS NULL OR lease_until < ? OR lease_owner = ?)
		ORDER BY run_at LIMIT ?`, nowMS, nowMS, owner, limit)
	if err != nil {
		return nil, fmt.Errorf("scan due jobs: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ClaimJob takes a due job for owner until nowMS + LeaseMS, unless
// another process holds an unexpired lease. Returns nil when the job
// was taken by someone else or is no longer due (upstream claim_job).
func (s *Store) ClaimJob(ctx context.Context, certificateID, owner string, nowMS int64) (*Job, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET lease_owner = ?, lease_until = ?
		WHERE certificate_id = ? AND status = 'pending' AND run_at <= ?
		  AND (lease_until IS NULL OR lease_until < ? OR lease_owner = ?)`,
		owner, nowMS+LeaseMS, certificateID, nowMS, nowMS, owner)
	if err != nil {
		return nil, fmt.Errorf("claim job %s: %w", certificateID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, nil
	}
	row := s.db.QueryRowContext(ctx, `SELECT certificate_id, tunnel_id, kind, identifiers, csr, attempts, created_at
		FROM jobs WHERE certificate_id = ? AND lease_owner = ?`, certificateID, owner)
	var job Job
	var tunnelID sql.NullString
	var kind string
	var identifiers string
	var attempts sql.NullInt64
	var createdAt sql.NullInt64
	if err := row.Scan(&job.CertificateID, &tunnelID, &kind, &identifiers, &job.CSR, &attempts, &createdAt); err != nil {
		return nil, fmt.Errorf("read claimed job %s: %w", certificateID, err)
	}
	job.TunnelID = tunnelID.String
	job.Kind = ParseJobKind(kind)
	if err := json.Unmarshal([]byte(identifiers), &job.Identifiers); err != nil {
		return nil, fmt.Errorf("job %s identifiers: %w", certificateID, err)
	}
	job.Attempts = int(attempts.Int64)
	job.CreatedAtMS = createdAt.Int64
	return &job, nil
}

// ClaimDueJobs takes up to limit due jobs for owner (upstream
// claim_due_jobs).
func (s *Store) ClaimDueJobs(ctx context.Context, owner string, nowMS int64, limit int) ([]*Job, error) {
	ids, err := s.DueJobIDs(ctx, owner, nowMS, limit)
	if err != nil {
		return nil, err
	}
	var claimed []*Job
	for _, id := range ids {
		job, err := s.ClaimJob(ctx, id, owner, nowMS)
		if err != nil {
			return nil, err
		}
		if job != nil {
			claimed = append(claimed, job)
		}
	}
	return claimed, nil
}

// JobSchedule lists pending jobs with when owner may take each (Unix
// ms) and their kind: due when run_at passed and any lease of another
// process expired. Those takeable at nowMS come first, renewals and
// the server's own before first issuance (so a flood of new
// certificates cannot hold renewals up), then the rest soonest first
// (upstream job_schedule).
func (s *Store) JobSchedule(ctx context.Context, owner string, nowMS int64, limit int) ([]JobScheduleEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT certificate_id,
			MAX(run_at, CASE WHEN lease_until IS NULL OR lease_owner = ? THEN 0 ELSE lease_until + 1 END) AS ready_at,
			kind
		FROM jobs WHERE status = 'pending'
		ORDER BY ready_at > ?, kind = 'issue', ready_at LIMIT ?`,
		owner, nowMS, limit)
	if err != nil {
		return nil, fmt.Errorf("job schedule: %w", err)
	}
	defer rows.Close()
	var entries []JobScheduleEntry
	for rows.Next() {
		var entry JobScheduleEntry
		var kind string
		var readyAt sql.NullInt64
		if err := rows.Scan(&entry.CertificateID, &readyAt, &kind); err != nil {
			return nil, err
		}
		entry.ReadyAtMS = max64(readyAt.Int64, 0)
		entry.Kind = ParseJobKind(kind)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// JobScheduleEntry is one pending job in the schedule.
type JobScheduleEntry struct {
	CertificateID string
	ReadyAtMS     int64
	Kind          JobKind
}

// ExtendLease extends a lease owner still holds; false once it lost
// it (upstream extend_lease).
func (s *Store) ExtendLease(ctx context.Context, certificateID, owner string, nowMS int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET lease_until = ?
		WHERE certificate_id = ? AND lease_owner = ? AND status = 'pending'`,
		nowMS+LeaseMS, certificateID, owner)
	if err != nil {
		return false, fmt.Errorf("extend lease %s: %w", certificateID, err)
	}
	affected, err := result.RowsAffected()
	return err == nil && affected == 1, err
}

// ReleaseLeases gives up every lease owner holds, on shutdown, so a
// restarted server resumes the jobs at once (upstream release_leases).
func (s *Store) ReleaseLeases(ctx context.Context, owner string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET lease_owner = NULL, lease_until = NULL WHERE lease_owner = ?`, owner)
	if err != nil {
		return fmt.Errorf("release leases: %w", err)
	}
	return nil
}

// FinishJob records a job's final status and releases its lease.
// False if owner no longer held it (upstream finish_job).
func (s *Store) FinishJob(ctx context.Context, certificateID, owner, status string, lastError string, nowMS int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = ?, last_error = ?, updated_at = ?,
		lease_owner = NULL, lease_until = NULL
		WHERE certificate_id = ? AND lease_owner = ?`,
		status, nullable(lastError), nowMS, certificateID, owner)
	if err != nil {
		return false, fmt.Errorf("finish job %s: %w", certificateID, err)
	}
	affected, err := result.RowsAffected()
	return err == nil && affected == 1, err
}

// RetryJob schedules another attempt and releases the lease. False if
// owner no longer held it (upstream retry_job).
func (s *Store) RetryJob(ctx context.Context, certificateID, owner string, attempts int, runAtMS int64, lastError string, nowMS int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET attempts = ?, run_at = ?, last_error = ?, updated_at = ?,
		lease_owner = NULL, lease_until = NULL
		WHERE certificate_id = ? AND lease_owner = ?`,
		attempts, runAtMS, lastError, nowMS, certificateID, owner)
	if err != nil {
		return false, fmt.Errorf("retry job %s: %w", certificateID, err)
	}
	affected, err := result.RowsAffected()
	return err == nil && affected == 1, err
}

// RescheduleJob resets a pending job's run_at to the given time and
// clears any stale lease, so a waiting runner (or a freshly restarted
// one) picks it up immediately: the forced retry behind the admin
// console's reissue button and the reconfiguration's re-apply after a
// CA switch. It touches only pending jobs — a running attempt (its
// lease held and extended) is left alone; one caller wins.
func (s *Store) RescheduleJob(ctx context.Context, certificateID string, runAtMS, nowMS int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET run_at = ?, updated_at = ?,
		lease_owner = NULL, lease_until = NULL
		WHERE certificate_id = ? AND status = 'pending'`, runAtMS, nowMS, certificateID)
	if err != nil {
		return false, fmt.Errorf("reschedule job %s: %w", certificateID, err)
	}
	affected, err := result.RowsAffected()
	return err == nil && affected == 1, err
}

// RequeueFailedJob queues a failed job again as if it were new,
// keeping its last error; one caller wins (upstream requeue_failed_job).
func (s *Store) RequeueFailedJob(ctx context.Context, certificateID string, nowMS int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = 'pending', attempts = 0, run_at = ?,
		created_at = ?, updated_at = ?, lease_owner = NULL, lease_until = NULL
		WHERE certificate_id = ? AND status = 'failed'`, nowMS, nowMS, nowMS, certificateID)
	if err != nil {
		return false, fmt.Errorf("requeue job %s: %w", certificateID, err)
	}
	affected, err := result.RowsAffected()
	return err == nil && affected == 1, err
}

// FailedIssueJobs lists failed first-issuance jobs (for the startup
// reconcile's one-time requeue).
func (s *Store) FailedIssueJobs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT certificate_id FROM jobs WHERE status = 'failed' AND kind = 'issue'`)
	if err != nil {
		return nil, fmt.Errorf("failed issue jobs: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// LeasedJobIdentifiers lists the identifiers of every job some
// process is running now (an unexpired lease), whose challenge
// records are in use.
func (s *Store) LeasedJobIdentifiers(ctx context.Context, nowMS int64) ([][]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT identifiers FROM jobs WHERE status = 'pending' AND lease_until >= ?`, nowMS)
	if err != nil {
		return nil, fmt.Errorf("leased job identifiers: %w", err)
	}
	defer rows.Close()
	var result [][]string
	for rows.Next() {
		var identifiers string
		if err := rows.Scan(&identifiers); err != nil {
			return nil, err
		}
		var parsed []string
		if json.Unmarshal([]byte(identifiers), &parsed) == nil {
			result = append(result, parsed)
		}
	}
	return result, rows.Err()
}

// JobAttempts reads how many failed attempts a job has recorded (a
// test-facing read).
func (s *Store) JobAttempts(ctx context.Context, certificateID string) (int, error) {
	var attempts sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT attempts FROM jobs WHERE certificate_id = ?`, certificateID).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("job attempts %s: %w", certificateID, err)
	}
	return int(attempts.Int64), nil
}

// JobLastError reads a job's last error text (a test-facing read).
func (s *Store) JobLastError(ctx context.Context, certificateID string) (string, error) {
	var lastError sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT last_error FROM jobs WHERE certificate_id = ?`, certificateID).Scan(&lastError)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("job last error %s: %w", certificateID, err)
	}
	return lastError.String, nil
}

// JobStatusCounts counts jobs by status (the admin console's jobs
// page and live stats).
func (s *Store) JobStatusCounts(ctx context.Context) (pending, done, failed, abandoned int64, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT status, COUNT(*) FROM jobs GROUP BY status`)
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("job status counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			return 0, 0, 0, 0, err
		}
		switch status {
		case "pending":
			pending = n
		case "done":
			done = n
		case "failed":
			failed = n
		case "abandoned":
			abandoned = n
		}
	}
	return pending, done, failed, abandoned, rows.Err()
}

// JobRow is one jobs-table row as the admin console's jobs page shows
// it (M7; M12 adds identifiers, the directory and updated_at).
type JobRow struct {
	CertificateID string
	TunnelID      string
	Kind          JobKind
	Identifiers   []string
	// Directory is the ACME directory the job was queued against
	// (empty for pre-M12 rows).
	Directory    string
	Status       string
	Attempts     int
	RunAtMS      int64
	LeaseOwner   string
	LeaseUntilMS int64
	LastError    string
	CreatedAtMS  int64
	UpdatedAtMS  int64
}

// jobRowColumns is the SELECT list shared by the jobs page's readers.
const jobRowColumns = `certificate_id, tunnel_id, kind, identifiers, directory, status, attempts,
		run_at, lease_owner, lease_until, last_error, created_at, updated_at`

// scanJobRow scans one jobRowColumns row (nullables included).
func scanJobRow(scan func(dest ...any) error) (JobRow, error) {
	var row JobRow
	var tunnelID, leaseOwner, lastError, directory sql.NullString
	var leaseUntil sql.NullInt64
	var identifiers string
	if err := scan(&row.CertificateID, &tunnelID, &row.Kind, &identifiers, &directory, &row.Status, &row.Attempts,
		&row.RunAtMS, &leaseOwner, &leaseUntil, &lastError, &row.CreatedAtMS, &row.UpdatedAtMS); err != nil {
		return JobRow{}, err
	}
	row.TunnelID = tunnelID.String
	row.LeaseOwner = leaseOwner.String
	row.LeaseUntilMS = leaseUntil.Int64
	row.LastError = lastError.String
	row.Directory = directory.String
	// Older rows always carry a JSON array; a broken one degrades to
	// no identifiers rather than failing the whole page.
	_ = json.Unmarshal([]byte(identifiers), &row.Identifiers)
	row.Kind = ParseJobKind(string(row.Kind))
	return row, nil
}

// AllJobs lists the newest jobs first, up to limit (the admin
// console's jobs page).
func (s *Store) AllJobs(ctx context.Context, limit int) ([]JobRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobRowColumns+`
		FROM jobs ORDER BY created_at DESC, certificate_id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	defer rows.Close()
	var out []JobRow
	for rows.Next() {
		row, err := scanJobRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// JobsForTunnel lists a tunnel's jobs, newest first, up to limit (the
// tunnel detail page's certificate block, M12).
func (s *Store) JobsForTunnel(ctx context.Context, tunnelID string, limit int) ([]JobRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobRowColumns+`
		FROM jobs WHERE tunnel_id = ? ORDER BY created_at DESC, certificate_id LIMIT ?`, tunnelID, limit)
	if err != nil {
		return nil, fmt.Errorf("list tunnel jobs: %w", err)
	}
	defer rows.Close()
	var out []JobRow
	for rows.Next() {
		row, err := scanJobRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// LatestServerJob reads the newest job for the API domain's own
// certificate — the setup status page's terminal-state source: its
// status/attempts/last error/run-at tell issuing from gave-up. Nil
// when no server job was ever queued.
func (s *Store) LatestServerJob(ctx context.Context) (*JobRow, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+jobRowColumns+`
		FROM jobs WHERE kind = 'server'
		ORDER BY created_at DESC, certificate_id LIMIT 1`)
	j, err := scanJobRow(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("latest server job: %w", err)
	}
	return &j, nil
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// isUniqueViolation reports a duplicate primary key, the SQLite form
// of MySQL's ER_DUP_ENTRY.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var iface interface{ Error() string }
	if errors.As(err, &iface) {
		text := iface.Error()
		return strings.Contains(text, "UNIQUE constraint failed")
	}
	return false
}
