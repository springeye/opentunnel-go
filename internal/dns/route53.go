// The AWS Route 53 provider (LIVE-UNTESTED: no real credentials were
// available to exercise it). ChangeResourceRecordSets with UPSERT and
// DELETE change batches, each change awaited through GetChange until
// its status is INSYNC. Requests are signed with AWS Signature
// Version 4 (service route53, global endpoint, us-east-1).
package dns

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Default Route 53 endpoint and signing scope.
const (
	route53API     = "https://route53.amazonaws.com"
	route53Region  = "us-east-1"
	route53Service = "route53"
)

// How long GetChange is polled for INSYNC (changes generally
// propagate within 60 seconds) and how often.
const (
	route53SyncDeadline = 60 * time.Second
	route53SyncInterval = 2 * time.Second
)

// NewRoute53 builds the Route 53 provider. api is the endpoint
// (overridden in tests); id, secret and token are the AccessKey pair
// with its optional session token (AWS_ACCESS_KEY_ID,
// AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN); zoneID is the hosted
// zone's ID (AWS_ROUTE53_HOSTED_ZONE_ID).
func NewRoute53(api, id, secret, token, zoneID string) Provider {
	return &route53{
		api: strings.TrimRight(api, "/"), id: id, secret: secret,
		token: token, zoneID: zoneID, syncInterval: route53SyncInterval,
	}
}

type route53 struct {
	api          string
	id           string
	secret       string
	token        string
	zoneID       string
	syncInterval time.Duration
}

// rrset is one resource record set in listings and change batches.
type rrset struct {
	Name    string `xml:"Name"`
	Type    string `xml:"Type"`
	TTL     int    `xml:"TTL"`
	Records []struct {
		Value string `xml:"Value"`
	} `xml:"ResourceRecords>ResourceRecord"`
}

type route53ListResponse struct {
	Sets []rrset `xml:"ResourceRecordSets>ResourceRecordSet"`
}

type route53ChangeResponse struct {
	ChangeInfo struct {
		ID     string `xml:"Id"`
		Status string `xml:"Status"`
	} `xml:"ChangeInfo"`
}

type route53ErrorResponse struct {
	Error struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	} `xml:"Error"`
}

// route53APIError marks an error the API named.
type route53APIError struct {
	Code    string
	Message string
}

func (e *route53APIError) Error() string {
	return fmt.Sprintf("Route 53 failed: %s (%s)", e.Message, e.Code)
}

// sign computes the AWS Signature Version 4 authorization header for
// a request (host and x-amz-date headers, optionally the session
// token, payload hash of the body).
func (p *route53) sign(req *http.Request, body []byte, amzDate string) string {
	dateStamp := amzDate[:8]
	amzHash := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}

	host := req.URL.Host
	signed := []string{"host", "x-amz-date"}
	canonicalHeaders := "host:" + host + "\n" + "x-amz-date:" + amzDate + "\n"
	if p.token != "" {
		signed = append(signed, "x-amz-security-token")
		canonicalHeaders += "x-amz-security-token:" + p.token + "\n"
	}
	sort.Strings(signed)
	signedHeaders := strings.Join(signed, ";")

	payloadHash := amzHash(body)
	path := canonicalURIEscape(req.URL.EscapedPath())
	query := canonicalURIEscapeQuery(req.URL.RawQuery)

	canonicalRequest := strings.Join([]string{
		req.Method, path, query, canonicalHeaders, signedHeaders, payloadHash,
	}, "\n")
	scope := dateStamp + "/" + route53Region + "/" + route53Service + "/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256", amzDate, scope, amzHash([]byte(canonicalRequest)),
	}, "\n")

	hmacSHA256 := func(key, data []byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write(data)
		return mac.Sum(nil)
	}
	key := hmacSHA256([]byte("AWS4"+p.secret), []byte(dateStamp))
	key = hmacSHA256(key, []byte(route53Region))
	key = hmacSHA256(key, []byte(route53Service))
	key = hmacSHA256(key, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256(key, []byte(stringToSign)))

	return fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		p.id, scope, signedHeaders, signature)
}

// canonicalURIEscape URI-encodes the path the way SigV4 requires:
// every segment encoded, slashes kept.
func canonicalURIEscape(path string) string {
	if path == "" {
		path = "/"
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = url.QueryEscape(segment)
	}
	return strings.Join(segments, "/")
}

// canonicalURIEscapeQuery canonicalizes the raw query for signing:
// sorted key=value pairs, RFC 3986 encoded.
func canonicalURIEscapeQuery(rawQuery string) string {
	pairs, err := url.ParseQuery(rawQuery)
	if err != nil {
		return rawQuery
	}
	keys := make([]string, 0, len(pairs))
	for key := range pairs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var canonical []string
	for _, key := range keys {
		for _, value := range pairs[key] {
			canonical = append(canonical, awsURIEncode(key)+"="+awsURIEncode(value))
		}
	}
	return strings.Join(canonical, "&")
}

// awsURIEncode is AWS's strict RFC 3986 encoding.
func awsURIEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	return strings.ReplaceAll(encoded, "%7E", "~")
}

