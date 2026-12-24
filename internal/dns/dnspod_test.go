package dns

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// parseForm reads a handler request's form body.
func parseForm(t *testing.T, r *http.Request) url.Values {
	t.Helper()
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	return r.PostForm
}

// okStatus is DNSPod's success status JSON.
const okStatus = `"status":{"code":"1","message":"Action completed successful"}`

// The create path lists candidate zones, finds the right one, creates
// the record, and reports its ID. The zone here is the domain two
// labels up, so the first candidate (the zone one label down) answers
// with a domain error and the second is used.
func TestDNSPodCreateTXT(t *testing.T) {
	var actions []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, "/")
		actions = append(actions, action)
		form := parseForm(t, r)
		if got := form.Get("login_token"); got != "123,key" {
			t.Errorf("login_token = %q, want 123,key", got)
		}
		if got := form.Get("format"); got != "json" {
			t.Errorf("format = %q, want json", got)
		}
		switch action {
		case "Record.List":
			if form.Get("domain") == "tunnel.example.com" {
				// The deepest candidate is not the registered zone.
				fmt.Fprint(w, `{"status":{"code":"6","message":"域名 ID 错误"}}`)
				return
			}
			if form.Get("sub_domain") != "_acme-challenge.tunnel" {
				t.Errorf("sub_domain = %q, want _acme-challenge.tunnel", form.Get("sub_domain"))
			}
			fmt.Fprint(w, `{`+okStatus+`,"records":[{"id":"ns1","name":"@","type":"NS","value":"a.ns.example.com"}]}`)
		case "Record.Create":
			if form.Get("domain") != "example.com" || form.Get("sub_domain") != "_acme-challenge.tunnel" ||
				form.Get("record_type") != "TXT" || form.Get("record_line_id") != "0" ||
				form.Get("value") != "the value" || form.Get("ttl") != "600" {
				t.Errorf("create form = %v", form)
			}
			fmt.Fprint(w, `{`+okStatus+`,"record":{"id":"42","name":"_acme-challenge","status":"enable"}}`)
		default:
			t.Errorf("unexpected action %s", action)
		}
	}))
	defer server.Close()
	provider := NewDNSPod(server.URL, "123", "key")
	record, err := provider.CreateTXT("_acme-challenge.tunnel.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "42" {
		t.Fatalf("record ID = %q, want 42", record.ID)
	}
}

// A record left by an interrupted attempt is returned as is instead
// of created again.
func TestDNSPodCreateTXTIdempotent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "Record.List":
			fmt.Fprint(w, `{`+okStatus+`,"records":[{"id":"77","name":"_acme-challenge","type":"TXT","value":"the value"}]}`)
		default:
			t.Errorf("unexpected action %s", r.URL.Path)
		}
	}))
	defer server.Close()
	provider := NewDNSPod(server.URL, "123", "key")
	record, err := provider.CreateTXT("_acme-challenge.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "77" {
		t.Fatalf("record ID = %q, want 77", record.ID)
	}
}

// An empty listing (status code 10, sent as a JSON number, as a real
// DNSPod response on a fresh domain with no records) counts as "no
// existing record": create proceeds and succeeds.
func TestDNSPodCreateTXTEmptyListCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "Record.List":
			// The code arrives as a JSON number, not a string.
			fmt.Fprint(w, `{"status":{"code":10,"message":"记录列表为空"}}`)
		case "Record.Create":
			if form := parseForm(t, r); form.Get("domain") != "example.com" ||
				form.Get("sub_domain") != "_acme-challenge" {
				t.Errorf("create form = %v", form)
			}
			fmt.Fprint(w, `{`+okStatus+`,"record":{"id":"55","name":"_acme-challenge","status":"enable"}}`)
		default:
			t.Errorf("unexpected action %s", r.URL.Path)
		}
	}))
	defer server.Close()
	provider := NewDNSPod(server.URL, "123", "key")
	record, err := provider.CreateTXT("_acme-challenge.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "55" {
		t.Fatalf("record ID = %q, want 55", record.ID)
	}
}

// An empty-listing look-alike that is not the empty code (an
// unrelated error) still fails the create.
func TestDNSPodCreateTXTListError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "Record.List":
			fmt.Fprint(w, `{"status":{"code":"3","message":"未知错误"}}`)
		default:
			t.Errorf("unexpected action %s", r.URL.Path)
		}
	}))
	defer server.Close()
	provider := NewDNSPod(server.URL, "123", "key")
	if _, err := provider.CreateTXT("_acme-challenge.example.com", "the value"); err == nil {
		t.Fatal("CreateTXT should fail on a non-empty-list Record.List error")
	}
}

// The exists status code (104) counts as created; the record is then
// looked up for its ID.
func TestDNSPodCreateTXTExistsCode(t *testing.T) {
	created := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "Record.List":
			if !created {
				fmt.Fprint(w, `{`+okStatus+`,"records":[]}`)
				return
			}
			fmt.Fprint(w, `{`+okStatus+`,"records":[{"id":"88","name":"_acme-challenge","type":"TXT","value":"the value"}]}`)
		case "Record.Create":
			created = true
			fmt.Fprint(w, `{"status":{"code":"104","message":"记录已存在无需添加"}}`)
		}
	}))
	defer server.Close()
	provider := NewDNSPod(server.URL, "123", "key")
	record, err := provider.CreateTXT("_acme-challenge.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "88" {
		t.Fatalf("record ID = %q, want 88", record.ID)
	}
}

// A server error is retried, and the delete of an absent record
// counts as deleted.
func TestDNSPodDeleteTXT(t *testing.T) {
	attempts := 0
	existing := "99"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "Record.List":
			attempts++
			if attempts == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `oops`)
				return
			}
			if existing == "" {
				fmt.Fprint(w, `{`+okStatus+`,"records":[]}`)
				return
			}
			fmt.Fprint(w, `{`+okStatus+`,"records":[{"id":"99","name":"_acme-challenge","type":"TXT","value":"the value"}]}`)
		case "Record.Remove":
			if parseForm(t, r).Get("record_id") != "99" {
				t.Errorf("record_id = %q, want 99", parseForm(t, r).Get("record_id"))
			}
			existing = ""
			fmt.Fprint(w, `{`+okStatus+`}`)
		default:
			t.Errorf("unexpected action %s", r.URL.Path)
		}
	}))
	defer server.Close()
	provider := NewDNSPod(server.URL, "123", "key")
	if !provider.DeleteTXT(TxtRecord{Name: "_acme-challenge.example.com", Value: "the value"}) {
		t.Fatal("DeleteTXT failed")
	}
	// Already gone: a plain success, without a Remove.
	if !provider.DeleteTXT(TxtRecord{Name: "_acme-challenge.example.com", Value: "the value"}) {
		t.Fatal("DeleteTXT of an absent record should succeed")
	}
}
