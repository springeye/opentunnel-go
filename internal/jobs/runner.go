// The durable job runner: claims due jobs (one attempt per claim,
// leases held and extended while the attempt runs), runs ACME orders
// through the client, and records the outcome — retry, failure or
// abandonment — following upstream jobs.rs. First issuance shares all
// but one of the concurrency slots; a renewal or the server's own
// certificate keeps the last one, so a flood of new certificates
// cannot hold renewals up.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/springeye/opentunnel-go/internal/acme"
	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// Issuer is what an attempt orders with (the ACME client).
type Issuer interface {
	Issue(ctx context.Context, identifiers []string, csrPEM string, onChallenge acme.ChallengeFunc) (*cert.Issued, error)
}

// Without a known reason to wake earlier (a queued job, or one
// finishing), the runner polls again after this long plus up to as
// much again of jitter (upstream POLL_MS = 30 s).
const pollMS = 30_000

// Runner claims and executes certificate jobs.
type Runner struct {
	store        *store.Store
	service      *service.Service
	issuer       Issuer
	server       *ServerCertificates
	concurrency  int
	retryDelayMS int64
	domain       string
	// owner is this process's name on job leases.
	owner string

	mu      sync.Mutex
	running map[string]store.JobKind
	stopped bool
	// directory is the ACME directory URL jobs are queued against
	// (recorded on each row so the console can show the CA used).
	directory string
	// requeued: the startup-only requeue of failed jobs ran once.
	requeued bool
	// wake nudges the loop: a job was queued or finished.
	wake chan struct{}
	// loopDone / reconcileDone close when the loop and the reconcile
	// have exited (for WaitIdle); wg tracks the attempts in flight.
	loopDone      chan struct{}
	reconcileDone chan struct{}
	wg            sync.WaitGroup
}

// LeaseOwner is this process's lease name (upstream lease_owner: the
// machine ID where available, else a random name; here always a
// random name, which a restarted process takes over from as soon as
// the lease expires).
func LeaseOwner() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "process-unknown"
	}
	return fmt.Sprintf("process-%x", binary.LittleEndian.Uint64(b[:]))
}

// NewRunner builds the runner and wires the service's job queue to
// it, so binds and renewals enqueue jobs here.
func NewRunner(st *store.Store, svc *service.Service, issuer Issuer, concurrency int, retryDelayMS int64, domain string) *Runner {
	if concurrency < 1 {
		concurrency = 1
	}
	r := &Runner{
		store:         st,
		service:       svc,
		issuer:        issuer,
		concurrency:   concurrency,
		retryDelayMS:  retryDelayMS,
		domain:        strings.ToLower(domain),
		owner:         LeaseOwner(),
		running:       map[string]store.JobKind{},
		wake:          make(chan struct{}, 1),
		loopDone:      make(chan struct{}),
		reconcileDone: make(chan struct{}),
	}
	svc.SetJobQueue(r.queue)
	return r
}

// SetServerCertificates wires the API domain's own certificate flow
// and hands it the runner's wake-up and running-check hooks (the
// forced retry of the admin console's reissue button).
func (r *Runner) SetServerCertificates(s *ServerCertificates) {
	r.server = s
	s.setRunnerHooks(r.Nudge, r.isRunning)
}

// SetDirectory records the ACME directory URL every job queued from
// now on is ordered against (main.go, after building the ACME
// client). Existing rows keep their own directory.
func (r *Runner) SetDirectory(directory string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.directory = directory
}

// isRunning reports whether an attempt of the certificate's job is
// executing in this process right now.
func (r *Runner) isRunning(certificateID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.running[certificateID]
	return ok
}

