// Package limits ports crates/opentunnel-server/src/limits.rs: limits on
// the work anyone on the Internet can make the server do — tunnels
// created per client address, new certificates per tunnel, and no new
// issuance while too much is queued. Rates are kept in the database
// (the store's rate_limits table), so they hold across restarts.
//
// Rates use GCRA: a key stores the time its budget is next back to
// full ("theoretical arrival time", tat). A request is allowed when
// that is at most `tolerance` ahead of now, and pushes it `interval`
// further, so `burst` requests go through at once and one more every
// `interval` after.
package limits

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/springeye/opentunnel-go/internal/metrics"
	"github.com/springeye/opentunnel-go/internal/store"
)

// Defaults, upstream config.rs.
const (
	CreateRatePerHour    = 30
	CreateRateBurst      = 10
	IssuanceRatePerDay   = 5
	IssuanceRateBurst    = 5
	IssuanceBacklogLimit = 200
	// BacklogRetryMS is what a 503 for a full queue asks clients to
	// wait (upstream BACKLOG_RETRY_MS).
	BacklogRetryMS = 30_000
	// HourMS / DayMS are the periods the rates are spread over.
	HourMS = int64(3_600_000)
	DayMS  = int64(86_400_000)
	// PruneInterval is how often expired rate_limits rows are deleted
	// (a row whose budget is full again in the past is the same as no
	// row; upstream prunes alongside its job runner, every few
	// minutes).
	PruneInterval = 5 * time.Minute
)

// Rate is `count` per `periodMS` on average, `burst` at once (upstream
// limits::Rate). nil (no limit) when count is 0.
type Rate struct {
	IntervalMS  int64
	ToleranceMS int64
}

// NewRate returns nil when count is 0 (the limit is disabled).
func NewRate(count, periodMS int64, burst int64) *Rate {
	if count == 0 {
		return nil
	}
	interval := periodMS / count
	if interval < 1 {
		interval = 1
	}
	tolerance := interval
	if burst > 1 {
		tolerance = interval * (burst - 1)
	} else {
		tolerance = 0
	}
	return &Rate{IntervalMS: interval, ToleranceMS: tolerance}
}

// Verdict is the outcome of taking one request from a budget (upstream
// limits::Verdict).
type Verdict struct {
	Allowed      bool
	RetryAfterMS int64 // only when not allowed
}

// TrustedProxies is the set of proxies whose CF-Connecting-IP header
// names the client (upstream TrustedProxies). This server keeps the
// header trusted only for explicitly configured CIDRs: with
// TRUSTED_PROXY_RANGES unset (or "off") every request counts against
// its TCP peer address, so a forged header is ignored.
type TrustedProxies struct {
	ranges []cidr
}

// ParseTrustedProxies parses the TRUSTED_PROXY_RANGES value: empty or
// "off" trusts none; anything else is a comma-separated CIDR list.
func ParseTrustedProxies(value string) (TrustedProxies, error) {
	var out TrustedProxies
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" || part == "off" {
			continue
		}
		c, err := parseCIDR(part)
		if err != nil {
			return out, fmt.Errorf("TRUSTED_PROXY_RANGES: %w", err)
		}
		out.ranges = append(out.ranges, c)
	}
	return out, nil
}

// Contains reports whether ip is one of the trusted proxies.
func (t TrustedProxies) Contains(ip net.IP) bool {
	for _, c := range t.ranges {
		if c.contains(ip) {
			return true
		}
	}
	return false
}

// Client is the client behind a request from source: the
// CF-Connecting-IP header when source is a trusted proxy and the
// header is one address, otherwise source itself, whatever the
// headers say (upstream TrustedProxies::client).
func (t TrustedProxies) Client(source net.IP, header string) net.IP {
	source = canonicalIP(source)
	if !t.Contains(source) {
		return source
	}
	if parsed := net.ParseIP(strings.TrimSpace(header)); parsed != nil {
		return canonicalIP(parsed)
	}
	return source
}