// do sends one signed request, retrying rate limits and server
// errors, and decodes XML into answer.
func (p *route53) do(method, path string, query url.Values, body []byte, answer any) error {
	err := retryOnTransient(func() (bool, error) {
		target := p.api + path
		if len(query) > 0 {
			target += "?" + query.Encode()
		}
		req, err := http.NewRequest(method, target, bytes.NewReader(body))
		if err != nil {
			return false, err
		}
		amzDate := time.Now().UTC().Format("20060102T150405Z")
		req.Header.Set("x-amz-date", amzDate)
		if p.token != "" {
			req.Header.Set("x-amz-security-token", p.token)
		}
		req.Header.Set("Authorization", p.sign(req, body, amzDate))
		if body != nil {
			req.Header.Set("Content-Type", "application/xml")
		}
		response, err := apiClient.Do(req)
		if err != nil {
			return true, fmt.Errorf("Route 53 %s %s failed: %w", method, path, err)
		}
		raw, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		transient := response.StatusCode == 429 || response.StatusCode >= 500
		if response.StatusCode >= 300 {
			var parsed route53ErrorResponse
			message := fmt.Sprintf("HTTP %d", response.StatusCode)
			if readErr == nil && xml.Unmarshal(raw, &parsed) == nil && parsed.Error.Code != "" {
				if transient || parsed.Error.Code == "ThrottlingException" ||
					parsed.Error.Code == "PriorRequestNotComplete" {
					return true, &route53APIError{Code: parsed.Error.Code, Message: parsed.Error.Message}
				}
				return false, &route53APIError{Code: parsed.Error.Code, Message: parsed.Error.Message}
			}
			if transient {
				return true, errors.New("Route 53 " + method + " " + path + " failed: " + message)
			}
			return false, errors.New("Route 53 " + method + " " + path + " failed: " + message)
		}
		if answer != nil {
			if readErr != nil || xml.Unmarshal(raw, answer) != nil {
				if readErr != nil {
					return false, readErr
				}
				return false, fmt.Errorf("Route 53 %s %s: invalid response", method, path)
			}
		}
		return false, nil
	})
	return err
}

// changeXML is a change batch with a single UPSERT or DELETE of one
// TXT record set. Route 53 expects TXT values in quotes.
func changeXML(action, name, value string) []byte {
	var quoted strings.Builder
	xml.EscapeText(&quoted, []byte(`"`+value+`"`))
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<ChangeResourceRecordSetsRequest xmlns="https://route53.amazonaws.com/doc/2013-04-01/">
  <ChangeBatch>
    <Changes>
      <Change>
        <Action>` + action + `</Action>
        <ResourceRecordSet>
          <Name>` + name + `</Name>
          <Type>TXT</Type>
          <TTL>60</TTL>
          <ResourceRecords>
            <ResourceRecord>
              <Value>` + quoted.String() + `</Value>
            </ResourceRecord>
          </ResourceRecords>
        </ResourceRecordSet>
      </Change>
    </Changes>
  </ChangeBatch>
</ChangeResourceRecordSetsRequest>`)
}

// findTXT is the Route 53 TXT record for name with value, from the
// hosted zone's listing.
func (p *route53) findTXT(name, value string) (*rrset, error) {
	query := url.Values{
		"name":     {name},
		"type":     {"TXT"},
		"maxitems": {"100"},
	}
	var listed route53ListResponse
	if err := p.do("GET", "/2013-04-01/hostedzone/"+p.zoneID+"/rrset", query, nil, &listed); err != nil {
		return nil, err
	}
	for i, set := range listed.Sets {
		if set.Type != "TXT" || !strings.EqualFold(strings.TrimSuffix(set.Name, "."), strings.TrimSuffix(name, ".")) {
			continue
		}
		for _, record := range set.Records {
			if strings.Trim(record.Value, `"`) == value {
				return &listed.Sets[i], nil
			}
		}
	}
	return nil, nil
}

// awaitSync polls GetChange until the change is INSYNC (or a minute
// has passed; changes generally propagate within 60 seconds).
func (p *route53) awaitSync(changeID string) error {
	changeID = strings.TrimPrefix(changeID, "/change/")
	deadline := time.Now().Add(route53SyncDeadline)
	for {
		var status route53ChangeResponse
		if err := p.do("GET", "/2013-04-01/change/"+changeID, nil, nil, &status); err != nil {
			return err
		}
		if status.ChangeInfo.Status == "INSYNC" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Route 53 change %s still %s after %s", changeID, status.ChangeInfo.Status, route53SyncDeadline)
		}
		time.Sleep(p.syncInterval)
	}
}

func (p *route53) CreateTXT(name, value string) (TxtRecord, error) {
	// An interrupted attempt may have left the record with the same
	// value; reuse it so the later delete sees it.
	existing, err := p.findTXT(name, value)
	if err != nil {
		return TxtRecord{}, err
	}
	if existing != nil {
		return TxtRecord{Name: name, Value: value}, nil
	}
	var changed route53ChangeResponse
	if err := p.do("POST", "/2013-04-01/hostedzone/"+p.zoneID+"/rrset", nil, changeXML("UPSERT", name, value), &changed); err != nil {
		return TxtRecord{}, err
	}
	if err := p.awaitSync(changed.ChangeInfo.ID); err != nil {
		return TxtRecord{}, err
	}
	return TxtRecord{Name: name, Value: value}, nil
}

func (p *route53) DeleteTXT(record TxtRecord) bool {
	existing, err := p.findTXT(record.Name, record.Value)
	if err != nil {
		return false
	}
	if existing == nil {
		return true // nothing to delete counts as deleted
	}
	var changed route53ChangeResponse
	if err := p.do("POST", "/2013-04-01/hostedzone/"+p.zoneID+"/rrset", nil, changeXML("DELETE", record.Name, record.Value), &changed); err != nil {
		return false
	}
	if err := p.awaitSync(changed.ChangeInfo.ID); err != nil {
		return false
	}
	return true
}