// queue is the service's QueueFunc: it persists the job and wakes the
// runner (upstream add_job + notify_one).
func (r *Runner) queue(ctx context.Context, tunnelID, certificateID, kind string, identifiers []string, csr string) error {
	r.mu.Lock()
	directory := r.directory
	r.mu.Unlock()
	added, err := r.store.AddJob(ctx, store.Job{
		CertificateID: certificateID,
		TunnelID:      tunnelID,
		Kind:          store.ParseJobKind(kind),
		Directory:     directory,
		Identifiers:   identifiers,
		CSR:           csr,
		CreatedAtMS:   nowMS(),
	}, nowMS())
	if err != nil {
		return err
	}
	if added {
		r.Nudge()
	}
	return nil
}

// Nudge wakes the runner loop at once.
func (r *Runner) Nudge() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run executes due jobs until ctx ends, at most concurrency at a
// time, and reconciles orphaned issuance (upstream run + run_reconcile).
func (r *Runner) Run(ctx context.Context) {
	defer close(r.loopDone)
	go r.runReconcile(ctx)
	for {
		next, err := r.startDue(ctx)
		if err != nil {
			slog.Error("failed to start certificate jobs", "err", err)
		}
		wait := time.Duration(pollMS+pollMS/2) * time.Millisecond
		if next > 0 {
			if d := time.Duration(next-nowMS()) * time.Millisecond; d < wait {
				if d < 50*time.Millisecond {
					d = 50 * time.Millisecond
				}
				wait = d
			}
		}
		select {
		case <-ctx.Done():
			r.release()
			return
		case <-r.wake:
		case <-time.After(wait):
		}
	}
}