// canonicalIP turns IPv4-mapped IPv6 addresses into IPv4 (upstream
// limits::canonical), so both count under the same key.
func canonicalIP(ip net.IP) net.IP {
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

// ClientKey is the key a client address is counted under: the address
// for IPv4, its /64 for IPv6 — one subscriber's prefix (upstream
// limits::client_key).
func ClientKey(ip net.IP) string {
	ip = canonicalIP(ip)
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	// Mask the low 64 bits: the /64 network, formatted like upstream
	// ("2001:db8:1:2::/64").
	low := make(net.IP, len(ip))
	copy(low, ip)
	for i := 8; i < len(low); i++ {
		low[i] = 0
	}
	return fmt.Sprintf("%s/64", low.String())
}

// Limits decides the rate verdicts, over the shared rate_limits table.
type Limits struct {
	store        *store.Store
	create       *Rate
	issuance     *Rate
	backlogLimit int64
	proxies      TrustedProxies
}

// New builds the limits from the configuration values (upstream
// Limits::new/from_config).
func New(st *store.Store, proxies TrustedProxies, createPerHour, createBurst, issuancePerDay, issuanceBurst, backlogLimit int64) *Limits {
	return &Limits{
		store:        st,
		create:       NewRate(createPerHour, HourMS, createBurst),
		issuance:     NewRate(issuancePerDay, DayMS, issuanceBurst),
		backlogLimit: backlogLimit,
		proxies:      proxies,
	}
}

// Proxies is the trusted-proxy set, for the HTTP layer's client
// address resolution.
func (l *Limits) Proxies() TrustedProxies { return l.proxies }

// Create takes one tunnel creation from client's budget (key
// "create:<client address>").
func (l *Limits) Create(ctx context.Context, client net.IP) (Verdict, error) {
	return l.take(ctx, l.create, "create:"+ClientKey(client))
}

// Issuance takes one new certificate for tunnel (key "issue:<tunnel>").
// Only binds with a CSR the tunnel does not have take from it: a
// resumed provision and renewals reuse the stored CSR and do not count
// (upstream service.rs, where the check sits on the new-certificate
// path only).
func (l *Limits) Issuance(ctx context.Context, tunnel string) (Verdict, error) {
	return l.take(ctx, l.issuance, "issue:"+tunnel)
}

func (l *Limits) take(ctx context.Context, rate *Rate, key string) (Verdict, error) {
	if rate == nil {
		return Verdict{Allowed: true}, nil
	}
	verdict, err := l.store.TakeRate(ctx, key, time.Now().UnixMilli(), rate.IntervalMS, rate.ToleranceMS)
	if err == nil && !verdict.Allowed {
		metrics.RateLimitedEvents.Add(1)
	}
	return verdict, err
}

// Backlogged reports whether new issuance may add to the queue. Like
// upstream, the queue is the pending rows of the jobs table (M7: the
// count moved from the tunnels.issuing column to the jobs table, so
// the limit matches upstream's ISSUER=acme behavior; under
// ISSUER=local there are no jobs and the limit never trips, since
// the local CA signs synchronously). Issuance goes ahead when the count
// cannot be read, whatever needs the database then fails on its own
// (upstream semantics). 0 disables the limit.
func (l *Limits) Backlogged(ctx context.Context) bool {
	if l.backlogLimit == 0 {
		return false
	}
	pending, err := l.store.PendingJobCount(ctx)
	if err != nil {
		return false
	}
	return pending > l.backlogLimit
}

// BacklogLimit is the configured ISSUANCE_BACKLOG_LIMIT (0 disables),
// for the admin console's jobs page.
func (l *Limits) BacklogLimit() int64 { return l.backlogLimit }

// Start runs the expired-row pruner until ctx ends.
func (l *Limits) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(PruneInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				n, err := l.store.PruneRateLimits(ctx, time.Now().UnixMilli())
				if err != nil {
					slog.Debug("rate limit prune failed", "err", err)
				} else if n > 0 {
					slog.Debug("pruned rate limit rows", "count", n)
				}
			}
		}
	}()
}
