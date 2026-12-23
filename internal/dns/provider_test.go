package dns

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// The exec hook gets create|delete name value and its failures carry
// the status and stderr (upstream dns.rs exec hook tests).
func TestExecHookGetsActionNameAndValue(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	hook := filepath.Join(dir, "hook")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	provider := NewExec(hook)
	record, err := provider.CreateTXT("_acme-challenge.abc.example.com", "a value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if !provider.DeleteTXT(record) {
		t.Fatal("DeleteTXT failed")
	}
	contents, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "create _acme-challenge.abc.example.com a value\ndelete _acme-challenge.abc.example.com a value\n"
	if string(contents) != want {
		t.Fatalf("hook log = %q, want %q", contents, want)
	}
}

func TestExecHookFailureHasStatusAndStderr(t *testing.T) {
	dir := t.TempDir()
	hook := filepath.Join(dir, "hook")
	script := "#!/bin/sh\necho starting\necho 'no such zone' >&2\nexit 3\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	provider := NewExec(hook)
	if _, err := provider.CreateTXT("_acme-challenge.abc.example.com", "value"); err == nil {
		t.Fatal("CreateTXT should fail")
	} else if !contains(err.Error(), "exit status 3") || !contains(err.Error(), "no such zone") {
		t.Fatalf("error = %v, want the exit status and stderr", err)
	}
	record := TxtRecord{Name: "_acme-challenge.abc.example.com", Value: "value"}
	if provider.DeleteTXT(record) {
		t.Fatal("DeleteTXT should report failure")
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}

// findTXT must page through the Cloudflare listing (the API returns 20
// records per page by default) and unquote TXT content when matching.
func TestCloudflareFindTXTFollowsPages(t *testing.T) {
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q, want 100", r.URL.Query().Get("per_page"))
		}
		requested = append(requested, r.URL.Query().Get("page"))
		switch r.URL.Query().Get("page") {
		case "1":
			fmt.Fprint(w, `{"success":true,"result":[{"id":"a","name":"_acme-challenge.x.example.com","content":"another value"}],"result_info":{"page":1,"total_pages":2}}`)
		case "2":
			// Cloudflare may quote TXT content.
			fmt.Fprint(w, `{"success":true,"result":[{"id":"b","name":"_acme-challenge.x.example.com","content":"\"the value\""}],"result_info":{"page":2,"total_pages":2}}`)
		default:
			t.Errorf("unexpected page request %q", r.URL.Query().Get("page"))
		}
	}))
	defer server.Close()
	provider := NewCloudflare(server.URL, "zone", "token").(*cloudflare)
	id, err := provider.findTXT("_acme-challenge.x.example.com", "the value")
	if err != nil {
		t.Fatalf("findTXT: %v", err)
	}
	if id != "b" {
		t.Fatalf("findTXT = %q, want b from the second page", id)
	}
	if len(requested) != 2 {
		t.Fatalf("requested pages = %v, want [1 2]", requested)
	}
}

// A record absent from a single page must not loop forever.
func TestCloudflareFindTXTMissingStopsAfterOnePage(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		fmt.Fprint(w, `{"success":true,"result":[{"id":"a","name":"_acme-challenge.x.example.com","content":"another value"}],"result_info":{"page":1,"total_pages":1}}`)
	}))
	defer server.Close()
	provider := NewCloudflare(server.URL, "zone", "token").(*cloudflare)
	id, err := provider.findTXT("_acme-challenge.x.example.com", "the value")
	if err != nil {
		t.Fatalf("findTXT: %v", err)
	}
	if id != "" {
		t.Fatalf("findTXT = %q, want empty", id)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
}

func TestNewProviderValidation(t *testing.T) {
	if _, err := NewProvider("cloudflare", "", "", Credentials{}); err == nil {
		t.Fatal("cloudflare without credentials should fail")
	}
	if _, err := NewProvider("dnspod", "", "", Credentials{}); err == nil {
		t.Fatal("dnspod without credentials should fail")
	}
	if _, err := NewProvider("aliyun", "", "", Credentials{}); err == nil {
		t.Fatal("aliyun without credentials should fail")
	}
	if _, err := NewProvider("route53", "", "", Credentials{}); err == nil {
		t.Fatal("route53 without credentials should fail")
	}
	if _, err := NewProvider("huawei", "", "", Credentials{}); err == nil {
		t.Fatal("huawei without credentials should fail")
	}
	if _, err := NewProvider("exec", "", "", Credentials{}); err == nil {
		t.Fatal("exec without a hook should fail")
	}
	if _, err := NewProvider("challtestsrv", "", "", Credentials{}); err == nil {
		t.Fatal("challtestsrv without a URL should fail")
	}
	if _, err := NewProvider("wat", "", "", Credentials{}); err == nil {
		t.Fatal("an unknown provider should fail")
	}
}