// WaitIdle waits until the runner has stopped completely: the loop
// exited (releasing its leases), the reconcile exited, and no attempt
// is in flight. Call it after cancelling the Run context and before
// closing the store, so no goroutine touches the database afterwards
// (tests use this to shut down without "database is closed" noise).
func (r *Runner) WaitIdle() {
	<-r.loopDone
	<-r.reconcileDone
	r.wg.Wait()
	for {
		r.mu.Lock()
		n := len(r.running)
		r.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// startDue claims and starts due jobs while there is room. Returns
// when the next job not yet due may be taken (0: just poll).
func (r *Runner) startDue(ctx context.Context) (int64, error) {
	if ctx.Err() != nil {
		return 0, nil // shutting down; the loop exits next
	}
	r.mu.Lock()
	running := len(r.running)
	stopped := r.stopped
	r.mu.Unlock()
	if stopped {
		return 0, nil
	}
	if running >= r.concurrency {
		return 0, nil // a finishing task wakes the runner
	}
	now := nowMS()
	limit := r.concurrency + running + 1
	schedule, err := r.store.JobSchedule(ctx, r.owner, now, limit)
	if err != nil {
		return 0, err
	}
	var next int64
	for _, entry := range schedule {
		if entry.ReadyAtMS > now {
			if next == 0 || entry.ReadyAtMS < next {
				next = entry.ReadyAtMS
			}
		}
	}
	if next == 0 && len(schedule) == limit {
		next = now + 1_000 // every listed job is due: there may be more
	}
	for _, entry := range schedule {
		if entry.ReadyAtMS > now {
			continue
		}
		r.mu.Lock()
		if len(r.running) >= r.concurrency {
			r.mu.Unlock()
			break
		}
		// One slot stays free for renewals, so first issuance cannot
		// take them all (upstream issue_slots).
		issuing := 0
		for _, kind := range r.running {
			if kind == store.JobIssue {
				issuing++
			}
		}
		if entry.Kind == store.JobIssue && issuing >= r.issueSlots() {
			r.mu.Unlock()
			continue
		}
		if _, dup := r.running[entry.CertificateID]; dup {
			r.mu.Unlock()
			continue
		}
		r.running[entry.CertificateID] = entry.Kind
		r.mu.Unlock()
		job, err := r.store.ClaimJob(ctx, entry.CertificateID, r.owner, nowMS())
		if err != nil {
			r.done(entry.CertificateID)
			return next, err
		}
		if job == nil {
			r.done(entry.CertificateID) // another process took it
			continue
		}
		r.wg.Add(1)
		go func(job *store.Job) {
			defer r.wg.Done()
			if err := r.execute(ctx, job); err != nil {
				slog.Error("certificate job failed to record its result",
					"certificate", job.CertificateID, "err", err)
			}
			r.done(job.CertificateID)
			r.Nudge()
		}(job)
	}
	return next, nil
}

// issueSlots is the first-issuance jobs that may run at once: all but
// one slot, which renewals keep (upstream issue_slots).
func (r *Runner) issueSlots() int {
	if r.concurrency > 1 {
		return r.concurrency - 1
	}
	return r.concurrency
}

func (r *Runner) done(certificateID string) {
	r.mu.Lock()
	delete(r.running, certificateID)
	r.mu.Unlock()
}

// execute is one attempt of a job, and what follows from it (upstream
// Jobs::execute).
func (r *Runner) execute(ctx context.Context, job *store.Job) error {
	now := nowMS()
	if reason := r.permitted(job); reason != "" {
		return r.refuse(ctx, job, reason, now)
	}
	if !r.wanted(ctx, job) {
		return r.abandon(ctx, job, "", now)
	}

	onChallenge := func(challenge acme.Challenge) error {
		// Only first issuance shows the challenge; a renewal keeps
		// showing the current certificate.
		if job.Kind != store.JobIssue || job.TunnelID == "" {
			return nil
		}
		shown, err := r.service.SetChallenge(ctx, job.TunnelID, job.CertificateID, challenge.Token, challenge.Key)
		if err != nil {
			return err
		}
		if !shown {
			return fmt.Errorf("%s", service.PersistFailedMessage)
		}
		return nil
	}
	issued, issueErr := r.issuer.Issue(ctx, job.Identifiers, job.CSR, onChallenge)

	// Recording the outcome happens even when the context was
	// cancelled (an attempt cut off by shutdown still leaves a
	// consistent job row), so it uses a detached context.
	record := context.WithoutCancel(ctx)
	// A server that lost its lease (it could not extend it in time)
	// leaves the results to the one that took the job over.
	if ok, err := r.store.ExtendLease(record, job.CertificateID, r.owner, nowMS()); err != nil || !ok {
		slog.Warn("lost the lease on a certificate job; not recording its result",
			"certificate", job.CertificateID, "err", err)
		return nil
	}
	now = nowMS()
	if issueErr != nil {
		if ctx.Err() != nil {
			// Shutting down: nothing failed, and the lease is released
			// for the next process to resume.
			slog.Info("certificate issuance stopped for shutdown", "certificate", job.CertificateID)
			return nil
		}
		return r.failed(record, job, issueErr, now)
	}
	switch {
	case job.Kind == store.JobServer:
		if r.server != nil {
			if err := r.server.installed(job, issued); err != nil {
				return err
			}
		}
	case job.TunnelID != "":
		swapped, err := r.service.CommitIssued(record, job.TunnelID, job.CertificateID, issued, job.Kind == store.JobRenew)
		if err != nil {
			return err
		}
		if swapped {
			if err := r.service.ScheduleRenewal(record, job.TunnelID); err != nil {
				slog.Error("setting the renewal alarm failed", "tunnel", job.TunnelID, "err", err)
			}
		} else {
			slog.Warn("issued certificate is no longer wanted",
				"tunnel", job.TunnelID, "certificate", job.CertificateID)
		}
	}
	_, err := r.store.FinishJob(record, job.CertificateID, r.owner, "done", "", now)
	return err
}

// failed classifies an attempt's failure and retries, gives up or
// abandons (upstream the Err branch of Jobs::execute).
func (r *Runner) failed(ctx context.Context, job *store.Job, cause error, now int64) error {
	reason := cause.Error()
	// The tunnel was deleted or issued another certificate meanwhile:
	// nobody wants this one.
	if reason == service.PersistFailedMessage || !r.wanted(ctx, job) {
		return r.abandon(ctx, job, reason, now)
	}
	attempts := job.Attempts + 1
	class := acme.Classify(cause)
	at, retry := acme.NextAttempt(class, attempts, r.retryDelayMS, job.CreatedAtMS, now, jitter())
	if retry {
		// The failure cause belongs in the log: the setup progress
		// page and the operator's terminal both read it to tell a DNS
		// mistake from an ACME outage. The first failure is worth the
		// louder level; later retries of the same cause are routine.
		level := slog.LevelInfo
		if attempts == 1 {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "retrying certificate issuance",
			"certificate", job.CertificateID, "attempt", attempts,
			"permanent", class.Permanent, "transient", class.Transient, "in_ms", at-now,
			"err", reason)
		_, err := r.store.RetryJob(ctx, job.CertificateID, r.owner, attempts, at, reason, now)
		return err
	}
	slog.Warn("certificate issuance gave up",
		"certificate", job.CertificateID, "tunnel", job.TunnelID,
		"kind", string(job.Kind), "attempt", attempts, "err", reason)
	if job.Kind != store.JobServer && job.TunnelID != "" {
		if err := r.service.FailOrder(ctx, job.TunnelID, job.CertificateID, job.Kind == store.JobRenew, cause); err != nil {
			return err
		}
	}
	_, err := r.store.FinishJob(ctx, job.CertificateID, r.owner, "failed", reason, now)
	return err
}

// refuse ends a job that asks for names it may not, without ordering
// anything (upstream refuse).
func (r *Runner) refuse(ctx context.Context, job *store.Job, reason string, now int64) error {
	slog.Warn("refused a certificate job for names it may not have",
		"certificate", job.CertificateID, "tunnel", job.TunnelID,
		"kind", string(job.Kind), "identifiers", strings.Join(job.Identifiers, ","), "reason", reason)
	reason = "Certificate request refused: " + reason
	if job.Kind != store.JobServer && job.TunnelID != "" {
		if err := r.service.FailOrder(ctx, job.TunnelID, job.CertificateID, job.Kind == store.JobRenew,
			fmt.Errorf("%s", reason)); err != nil {
			return err
		}
	}
	_, err := r.store.FinishJob(ctx, job.CertificateID, r.owner, "failed", reason, now)
	return err
}

// abandon ends a job nobody wants any more (its tunnel was deleted or
// bound another certificate) without counting it as a failure
// (upstream abandon).
func (r *Runner) abandon(ctx context.Context, job *store.Job, reason string, now int64) error {
	slog.Info("certificate is no longer wanted; abandoning its issuance",
		"certificate", job.CertificateID, "tunnel", job.TunnelID, "kind", string(job.Kind))
	_, err := r.store.FinishJob(ctx, job.CertificateID, r.owner, "abandoned", reason, now)
	return err
}

// permitted checks that the job asks only for names it may: a tunnel's
// own hostname and wildcard, with a CSR for exactly those, or the API
// domain for the server's own certificate. Checked right before every
// order, whatever queued the job (upstream permitted).
func (r *Runner) permitted(job *store.Job) string {
	switch job.Kind {
	case store.JobIssue, store.JobRenew:
		if job.TunnelID == "" {
			return "a tunnel certificate without a tunnel"
		}
		if err := tunnel.CheckTunnelNames(job.TunnelID, r.domain, job.Identifiers); err != nil {
			return err.Error()
		}
		request := tunnel.ParseCSR(job.CSR)
		if request == nil {
			return "the CSR does not parse or verify"
		}
		if err := tunnel.CheckTunnelNames(job.TunnelID, r.domain, request.Identifiers); err != nil {
			return err.Error()
		}
		return ""
	case store.JobServer:
		namesDomain := func(names []string) bool {
			return len(names) == 1 && strings.EqualFold(names[0], r.domain)
		}
		request := tunnel.ParseCSR(job.CSR)
		if request == nil {
			return "the CSR does not parse or verify"
		}
		if !namesDomain(job.Identifiers) || !namesDomain(request.Identifiers) {
			return fmt.Sprintf("a server certificate for %s is not for %s",
				strings.Join(job.Identifiers, ","), r.domain)
		}
		return ""
	default:
		return fmt.Sprintf("unknown job kind %s", job.Kind)
	}
}

// wanted reports whether the job's tunnel still waits for its
// certificate. When that cannot be read, it is assumed to (upstream
// wanted).
func (r *Runner) wanted(ctx context.Context, job *store.Job) bool {
	if job.Kind == store.JobServer || job.TunnelID == "" {
		return true
	}
	wanted, err := r.service.WantsCertificate(ctx, job.TunnelID, job.CertificateID)
	if err != nil {
		slog.Warn("checking whether a certificate is still wanted failed",
			"tunnel", job.TunnelID, "certificate", job.CertificateID, "err", err)
		return true
	}
	return wanted
}

// release gives up this process's job leases, on shutdown (upstream
// release). The Run context is already cancelled by then, so the
// store write uses a detached one.
func (r *Runner) release() {
	r.mu.Lock()
	r.stopped = true
	r.mu.Unlock()
	if err := r.store.ReleaseLeases(context.WithoutCancel(context.Background()), r.owner); err != nil {
		slog.Warn("releasing job leases failed", "err", err)
	}
}

// runReconcile resumes orphaned issuance and requeues transiently
// failed first issuance, at startup and every five minutes (upstream
// run_reconcile).
func (r *Runner) runReconcile(ctx context.Context) {
	defer close(r.reconcileDone)
	r.reconcile(ctx)
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.reconcile(ctx)
		}
	}
}

