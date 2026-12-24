package dns

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// percentEncode follows the RPC rules: space %20, asterisk %2A,
// tilde bare, everything reserved percent-encoded.
func TestAliyunPercentEncode(t *testing.T) {
	cases := map[string]string{
		"a b":                  "a%20b",
		"a*b":                  "a%2Ab",
		"a~b":                  "a~b",
		"a&b=c":                "a%26b%3Dc",
		"_acme-ch":             "_acme-ch",
		"2016-01-01T12:00:00Z": "2016-01-01T12%3A00%3A00Z",
	}
	for input, want := range cases {
		if got := percentEncode(input); got != want {
			t.Errorf("percentEncode(%q) = %q, want %q", input, got, want)
		}
	}
}

// The signature is Base64(HMAC-SHA1(secret+"&", "GET&%2F&" +
// percentEncode(sorted canonical query))), re-derived in the test.
func TestAliyunSign(t *testing.T) {
	query := newTestQuery()
	query.Set("b", "value b")
	query.Set("a", "a*b")
	got := aliyunSign("secret", query)
	// Independently rebuild the expected string.
	canonical := "a=a%2Ab&b=value%20b"
	stringToSign := "GET&%2F&" + percentEncode(canonical)
	mac := hmac.New(sha1.New, []byte("secret&"))
	mac.Write([]byte(stringToSign))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
}

// create locates the zone (the first candidate fails with a
// not-exist code, the second answers), then adds the record.
func TestAliyunCreateTXT(t *testing.T) {
	var actions []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		action := r.Form.Get("Action")
		actions = append(actions, action)
		if r.Form.Get("Signature") == "" || r.Form.Get("SignatureNonce") == "" || r.Form.Get("Timestamp") == "" {
			t.Errorf("%s missing common signature parameters: %v", action, r.Form)
		}
		switch action {
		case "DescribeDomainRecords":
			if r.Form.Get("DomainName") == "tunnel.example.com" {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"Code":"InvalidDomainName.NoExist","Message":"The domain does not exist."}`)
				return
			}
			fmt.Fprint(w, `{"TotalCount":1,"DomainRecords":{"Record":[`+
				`{"RecordId":"1","RR":"_acme-challenge.tunnel","Type":"TXT","Value":"another"}]}}`)
		case "AddDomainRecord":
			if r.Form.Get("DomainName") != "example.com" || r.Form.Get("RR") != "_acme-challenge.tunnel" ||
				r.Form.Get("Type") != "TXT" || r.Form.Get("Value") != "the value" ||
				r.Form.Get("TTL") != "600" {
				t.Errorf("add form = %v", r.Form)
			}
			fmt.Fprint(w, `{"RecordId":"42","RequestId":"r"}`)
		default:
			t.Errorf("unexpected action %s", action)
		}
	}))
	defer server.Close()
	provider := NewAliyun(server.URL, "keyid", "secret")
	record, err := provider.CreateTXT("_acme-challenge.tunnel.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "42" {
		t.Fatalf("record ID = %q, want 42", record.ID)
	}
}

// An existing record is returned as is, without an add.
func TestAliyunCreateTXTIdempotent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("Action") {
		case "DescribeDomainRecords":
			fmt.Fprint(w, `{"TotalCount":1,"DomainRecords":{"Record":[{"RecordId":"7","RR":"_acme-challenge","Type":"TXT","Value":"the value"}]}}`)
		default:
			t.Errorf("unexpected action %s", r.Form.Get("Action"))
		}
	}))
	defer server.Close()
	provider := NewAliyun(server.URL, "keyid", "secret")
	record, err := provider.CreateTXT("_acme-challenge.example.com", "the value")
	if err != nil {
		t.Fatalf("CreateTXT: %v", err)
	}
	if record.ID != "7" {
		t.Fatalf("record ID = %q, want 7", record.ID)
	}
}

// A server error is retried; deleting an absent record counts as
// deleted; deleting a gone-already record reports success.
func TestAliyunDeleteTXT(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("Action") {
		case "DescribeDomainRecords":
			attempts++
			if attempts == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `oops`)
				return
			}
			fmt.Fprint(w, `{"TotalCount":1,"DomainRecords":{"Record":[{"RecordId":"9","RR":"_acme-challenge","Type":"TXT","Value":"the value"}]}}`)
		case "DeleteDomainRecord":
			fmt.Fprint(w, `{"RecordId":"9","RequestId":"r"}`)
		default:
			t.Errorf("unexpected action %s", r.Form.Get("Action"))
		}
	}))
	defer server.Close()
	provider := NewAliyun(server.URL, "keyid", "secret")
	if !provider.DeleteTXT(TxtRecord{Name: "_acme-challenge.example.com", Value: "the value"}) {
		t.Fatal("DeleteTXT failed")
	}
	if attempts != 2 {
		t.Fatalf("listing attempts = %d, want 2 (one retry)", attempts)
	}
	// A record with an ID that is already gone reports success.
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"Code":"InvalidRecordId.NotExists","Message":"The record does not exist."}`)
	}))
	defer gone.Close()
	provider = NewAliyun(gone.URL, "keyid", "secret")
	if !provider.DeleteTXT(TxtRecord{Name: "_acme-challenge.example.com", Value: "the value", ID: "9"}) {
		t.Fatal("DeleteTXT of a gone record should succeed")
	}
}

// newTestQuery is a fresh query for signature tests.
func newTestQuery() url.Values { return url.Values{} }
