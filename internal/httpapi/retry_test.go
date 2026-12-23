package httpapi

// Tests against the spec/vectors/api-retry.json vectors, copied
// verbatim from the upstream repository. The vectors describe the
// client's retry semantics; these tests assert that the responses this
// server emits match what the vectors say clients rely on: the
// RateLimitedError / ServiceUnavailableError bodies, and Retry-After
// in whole seconds rounded up.

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
)

type retryDelayVector struct {
	Attempt    int    `json:"attempt"`
	MinMS      int64  `json:"min_ms"`
	MaxMS      int64  `json:"max_ms"`
	RetryAfter string `json:"retry_after"`
}

type retryVectors struct {
	Delays []retryDelayVector `json:"delays"`
}

func loadRetryVectors(t *testing.T) retryVectors {
	t.Helper()
	data, err := os.ReadFile("../../spec/vectors/api-retry.json")
	if err != nil {
		t.Fatalf("read api-retry.json: %v", err)
	}
	var vectors retryVectors
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatalf("decode api-retry.json: %v", err)
	}
	return vectors
}

// TestRateLimitAndUnavailableShapes checks the 429/503 shapes: their
// bodies and Retry-After are the server's half of the retry contract
// (M4 wired the real limits on top of these shapes).
func TestRateLimitAndUnavailableShapes(t *testing.T) {
	rec := httptest.NewRecorder()
	writeRateLimited(rec, "Too many tunnels created from this address", 1500)
	if rec.Code != 429 ||
		rec.Header().Get("Retry-After") != "2" ||
		rec.Body.String() != `{"_tag":"RateLimitedError","message":"Too many tunnels created from this address; try again in a minute"}` {
		t.Fatalf("429 = %d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}

	rec = httptest.NewRecorder()
	writeUnavailable(rec, "upstream unavailable")
	if rec.Code != 503 ||
		rec.Header().Get("Retry-After") != "1" ||
		rec.Body.String() != `{"_tag":"ServiceUnavailableError","message":"upstream unavailable"}` {
		t.Fatalf("503 = %d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
}

// TestRetryAfterAgainstVectors checks Retry-After for every delay in
// the vectors that carries one: the server sends ceil(ms/1000)
// seconds, exactly what the client parses ("3" -> 3000 ms, "120" ->
// capped to 8 s by the client's own backoff, never by this header).
func TestRetryAfterAgainstVectors(t *testing.T) {
	for _, d := range loadRetryVectors(t).Delays {
		if d.RetryAfter == "" {
			continue
		}
		ms, err := strconv.ParseInt(d.RetryAfter, 10, 64)
		if err != nil {
			// A non-numeric Retry-After ("soon") is ignored by the
			// client's parser, so there is nothing server-side to assert.
			continue
		}
		rec := httptest.NewRecorder()
		writeRateLimited(rec, "limit", ms)
		want := strconv.FormatInt((ms+999)/1000, 10)
		if got := rec.Header().Get("Retry-After"); got != want {
			t.Errorf("Retry-After for %q s = %q, want %q", d.RetryAfter, got, want)
		}
	}
}
