// The DNSPod traditional API provider (dnsapi.cn, LIVE-UNTESTED: no
// real credentials were available to exercise it). Authenticated with
// a DNSPod token's ID and key as login_token=ID,KEY.
package dns

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Default DNSPod traditional API endpoint.
const dnspodAPI = "https://dnsapi.cn"

// DNSPod's "record already exists" status code (create is idempotent
// through it, like Cloudflare's identical-record error) and "empty
// record list" code (a listing with no matching records — a result
// set, not a failure).
const (
	dnspodRecordExists = "104"
	dnspodEmptyList    = "10"
)

// NewDNSPod builds the DNSPod traditional-API provider. api is the
// endpoint (overridden in tests); id and key are the DNSPod token's
// ID and key (DNSPOD_ID / DNSPOD_KEY).
func NewDNSPod(api, id, key string) Provider {
	return &dnspod{api: strings.TrimRight(api, "/"), id: id, key: key}
}

type dnspod struct {
	api string
	id  string
	key string
}

// dnspodStatus is every DNSPod response's status object. The code is
// documented as a string but some endpoints send it as a JSON
// number, so both forms decode.
type dnspodStatus struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (s *dnspodStatus) UnmarshalJSON(raw []byte) error {
	var decoded struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	s.Message = decoded.Message
	var number float64
	if len(decoded.Code) == 0 || json.Unmarshal(decoded.Code, &number) != nil {
		return json.Unmarshal(decoded.Code, &s.Code)
	}
	s.Code = fmt.Sprintf("%d", int64(number))
	return nil
}

type dnspodRecord struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

type dnspodResponse struct {
	Status  dnspodStatus   `json:"status"`
	Record  dnspodRecord   `json:"record"`
	Records []dnspodRecord `json:"records"`
}

// ok reports whether the status code is success ("1") or the
// record-exists code create may treat as success.
func (r dnspodResponse) ok() bool {
	return r.Status.Code == "1" || r.Status.Code == dnspodRecordExists
}

