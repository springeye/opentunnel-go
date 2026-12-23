// ACME error types, classified for retries (upstream acme.rs
// Problem/Transient and retry.rs).
package acme

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Problem is an ACME error response (RFC 8555 section 6.7).
type Problem struct {
	Status     int
	Kind       string
	RetryAfter *time.Duration
	Message    string
}

func (e *Problem) Error() string { return e.Message }

// Transient is a failure expected to clear up by itself: a missing
// nonce, an authorization still pending, a struggling proxy.
type Transient struct {
	Message    string
	RetryAfter *time.Duration
}

func (e *Transient) Error() string { return e.Message }

// PermanentError wraps a message for a failure no retry fixes (a bad
// CSR, missing configuration, an unparseable account key).
type PermanentError string

func (e PermanentError) Error() string { return string(e) }

// Class says whether a failed attempt is worth repeating, and when.
type Class struct {
	// Permanent: will fail the same way again; never retried.
	Permanent bool
	// Transient: likely to succeed later; After is the server's
	// Retry-After.
	Transient bool
	After     *time.Duration
}

// permanentProblems lists ACME problem types no retry fixes (upstream
// retry.rs PERMANENT_PROBLEMS).
var permanentProblems = map[string]bool{
	"rejectedIdentifier":       true,
	"unsupportedIdentifier":    true,
	"badCSR":                   true,
	"caa":                      true,
	"badSignatureAlgorithm":    true,
	"badPublicKey":             true,
	"externalAccountRequired":  true,
	"accountDoesNotExist":      true,
	"invalidContact":           true,
	"unsupportedContact":       true,
	"malformed":                true,
}

var transientProblems = map[string]bool{
	"badNonce":       true,
	"rateLimited":    true,
	"serverInternal": true,
}

// Classify an error: typed causes first, then the status of a
// Problem-shaped message, then the message text (upstream
// retry.rs classify / classify_reason).
func Classify(err error) Class {
	for cause := err; cause != nil; cause = causeUnwrap(cause) {
		switch typed := cause.(type) {
		case *Transient:
			return Class{Transient: true, After: typed.RetryAfter}
		case *Problem:
			return classifyProblem(typed)
		case PermanentError:
			return Class{Permanent: true}
		case *url.Error:
			// Network-level failures (timeouts, resets, refused
			// connections) are transient.
			return Class{Transient: true}
		}
	}
	return classifyReason(err.Error())
}

func causeUnwrap(err error) error {
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return u.Unwrap()
	case interface{ Unwrap() []error }:
		if errs := u.Unwrap(); len(errs) > 0 {
			return errs[0]
		}
	}
	return nil
}

func classifyProblem(p *Problem) Class {
	kind := p.Kind
	if i := strings.LastIndex(kind, ":"); i >= 0 {
		kind = kind[i+1:]
	}
	if permanentProblems[kind] {
		return Class{Permanent: true}
	}
	if transientProblems[kind] {
		return Class{Transient: true, After: p.RetryAfter}
	}
	return classifyStatus(p.Status, p.RetryAfter)
}

func classifyStatus(status int, after *time.Duration) Class {
	switch {
	case status == 429 || status >= 500:
		return Class{Transient: true, After: after}
	case status == 408:
		return Class{Transient: true}
	default:
		return Class{}
	}
}

// classifyReason classifies a recorded failure reason string (upstream
// retry.rs classify_reason): failures recorded before typed errors
// existed, and message-only matches.
func classifyReason(reason string) Class {
	permanent := []string{
		" are required",
		"is not a P-256 private JWK",
		"is not base64url",
		"CSR is not PEM",
		"did not offer dns-01",
		"a certificate for another key",
		"Certificate request refused",
	}
	transient := []string{
		"returned no nonce",
		"ACME request to",
		"operation timed out",
		"connection reset",
		"connection refused",
		"authorization ended in pending",
		"could not be read",
		"fetching the ACME directory",
		"An identical record already exists",
	}
	for _, needle := range permanent {
		if strings.Contains(reason, needle) {
			return Class{Permanent: true}
		}
	}
	for problem := range permanentProblems {
		if strings.Contains(reason, "acme:error:"+problem) {
			return Class{Permanent: true}
		}
	}
	for problem := range transientProblems {
		if strings.Contains(reason, "acme:error:"+problem) {
			return Class{Transient: true}
		}
	}
	for _, needle := range transient {
		if strings.Contains(reason, needle) {
			return Class{Transient: true}
		}
	}
	// "... | HTTP 502 | ..." from an ACME request.
	if i := strings.Index(reason, "| HTTP "); i >= 0 {
		var status int
		if _, err := fmt.Sscanf(reason[i+7:], "%d", &status); err == nil {
			return classifyStatus(status, nil)
		}
	}
	return Class{}
}

// Retry constants (upstream retry.rs).
const (
	// RetryWindow: transient failures are retried until this long
	// after the job was queued (a day).
	RetryWindowMS int64 = 24 * 60 * 60 * 1000
	// MaxDelayMS: the longest wait between two attempts (an hour).
	MaxDelayMS int64 = 60 * 60 * 1000
	// Attempts per job for failures not known to be transient
	// (upstream jobs.rs ATTEMPTS).
	Attempts = 3
)

// Backoff is the wait before an attempt: base doubled per failed
// attempt, capped at an hour, with "equal jitter" (between half and
// all of it) so orders failed together do not come back together
// (upstream retry.rs backoff).
func Backoff(baseMS int64, attempts int, jitter float64) int64 {
	exp := attempts - 1
	if exp < 0 {
		exp = 0
	}
	if exp > 32 {
		exp = 32
	}
	delay := baseMS << uint(exp)
	if delay <= 0 || delay > MaxDelayMS {
		delay = MaxDelayMS
	}
	half := delay / 2
	if jitter < 0 {
		jitter = 0
	}
	if jitter > 1 {
		jitter = 1
	}
	return half + int64(float64(half)*jitter)
}

// NextAttempt is when to run a failed job again, or ok=false to give
// up. attempts counts the failed attempts so far (including this
// one), queuedAtMS is when the job was queued (upstream retry.rs
// next_attempt).
func NextAttempt(class Class, attempts int, baseMS, queuedAtMS, nowMS int64, jitter float64) (int64, bool) {
	switch {
	case class.Permanent:
		return 0, false
	case class.Transient:
		delay := Backoff(baseMS, attempts, jitter)
		if class.After != nil {
			after := class.After.Milliseconds()
			if after > MaxDelayMS {
				after = MaxDelayMS
			}
			if after > delay {
				delay = after
			}
		}
		at := nowMS + delay
		if at > queuedAtMS+RetryWindowMS {
			return 0, false
		}
		return at, true
	default: // unknown
		if attempts >= Attempts {
			return 0, false
		}
		return nowMS + Backoff(baseMS, attempts, jitter), true
	}
}
