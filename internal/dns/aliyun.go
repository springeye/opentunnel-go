// The Aliyun DNS (Alidns) RPC-API provider, endpoint dns.aliyuncs.com
// (LIVE-UNTESTED: no real credentials were available to exercise it).
// Requests are signed per Aliyun's RPC signature mechanism: a sorted,
// percent-encoded query string HMAC-SHA1'd with the AccessKey secret
// (plus an ampersand) over "GET&%2F&<encoded query>".
package dns

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Default Alidns endpoint and the API version of the DNS actions.
const (
	aliyunDNSAPI     = "https://dns.aliyuncs.com"
	aliyunDNSVersion = "2015-01-09"
)

// NewAliyun builds the Aliyun DNS provider. api is the endpoint
// (overridden in tests); id and secret are the AccessKey pair
// (ALIYUN_ACCESS_KEY_ID / ALIYUN_ACCESS_KEY_SECRET).
func NewAliyun(api, id, secret string) Provider {
	return &aliyun{api: strings.TrimRight(api, "/"), id: id, secret: secret}
}

type aliyun struct {
	api    string
	id     string
	secret string
}

// aliyunAnswer is one RPC response: the success payloads' fields and
// the error object share a flat JSON envelope.
type aliyunAnswer struct {
	Code        string `json:"Code"`
	Message     string `json:"Message"`
	RecordID    string `json:"RecordId"`
	TotalCount  int    `json:"TotalCount"`
	PageRecords *struct {
		Record []aliyunRecord `json:"Record"`
	} `json:"DomainRecords"`
}

type aliyunRecord struct {
	RecordID string `json:"RecordId"`
	RR       string `json:"RR"`
	Type     string `json:"Type"`
	Value    string `json:"Value"`
}

// percentEncode is Aliyun's RPC URL encoding: RFC 3986 unreserved
// characters stay, spaces become %20, asterisks %2A (Go leaves them
// bare), and an encoded tilde is restored.
func percentEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	return strings.ReplaceAll(encoded, "%7E", "~")
}

// sign computes the RPC signature: Base64(HMAC-SHA1(secret+"&",
// "GET&%2F&" + percentEncode(canonicalQuery))).
func aliyunSign(secret string, query url.Values) string {
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var canonical strings.Builder
	for i, key := range keys {
		if i > 0 {
			canonical.WriteString("&")
		}
		canonical.WriteString(percentEncode(key))
		canonical.WriteString("=")
		canonical.WriteString(percentEncode(query.Get(key)))
	}
	stringToSign := "GET&%2F&" + percentEncode(canonical.String())
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// nonce is a UUID-shaped unique value (SignatureNonce).
func nonce() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
}