// reconcile queues a job for every live tunnel stuck in issuance
// without one (insert-if-absent), and requeues failed first-issuance
// jobs once at startup (upstream resume_orphaned_issuance +
// retry_failed_issuance).
func (r *Runner) reconcile(ctx context.Context) {
	records, err := r.service.IssuingTunnels(ctx)
	if err != nil {
		slog.Error("resuming certificate issuance failed", "err", err)
		return
	}
	for _, rec := range records {
		certificateID, kind, csr, identifiers := rec.CertificateID, "issue", rec.CertificateCSR, rec.Identifiers()
		if rec.Renewal != nil {
			certificateID, kind = rec.Renewal.CertificateID, "renew"
		}
		if certificateID == "" || csr == "" {
			continue
		}
		if err := r.queue(ctx, rec.ID, certificateID, kind, identifiers, csr); err != nil {
			slog.Warn("queueing orphaned issuance failed", "tunnel", rec.ID, "err", err)
		}
	}
	// The startup-only requeue: failed first-issuance jobs get one
	// more run as if they were new, so a transient outage that burned
	// their three attempts does not strand tunnels in `failed`
	// forever (upstream retry_failed_issuance at startup).
	r.mu.Lock()
	startup := !r.requeued
	r.requeued = true
	r.mu.Unlock()
	if !startup {
		return
	}
	ids, err := r.store.FailedIssueJobs(ctx)
	if err != nil {
		slog.Warn("looking for failed certificate jobs failed", "err", err)
		return
	}
	for _, id := range ids {
		if ok, err := r.store.RequeueFailedJob(ctx, id, nowMS()); err == nil && ok {
			slog.Info("queued transiently failed certificate issuance again", "certificate", id)
			r.Nudge()
		}
	}
}

func nowMS() int64 { return time.Now().UnixMilli() }

// jitter is a uniform value in [0, 1) for the backoff (upstream
// retry::jitter).
func jitter() float64 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0
	}
	return float64(binary.LittleEndian.Uint32(b[:])) / (float64(^uint32(0)) + 1.0)
}