// post runs one DNSPod action with the form, retrying rate limits and
// server errors.
func (d *dnspod) post(action string, form url.Values) (dnspodResponse, error) {
	form.Set("login_token", d.id+","+d.key)
	form.Set("format", "json")
	var parsed dnspodResponse
	err := retryOnTransient(func() (bool, error) {
		req, err := http.NewRequest("POST", d.api+"/"+action, strings.NewReader(form.Encode()))
		if err != nil {
			return false, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", "opentunnel-go/1.0 (acme-dns01@example.com)")
		response, err := apiClient.Do(req)
		if err != nil {
			return true, fmt.Errorf("DNSPod %s failed: %w", action, err)
		}
		raw, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode == 429 || response.StatusCode >= 500 {
			return true, fmt.Errorf("DNSPod %s failed: HTTP %d", action, response.StatusCode)
		}
		if readErr != nil || json.Unmarshal(raw, &parsed) != nil {
			// A non-JSON body with a success status is rare; treat
			// HTTP-level failure distinctly.
			if response.StatusCode >= 300 {
				return false, fmt.Errorf("DNSPod %s failed: HTTP %d", action, response.StatusCode)
			}
			return false, fmt.Errorf("DNSPod %s failed: HTTP %d: invalid response", action, response.StatusCode)
		}
		return false, nil
	})
	return parsed, err
}

// candidates splits a full TXT name (_acme-challenge.<zone>) into the
// possible zone and sub-domain pairs, deepest zone first. DNSPod
// needs the zone the domain is registered under, which the name does
// not say: _acme-challenge.tunnel.example.com may belong to zone
// tunnel.example.com or example.com.
func candidates(name string) [][2]string {
	labels := strings.Split(strings.TrimSuffix(name, "."), ".")
	var pairs [][2]string
	for i := 1; i <= len(labels)-2; i++ {
		pairs = append(pairs, [2]string{
			strings.Join(labels[i:], "."),
			strings.Join(labels[:i], "."),
		})
	}
	return pairs
}

// locate lists each candidate zone's TXT records for name (the name
// does not say which zone holds it) and returns the record ID with
// the zone and sub-domain that answered. ok reports whether a zone
// answered; recordID is empty when the zone answered but the record
// is absent.
func (d *dnspod) locate(name, value string) (recordID, zone, sub string, ok bool, err error) {
	for _, pair := range candidates(name) {
		parsed, err := d.post("Record.List", url.Values{
			"domain":         {pair[0]},
			"sub_domain":     {pair[1]},
			"record_type":    {"TXT"},
			"record_line_id": {"0"},
		})
		if err != nil {
			return "", "", "", false, err
		}
		// Domain-level failures mean this candidate is not the zone
		// (6 bad domain ID, 7 not the owner, 8 invalid domain, 13
		// wrong domain, 21 locked, -15 banned); try the next zone up.
		switch parsed.Status.Code {
		case "6", "7", "8", "13", "21", "-15":
			continue
		}
		// An empty listing (10) means the zone answered but has no
		// matching records — a fresh domain's first challenge lands
		// here; it is a result set, not a failure.
		if parsed.Status.Code == dnspodEmptyList {
			return "", pair[0], pair[1], true, nil // zone found, record absent
		}
		if parsed.Status.Code != "1" {
			return "", "", "", false, fmt.Errorf("DNSPod Record.List failed: %s (%s)", parsed.Status.Message, parsed.Status.Code)
		}
		for _, record := range parsed.Records {
			if record.Type == "TXT" && record.Name == pair[1] && strings.Trim(record.Value, `"`) == value {
				return record.ID, pair[0], pair[1], true, nil
			}
		}
		return "", pair[0], pair[1], true, nil // zone found, record absent
	}
	return "", "", "", false, fmt.Errorf("DNSPod: no zone found for %s", name)
}

func (d *dnspod) CreateTXT(name, value string) (TxtRecord, error) {
	// An interrupted attempt may have left the record; a zone is also
	// needed for the create, and the listing discovers both.
	id, zone, sub, _, err := d.locate(name, value)
	if err != nil {
		return TxtRecord{}, err
	}
	if id != "" {
		return TxtRecord{Name: name, Value: value, ID: id}, nil
	}
	parsed, err := d.post("Record.Create", url.Values{
		"domain":         {zone},
		"sub_domain":     {sub},
		"record_type":    {"TXT"},
		"record_line_id": {"0"},
		"value":          {value},
		// DNSPod's free plan rejects TTLs below 600 (status 32, "the
		// record's TTL value is out of range"); 600 is the loosest
		// universally usable floor, sent explicitly so paid plans
		// behave identically.
		"ttl":            {"600"},
	})
	if err != nil {
		return TxtRecord{}, err
	}
	if !parsed.ok() {
		return TxtRecord{}, fmt.Errorf("DNS record creation failed: DNSPod %s (%s)", parsed.Status.Message, parsed.Status.Code)
	}
	recordID := parsed.Record.ID
	if recordID == "" {
		// The exists code carries no record ID; look it up. A listing
		// race (fresh records index slowly) may still miss it.
		if found, _, _, _, _ := d.locate(name, value); found != "" {
			recordID = found
		}
	}
	return TxtRecord{Name: name, Value: value, ID: recordID}, nil
}

func (d *dnspod) DeleteTXT(record TxtRecord) bool {
	// The listing finds the record again when it was taken over from
	// an interrupted attempt (no ID), and the zone that holds it.
	id, zone, _, ok, err := d.locate(record.Name, record.Value)
	if err != nil || !ok {
		return err == nil // nothing there counts as deleted
	}
	if id == "" {
		id = record.ID
	}
	if id == "" {
		return true // nothing to delete counts as deleted
	}
	parsed, err := d.post("Record.Remove", url.Values{
		"domain":    {zone},
		"record_id": {id},
	})
	if err != nil || !parsed.ok() {
		return false
	}
	return true
}