// get runs one signed RPC action, retrying rate limits and server
// errors. Errors carry the API's Code when the body had one.
func (a *aliyun) get(action string, params url.Values) (aliyunAnswer, error) {
	params.Set("Action", action)
	params.Set("Format", "json")
	params.Set("Version", aliyunDNSVersion)
	params.Set("AccessKeyId", a.id)
	params.Set("SignatureMethod", "HMAC-SHA1")
	params.Set("SignatureVersion", "1.0")
	params.Set("SignatureNonce", nonce())
	params.Set("Timestamp", time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	params.Set("Signature", aliyunSign(a.secret, params))
	var answer aliyunAnswer
	err := retryOnTransient(func() (bool, error) {
		response, err := apiClient.Get(a.api + "/?" + params.Encode())
		if err != nil {
			return true, fmt.Errorf("Aliyun DNS %s failed: %w", action, err)
		}
		raw, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		transient := response.StatusCode == 429 || response.StatusCode >= 500
		if readErr != nil || json.Unmarshal(raw, &answer) != nil {
			if transient {
				return true, fmt.Errorf("Aliyun DNS %s failed: HTTP %d", action, response.StatusCode)
			}
			return false, fmt.Errorf("Aliyun DNS %s failed: HTTP %d: invalid response", action, response.StatusCode)
		}
		if answer.Code != "" {
			if transient || strings.HasPrefix(answer.Code, "Throttling") {
				return true, fmt.Errorf("Aliyun DNS %s failed: %s (%s)", action, answer.Message, answer.Code)
			}
			return false, &aliyunAPIError{Action: action, Code: answer.Code, Message: answer.Message}
		}
		return false, nil
	})
	return answer, err
}

// aliyunAPIError marks an error the API named, so domain-not-exist
// codes can be told apart from transport trouble.
type aliyunAPIError struct {
	Action  string
	Code    string
	Message string
}

func (e *aliyunAPIError) Error() string {
	return fmt.Sprintf("Aliyun DNS %s failed: %s (%s)", e.Action, e.Message, e.Code)
}

// findRecords is the Alidns TXT records under one candidate zone with
// the given RR (sub-domain), paging through the listing.
func (a *aliyun) findRecords(zone, rr string) ([]aliyunRecord, error) {
	var found []aliyunRecord
	for page := 1; ; page++ {
		answer, err := a.get("DescribeDomainRecords", url.Values{
			"DomainName":  {zone},
			"TypeKeyWord": {"TXT"},
			"RRKeyWord":   {rr},
			"PageSize":    {"100"},
			"PageNumber":  {fmt.Sprintf("%d", page)},
		})
		if err != nil {
			return nil, err
		}
		if answer.PageRecords == nil {
			return found, nil
		}
		records := answer.PageRecords.Record
		for _, record := range records {
			if record.Type == "TXT" && record.RR == rr {
				found = append(found, record)
			}
		}
		if len(records) == 0 || len(found) >= answer.TotalCount || page >= 50 {
			return found, nil
		}
	}
}

// locate lists candidate zones for name like the DNSPod provider does
// and returns the record with value in the zone that answered.
func (a *aliyun) locate(name, value string) (recordID, zone, sub string, ok bool, err error) {
	for _, pair := range candidates(name) {
		records, err := a.findRecords(pair[0], pair[1])
		if err != nil {
			var apiErr *aliyunAPIError
			if asAPIError(err, &apiErr) && strings.Contains(apiErr.Code, "NoExist") {
				continue // this candidate is not the hosted zone
			}
			return "", "", "", false, err
		}
		for _, record := range records {
			if strings.Trim(record.Value, `"`) == value {
				return record.RecordID, pair[0], pair[1], true, nil
			}
		}
		return "", pair[0], pair[1], true, nil // zone found, record absent
	}
	return "", "", "", false, fmt.Errorf("Aliyun DNS: no zone found for %s", name)
}

// asAPIError reports whether err is an API-named error.
func asAPIError(err error, dst **aliyunAPIError) bool {
	converted, ok := err.(*aliyunAPIError)
	if ok {
		*dst = converted
	}
	return ok
}

func (a *aliyun) CreateTXT(name, value string) (TxtRecord, error) {
	id, zone, sub, _, err := a.locate(name, value)
	if err != nil {
		return TxtRecord{}, err
	}
	if id != "" {
		return TxtRecord{Name: name, Value: value, ID: id}, nil
	}
	answer, err := a.get("AddDomainRecord", url.Values{
		"DomainName": {zone},
		"RR":         {sub},
		"Type":       {"TXT"},
		"Value":      {value},
		// Aliyun's free plan rejects TTLs below 600; 600 is its
		// documented default and a safe floor for every plan.
		"TTL":        {"600"},
	})
	if err != nil {
		return TxtRecord{}, err
	}
	return TxtRecord{Name: name, Value: value, ID: answer.RecordID}, nil
}

func (a *aliyun) DeleteTXT(record TxtRecord) bool {
	id := record.ID
	if id == "" {
		found, _, _, ok, err := a.locate(record.Name, record.Value)
		if err != nil || !ok {
			return err == nil // nothing there counts as deleted
		}
		if found == "" {
			return true
		}
		id = found
	}
	_, err := a.get("DeleteDomainRecord", url.Values{"RecordId": {id}})
	if err == nil {
		return true
	}
	var apiErr *aliyunAPIError
	if asAPIError(err, &apiErr) && strings.Contains(apiErr.Code, "NotExists") {
		return true // gone already counts as deleted
	}
	return false
}
