// The Huawei Cloud DNS provider, endpoint dns.myhuaweicloud.com
// (LIVE-UNTESTED: no real credentials were available to exercise
// it). Requests are signed per Huawei Cloud's API request signing
// mechanism: a canonical request (method, URI, sorted query, sorted
// headers with X-Sdk-Date, SHA-256'd payload) hashed, then
// HMAC-SHA256'd with the secret key, sent as
// "SDK-HMAC-SHA256 Access=…, SignedHeaders=…, Signature=…".
package dns

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Default Huawei Cloud DNS endpoint.
const huaweiDNSAPI = "https://dns.myhuaweicloud.com"

// NewHuawei builds the Huawei Cloud DNS provider. api is the
// endpoint (overridden in tests); ak and sk are the AccessKey pair
// (HUAWEI_ACCESS_KEY / HUAWEI_SECRET_KEY); zoneID is the zone's ID
// (HUAWEI_ZONE_ID).
func NewHuawei(api, ak, sk, zoneID string) Provider {
	return &huawei{api: strings.TrimRight(api, "/"), ak: ak, sk: sk, zoneID: zoneID}
}

type huawei struct {
	api    string
	ak     string
	sk     string
	zoneID string
}

// huaweiRecordSet is one record set in listings and create answers.
type huaweiRecordSet struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Records []string `json:"records"`
}

// huaweiStatusError is an API failure, carrying the HTTP status so
// already-gone 404s can be told apart from real trouble.
type huaweiStatusError struct {
	Status  int
	Detail  string
	Message string
}

func (e *huaweiStatusError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("Huawei DNS failed: %s: %s", e.Message, e.Detail)
	}
	return fmt.Sprintf("Huawei DNS failed: %s", e.Message)
}

// huaweiRecordSetList is one listing page.
type huaweiRecordSetList struct {
	Recordsets []huaweiRecordSet `json:"recordsets"`
}

// huaweiErrorResponse is the API's error object.
type huaweiErrorResponse struct {
	ErrorCode string `json:"error_code"`
	ErrorMsg  string `json:"error_msg"`
}

// huaweiURIEncode is RFC 3986 encoding (space %20, tilde bare).
func huaweiURIEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	return strings.ReplaceAll(encoded, "%7E", "~")
}

// sign computes the Authorization header for the request (the host,
// x-sdk-date, and, with a body, content-type headers are signed).
func (p *huawei) sign(req *http.Request, amzDate string, payload []byte) string {
	headers := map[string]string{
		"host":       req.URL.Host,
		"x-sdk-date": amzDate,
	}
	if payload != nil {
		headers["content-type"] = "application/json"
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders, signedNames strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + strings.TrimSpace(headers[name]) + "\n")
		signedNames.WriteString(name + ";")
	}
	signedHeaders := signedNames.String()
	signedHeaders = signedHeaders[:len(signedHeaders)-1]

	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	keys := make([]string, 0, len(req.URL.Query()))
	for key := range req.URL.Query() {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var query strings.Builder
	for _, key := range keys {
		query.WriteString(huaweiURIEncode(key) + "=" + huaweiURIEncode(req.URL.Query().Get(key)) + "&")
	}
	canonicalQuery := strings.TrimSuffix(query.String(), "&")

	payloadSum := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(payloadSum[:])
	canonicalRequest := strings.Join([]string{
		req.Method, path, canonicalQuery, canonicalHeaders.String(), signedHeaders, payloadHash,
	}, "\n")
	requestSum := sha256.Sum256([]byte(canonicalRequest))
	mac := hmac.New(sha256.New, []byte(p.sk))
	mac.Write(requestSum[:])
	signature := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("SDK-HMAC-SHA256 Access=%s, SignedHeaders=%s, Signature=%s",
		p.ak, signedHeaders, signature)
}

