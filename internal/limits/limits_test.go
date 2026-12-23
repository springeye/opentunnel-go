// Unit tests for the GCRA rate shape, client keys and the trusted
// proxies, ported from the upstream limits.rs tests.
package limits

import (
	"net"
	"testing"
)

func ip(t *testing.T, value string) net.IP {
	t.Helper()
	parsed := net.ParseIP(value)
	if parsed == nil {
		t.Fatalf("bad ip %q", value)
	}
	return parsed
}

func TestClientKeyAggregatesIPv6By64(t *testing.T) {
	if got := ClientKey(ip(t, "203.0.113.9")); got != "203.0.113.9" {
		t.Errorf("v4 key = %q", got)
	}
	if got := ClientKey(ip(t, "::ffff:203.0.113.9")); got != "203.0.113.9" {
		t.Errorf("v4-mapped key = %q, want the v4 form", got)
	}
	if got := ClientKey(ip(t, "2001:db8:1:2:aaaa:bbbb:cccc:dddd")); got != "2001:db8:1:2::/64" {
		t.Errorf("v6 key = %q", got)
	}
	if ClientKey(ip(t, "2001:db8:1:2::1")) != ClientKey(ip(t, "2001:db8:1:2:ffff::")) {
		t.Error("one /64 must share a key")
	}
	if ClientKey(ip(t, "2001:db8:1:2::1")) == ClientKey(ip(t, "2001:db8:1:3::1")) {
		t.Error("different /64s must not share a key")
	}
}

func TestNewRateSpreadsTheCountOverThePeriod(t *testing.T) {
	rate := NewRate(30, HourMS, 10)
	if rate.IntervalMS != 120_000 || rate.ToleranceMS != 1_080_000 {
		t.Errorf("30/hour burst 10 = %+v", rate)
	}
	if got := NewRate(5, DayMS, 1); got.ToleranceMS != 0 {
		t.Errorf("burst 1 tolerance = %d, want 0", got.ToleranceMS)
	}
	if NewRate(0, DayMS, 5) != nil {
		t.Error("count 0 must disable the limit")
	}
}

func TestBelievesTheClientHeaderOnlyFromTrustedProxies(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.0/8, fd00::/8")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := trusted.Client(ip(t, "10.1.2.3"), "203.0.113.9"); !got.Equal(ip(t, "10.1.2.3")) {
		t.Errorf("untrusted proxy client = %v", got)
	}
	if got := trusted.Client(ip(t, "127.0.0.1"), "203.0.113.9"); !got.Equal(ip(t, "203.0.113.9")) {
		t.Errorf("trusted proxy client = %v", got)
	}
	if got := trusted.Client(ip(t, "fd12::1"), "203.0.113.9"); !got.Equal(ip(t, "203.0.113.9")) {
		t.Errorf("v6 trusted proxy client = %v", got)
	}
	if got := trusted.Client(ip(t, "127.0.0.1"), "203.0.113.9, 10.0.0.1"); !got.Equal(ip(t, "127.0.0.1")) {
		// A header that is not one address is ignored (the upstream
		// parser takes single addresses only).
		t.Errorf("multi-address header client = %v", got)
	}
	// Off trusts none: a spoofed header counts against the sender.
	none, err := ParseTrustedProxies("off")
	if err != nil {
		t.Fatalf("parse off: %v", err)
	}
	if got := none.Client(ip(t, "203.0.113.50"), "198.51.100.1"); !got.Equal(ip(t, "203.0.113.50")) {
		t.Errorf("off client = %v", got)
	}
	// Bad ranges are an error, good ones contain.
	if _, err := ParseTrustedProxies("10.0.0.0/33"); err == nil {
		t.Error("prefix 33 must not parse")
	}
	if _, err := ParseTrustedProxies("nonsense"); err == nil {
		t.Error("garbage must not parse")
	}
	all, err := ParseTrustedProxies("0.0.0.0/0")
	if err != nil {
		t.Fatalf("parse all: %v", err)
	}
	if !all.Contains(ip(t, "1.2.3.4")) {
		t.Error("0.0.0.0/0 must contain everything v4")
	}
	if all.Contains(ip(t, "2001:db8::1")) {
		t.Error("0.0.0.0/0 must not contain v6")
	}
}
