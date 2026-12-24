package dns

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fastHuawei builds a provider against a test server.
func fastHuawei(server *httptest.Server) *huawei {
	return NewHuawei(server.URL, "ak", "sk", "Z123").(*huawei)
}

// create lists (nothing there), creates the record set with the
// quoted TXT value, and reports its ID; the signed headers must be
// present.
func TestHuaweiCreateTXT(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" || !strings.HasPrefix(r.Header.Get("Authorization"), "SDK-HMAC-SHA256 ") {
			t.Errorf("missing or bad Authorization header: %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("x-sdk-date") == "" {
			t.Error("missing x-sdk-date")
		}
		body, _ := io.ReadAll(r.Body)
		switch r.Method {
		case "GET":
			if !strings.Contains(r.URL.Path, "/v2/zones/Z123/recordsets") {
				t.Errorf("list path = %q", r.URL.Path)
			}
			io.WriteString(w, `{"recordsets":[{"id":"1","name":"_acme-challenge.example.com.","type":"TXT","records":["another"]}]}`)
		case "POST":
			if !strings.Contains(string(body), `"records":["\"the value\""]`) ||
				!strings.Contains(string(body), `"_acme-challenge.example.com."`) ||
				!strings.Contains(string(body), `"ttl":300`) {
				t.Errorf("create body = %s", body)
			}
			io.WriteString(w, `{"id":"42","name":"_acme-challenge.example.com.","type":"TXT","records":["\"the value\""]}`)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	provider := fastHuawei(server)
	record, err := provider.CreateTXT("_acme-challenge.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "42" {
		t.Fatalf("record ID = %q, want 42", record.ID)
	}
}

// An existing record with the same value is reused; a delete of an
// absent record succeeds without a request; a 404 on delete counts
// as deleted.
func TestHuaweiIdempotency(t *testing.T) {
	deleted := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			io.WriteString(w, `{"recordsets":[{"id":"7","name":"_acme-challenge.example.com.","type":"TXT","records":["\"the value\""]}]}`)
		case "DELETE":
			deleted = true
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error_code":"DNS.1004","error_msg":"Resource not found"}`)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	provider := fastHuawei(server)
	record, err := provider.CreateTXT("_acme-challenge.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "7" {
		t.Fatalf("record ID = %q, want 7", record.ID)
	}
	if !provider.DeleteTXT(record) {
		t.Fatal("DeleteTXT of a 404 record set should succeed")
	}
	if !deleted {
		t.Fatal("the record set should have been deleted")
	}
	// An absent record deletes as success without a request.
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"recordsets":[]}`)
	}))
	defer empty.Close()
	provider = fastHuawei(empty)
	if !provider.DeleteTXT(TxtRecord{Name: "_acme-challenge.example.com", Value: "the value"}) {
		t.Fatal("DeleteTXT of an absent record should succeed")
	}
}

// A server error is retried once the server recovers.
func TestHuaweiRetry(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `oops`)
			return
		}
		io.WriteString(w, `{"recordsets":[]}`)
	}))
	defer server.Close()
	provider := fastHuawei(server)
	if _, err := provider.findTXT("_acme-challenge.example.com", "the value"); err != nil {
		t.Fatalf("findTXT: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2 (one retry)", attempts)
	}
}