// do sends one signed request, retrying rate limits and server
// errors, and decodes JSON into answer.
func (p *huawei) do(method, path string, query url.Values, body []byte, answer any) error {
	err := retryOnTransient(func() (bool, error) {
		target := p.api + path
		if len(query) > 0 {
			target += "?" + query.Encode()
		}
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, target, reader)
		if err != nil {
			return false, err
		}
		amzDate := time.Now().UTC().Format("20060102T150405Z")
		req.Header.Set("x-sdk-date", amzDate)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", p.sign(req, amzDate, body))
		response, err := apiClient.Do(req)
		if err != nil {
			return true, fmt.Errorf("Huawei DNS %s %s failed: %w", method, path, err)
		}
		raw, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		transient := response.StatusCode == 429 || response.StatusCode >= 500
		if response.StatusCode >= 300 {
			var parsed huaweiErrorResponse
			message := fmt.Sprintf("%s %s failed: HTTP %d", method, path, response.StatusCode)
			if readErr == nil && json.Unmarshal(raw, &parsed) == nil && parsed.ErrorCode != "" {
				return transient, &huaweiStatusError{
					Status:  response.StatusCode,
					Detail:  parsed.ErrorMsg + " (" + parsed.ErrorCode + ")",
					Message: message,
				}
			}
			return transient, &huaweiStatusError{Status: response.StatusCode, Message: message}
		}
		if answer != nil {
			if readErr != nil || json.Unmarshal(raw, answer) != nil {
				if readErr != nil {
					return false, readErr
				}
				return false, fmt.Errorf("Huawei DNS %s %s: invalid response", method, path)
			}
		}
		return false, nil
	})
	return err
}

// findTXT is the Huawei TXT record set for name with value.
func (p *huawei) findTXT(name, value string) (*huaweiRecordSet, error) {
	query := url.Values{"type": {"TXT"}, "name": {strings.TrimSuffix(name, ".") + "."}}
	var listed huaweiRecordSetList
	if err := p.do("GET", "/v2/zones/"+p.zoneID+"/recordsets", query, nil, &listed); err != nil {
		return nil, err
	}
	quoted := `"` + value + `"`
	for i, set := range listed.Recordsets {
		if set.Type != "TXT" || !strings.EqualFold(strings.TrimSuffix(set.Name, "."), strings.TrimSuffix(name, ".")) {
			continue
		}
		for _, record := range set.Records {
			if strings.Trim(record, `"`) == value || record == quoted {
				return &listed.Recordsets[i], nil
			}
		}
	}
	return nil, nil
}

func (p *huawei) CreateTXT(name, value string) (TxtRecord, error) {
	// An interrupted attempt may have left the record; reuse it.
	existing, err := p.findTXT(name, value)
	if err != nil {
		return TxtRecord{}, err
	}
	if existing != nil {
		return TxtRecord{Name: name, Value: value, ID: existing.ID}, nil
	}
	body, _ := json.Marshal(map[string]any{
		"name":    strings.TrimSuffix(name, ".") + ".",
		"type":    "TXT",
		// Huawei Cloud's record set TTL floor for free zones is 300
		// (its documented default); 60 is rejected there.
		"ttl":     300,
		"records": []string{`"` + value + `"`},
	})
	var created huaweiRecordSet
	if err := p.do("POST", "/v2/zones/"+p.zoneID+"/recordsets", nil, body, &created); err != nil {
		return TxtRecord{}, err
	}
	return TxtRecord{Name: name, Value: value, ID: created.ID}, nil
}

func (p *huawei) DeleteTXT(record TxtRecord) bool {
	id := record.ID
	if id == "" {
		existing, err := p.findTXT(record.Name, record.Value)
		if err != nil {
			return false
		}
		if existing == nil {
			return true // nothing to delete counts as deleted
		}
		id = existing.ID
	}
	err := p.do("DELETE", "/v2/zones/"+p.zoneID+"/recordsets/"+id, nil, nil, nil)
	if err == nil {
		return true
	}
	// A record set already gone (another attempt, the sweep) counts
	// as deleted: Huawei answers a plain 404.
	var statusErr *huaweiStatusError
	return errors.As(err, &statusErr) && statusErr.Status == 404
}
