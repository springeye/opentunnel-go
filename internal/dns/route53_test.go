package dns

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fastRoute53 builds a provider against a test server whose INSYNC
// polling runs at test speed.
func fastRoute53(server *httptest.Server) *route53 {
	provider := NewRoute53(server.URL, "keyid", "secret", "", "Z123").(*route53)
	provider.syncInterval = time.Millisecond
	return provider
}

// bodyOf reads a handler request's body for checks.
func bodyOf(r *http.Request) string {
	body, _ := io.ReadAll(r.Body)
	return string(body)
}

// parseListName pulls the name query parameter out of a list request.
func parseListName(t *testing.T, r *http.Request) string {
	t.Helper()
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	return r.Form.Get("name")
}

// create lists (nothing there), UPSERTs, and waits for INSYNC; the
// SigV4 headers must be present and the change XML must carry the
// quoted TXT value.
func TestRoute53CreateTXT(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		if r.Header.Get("Authorization") == "" || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
			t.Errorf("missing or bad Authorization header: %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("x-amz-date") == "" {
			t.Error("missing x-amz-date")
		}
		switch r.Method {
		case "GET":
			if strings.Contains(r.URL.Path, "/change/") {
				io.WriteString(w, `<GetChangeResponse><ChangeInfo><Id>/change/C1</Id><Status>INSYNC</Status></ChangeInfo></GetChangeResponse>`)
				return
			}
			if !strings.Contains(r.URL.Path, "/rrset") || !strings.Contains(r.URL.Path, "Z123") {
				t.Errorf("list path = %q", r.URL.Path)
			}
			if parseListName(t, r) != "_acme-challenge.tunnel.example.com" {
				t.Errorf("list name = %q", r.Form.Get("name"))
			}
			io.WriteString(w, `<ListResourceRecordSetsResponse><ResourceRecordSets></ResourceRecordSets></ListResourceRecordSetsResponse>`)
		case "POST":
			if !strings.Contains(string(body), "<Action>UPSERT</Action>") ||
				!strings.Contains(string(body), `&#34;the value&#34;`) ||
				!strings.Contains(string(body), "_acme-challenge.tunnel.example.com") {
				t.Errorf("change batch = %s", body)
			}
			io.WriteString(w, `<ChangeResourceRecordSetsResponse><ChangeInfo><Id>/change/C1</Id><Status>PENDING</Status><SubmittedAt>2026-01-01T00:00:00Z</SubmittedAt></ChangeInfo></ChangeResourceRecordSetsResponse>`)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	provider := fastRoute53(server)
	record, err := provider.CreateTXT("_acme-challenge.tunnel.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.Name != "_acme-challenge.tunnel.example.com" || record.Value != "the value" {
		t.Fatalf("record = %+v", record)
	}
	if len(bodies) < 2 {
		t.Fatalf("requests = %d", len(bodies))
	}
}

// A record already present with the same value is reused; the delete
// of an absent record succeeds without a change.
func TestRoute53Idempotency(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		switch r.Method {
		case "GET":
			if r.URL.Path == "/2013-04-01/change/C1" {
				io.WriteString(w, `<GetChangeResponse><ChangeInfo><Id>/change/C1</Id><Status>INSYNC</Status></ChangeInfo></GetChangeResponse>`)
				return
			}
			io.WriteString(w, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet>`+
				`<Name>_acme-challenge.example.com.</Name><Type>TXT</Type><TTL>60</TTL>`+
				`<ResourceRecords><ResourceRecord><Value>"the value"</Value></ResourceRecord></ResourceRecords>`+
				`</ResourceRecordSet></ResourceRecordSets></ListResourceRecordSetsResponse>`)
		case "POST":
			if !strings.Contains(string(bodyOf(r)), "<Action>DELETE</Action>") {
				t.Errorf("delete batch = %s", bodyOf(r))
			}
			io.WriteString(w, `<ChangeResourceRecordSetsResponse><ChangeInfo><Id>/change/C1</Id><Status>PENDING</Status></ChangeInfo></ChangeResourceRecordSetsResponse>`)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	provider := fastRoute53(server)
	record, err := provider.CreateTXT("_acme-challenge.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.Value != "the value" {
		t.Fatalf("record = %+v", record)
	}
	if !provider.DeleteTXT(TxtRecord{Name: "_acme-challenge.example.com", Value: "the value"}) {
		t.Fatal("DeleteTXT should wait for INSYNC and succeed")
	}
}

// Delete of an absent record and a gone-already record both succeed.
func TestRoute53DeleteTXTAbsent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, `<ListResourceRecordSetsResponse><ResourceRecordSets></ResourceRecordSets></ListResourceRecordSetsResponse>`)
	}))
	defer server.Close()
	provider := fastRoute53(server)
	if !provider.DeleteTXT(TxtRecord{Name: "_acme-challenge.example.com", Value: "the value"}) {
		t.Fatal("DeleteTXT of an absent record should succeed")
	}
}
