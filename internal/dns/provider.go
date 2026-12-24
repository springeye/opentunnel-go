// DNS-01 challenge records: the provider interface and three
// implementations — Cloudflare's DNS API (LIVE-UNTESTED: no real
// credentials were available to exercise it; behavior follows the
// upstream Rust provider line by line), pebble-challtestsrv's
// management API for testing against Pebble, and a hook executable
// for self-hosted servers (upstream crates/opentunnel-server/src/dns.rs).
package dns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// How long a hook may run before it is killed (HOOK_TIMEOUT).
const hookTimeout = 60 * time.Second

// The end of a failed hook's stderr kept in the error (HOOK_STDERR_LIMIT).
const hookStderrLimit = 500

// Cloudflare's error for a record that exists with the same name and
// content (CLOUDFLARE_IDENTICAL_RECORD).
const cloudflareIdenticalRecord = 81058

// Deleting a Cloudflare record is tried this many times (rate limits,
// 5xx), a second apart and more (DELETE_TRIES).
const deleteTries = 4

// Provider creates and deletes DNS-01 challenge TXT records. Both
// operations must be idempotent: create succeeds if the record
// exists, delete if it is gone.
type Provider interface {
	// CreateTXT creates a TXT record name (a full name,
	// _acme-challenge.<host>) with value at a short TTL within each
	// provider's plan limits. A record that
	// already exists with that value (left by an interrupted attempt)
	// is used as is, and deleted afterwards like a created one.
	CreateTXT(name, value string) (TxtRecord, error)
	// DeleteTXT deletes a record, logging rather than failing: what
	// is left is swept later. Returns whether it is gone.
	DeleteTXT(record TxtRecord) bool
}

// TxtRecord is a created TXT record, to delete afterwards.
type TxtRecord struct {
	Name  string
	Value string
	// ID is the Cloudflare record ID, when the provider knows one.
	ID string
}

// NewCloudflare builds the Cloudflare API provider (LIVE-UNTESTED).
func NewCloudflare(api, zoneID, token string) Provider {
	return &cloudflare{client: &http.Client{}, api: api, zoneID: zoneID, token: token}
}

// NewChallTestSrv builds pebble-challtestsrv's management-API
// provider, for testing against Pebble.
func NewChallTestSrv(url string) Provider {
	return &challtestsrv{client: &http.Client{}, url: strings.TrimRight(url, "/")}
}

// NewExec builds the hook-executable provider: hook is run as
// `<hook> create|delete <name> <value>`, exiting 0 on success
// (upstream DnsProvider::Exec).
func NewExec(hook string) Provider { return &exec_{hook: hook} }

type exec_ struct{ hook string }

type challtestsrv struct {
	client *http.Client
	url    string
}

type cloudflare struct {
	client *http.Client
	api    string
	zoneID string
	token  string
}

// Transient marks a DNS provider failure worth retrying (rate limits,
// 5xx), carrying the server's Retry-After when it gave one.
type Transient struct {
	Message    string
	RetryAfter *time.Duration
}

func (e *Transient) Error() string { return e.Message }

// runHook runs `hook action name value`, failing on a non-zero exit
// with the end of its stderr (upstream run_hook).
func (e *exec_) runHook(action, name, value string) error {
	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.hook, action, name, value)
	cmd.Stdin = nil
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("running DNS hook %s: %w", e.hook, err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("running DNS hook %s: %w", e.hook, err)
	}
	output, readErr := io.ReadAll(stderr)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return fmt.Errorf("DNS hook %s timed out after %s", action, hookTimeout)
	}
	if readErr != nil && waitErr == nil {
		waitErr = readErr
	}
	if waitErr == nil {
		return nil
	}
	text := strings.TrimSpace(string(output))
	if len(text) > hookStderrLimit {
		text = text[len(text)-hookStderrLimit:]
	}
	if text == "" {
		return fmt.Errorf("DNS hook %s failed: %v", action, waitErr)
	}
	return fmt.Errorf("DNS hook %s failed: %v: %s", action, waitErr, text)
}

func (e *exec_) CreateTXT(name, value string) (TxtRecord, error) {
	if err := e.runHook("create", name, value); err != nil {
		return TxtRecord{}, err
	}
	return TxtRecord{Name: name, Value: value}, nil
}

func (e *exec_) DeleteTXT(record TxtRecord) bool {
	if err := e.runHook("delete", record.Name, record.Value); err != nil {
		return false
	}
	return true
}

func (c *challtestsrv) CreateTXT(name, value string) (TxtRecord, error) {
	body, _ := json.Marshal(map[string]string{"host": name + ".", "value": value})
	response, err := c.client.Post(c.url+"/set-txt", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return TxtRecord{}, fmt.Errorf("DNS record creation failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return TxtRecord{}, fmt.Errorf("DNS record creation failed: HTTP %d", response.StatusCode)
	}
	return TxtRecord{Name: name, Value: value}, nil
}

func (c *challtestsrv) DeleteTXT(record TxtRecord) bool {
	body, _ := json.Marshal(map[string]string{"host": record.Name + "."})
	response, err := c.client.Post(c.url+"/clear-txt", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode < 300
}

type cfResponse[A any] struct {
	Success    bool      `json:"success"`
	Result     *A        `json:"result"`
	Errors     []cfError `json:"errors"`
	ResultInfo struct {
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

type cfError struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
}

type cfCreated struct {
	ID string `json:"id"`
}

// cfListed is a listed Cloudflare record.
type cfListed struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

func (c *cloudflare) CreateTXT(name, value string) (TxtRecord, error) {
	body, _ := json.Marshal(map[string]any{"type": "TXT", "name": name, "content": value, "ttl": 60})
	req, err := http.NewRequest("POST", fmt.Sprintf("%s/zones/%s/dns_records", c.api, c.zoneID), strings.NewReader(string(body)))
	if err != nil {
		return TxtRecord{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	response, err := c.client.Do(req)
	if err != nil {
		return TxtRecord{}, fmt.Errorf("DNS record creation failed: %w", err)
	}
	defer response.Body.Close()
	status := response.StatusCode
	var retryAfter *time.Duration
	if after := response.Header.Get("Retry-After"); after != "" {
		var seconds int64
		if _, err := fmt.Sscanf(strings.TrimSpace(after), "%d", &seconds); err == nil {
			d := time.Duration(seconds) * time.Second
			retryAfter = &d
		}
	}
	// Rate limits and server errors (often without a JSON body)
	// pass: the job tries again later.
	transient := status == 429 || status >= 500
	raw, readErr := io.ReadAll(response.Body)
	var parsed cfResponse[cfCreated]
	if readErr != nil || json.Unmarshal(raw, &parsed) != nil {
		if transient {
			return TxtRecord{}, &Transient{
				Message:    fmt.Sprintf("DNS record creation failed: HTTP %d", status),
				RetryAfter: retryAfter,
			}
		}
		return TxtRecord{}, fmt.Errorf("DNS record creation failed: HTTP %d", status)
	}
	if parsed.Result != nil && status < 300 && parsed.Success {
		return TxtRecord{Name: name, Value: value, ID: parsed.Result.ID}, nil
	}
	identical := false
	for _, e := range parsed.Errors {
		if e.Code == cloudflareIdenticalRecord ||
			strings.Contains(e.Message, "identical record already exists") {
			identical = true
		}
	}
	if identical {
		// A record left by an interrupted attempt is used as is, and
		// deleted afterwards like a created one.
		id, err := c.findTXT(name, value)
		if err != nil {
			id = ""
		}
		return TxtRecord{Name: name, Value: value, ID: id}, nil
	}
	var messages []string
	for _, e := range parsed.Errors {
		if e.Message != "" {
			messages = append(messages, e.Message)
		}
	}
	message := fmt.Sprintf("DNS record creation failed: HTTP %d", status)
	if len(messages) > 0 {
		message = fmt.Sprintf("DNS record creation failed: HTTP %d: %s", status, strings.Join(messages, ", "))
	}
	if transient {
		return TxtRecord{}, &Transient{Message: message, RetryAfter: retryAfter}
	}
	return TxtRecord{}, errors.New(message)
}

// findTXT is the ID of the Cloudflare TXT record name with value, if
// there is one (upstream find_txt). The Cloudflare API pages its
// responses (20 records per page by default), so the listing requests
// 100 per page and follows result_info.total_pages.
func (c *cloudflare) findTXT(name, value string) (string, error) {
	for page := 1; ; page++ {
		target, err := url.Parse(fmt.Sprintf("%s/zones/%s/dns_records?type=TXT&name=%s&per_page=100&page=%d", c.api, c.zoneID, url.QueryEscape(name), page))
		if err != nil {
			return "", err
		}
		req, err := http.NewRequest("GET", target.String(), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		response, err := c.client.Do(req)
		if err != nil {
			return "", err
		}
		id, more, err := readTXTPage(response, value, page)
		if err != nil || !more {
			return id, err
		}
	}
}

// readTXTPage decodes one page of a TXT listing (page is the 1-based
// page just fetched). more reports whether further pages may hold the
// record (per result_info.total_pages).
func readTXTPage(response *http.Response, value string, page int) (id string, more bool, err error) {
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return "", false, fmt.Errorf("listing DNS records failed: HTTP %d", response.StatusCode)
	}
	var parsed cfResponse[[]cfListed]
	if err := json.NewDecoder(response.Body).Decode(&parsed); err != nil {
		return "", false, err
	}
	if parsed.Result == nil {
		return "", false, nil
	}
	// Cloudflare may show TXT content quoted.
	for _, record := range *parsed.Result {
		if strings.Trim(record.Content, `"`) == value {
			return record.ID, false, nil
		}
	}
	return "", parsed.ResultInfo.TotalPages > page, nil
}

func (c *cloudflare) DeleteTXT(record TxtRecord) bool {
	// Taken over from an interrupted attempt and not found then:
	// look again.
	id := record.ID
	if id == "" {
		found, err := c.findTXT(record.Name, record.Value)
		if err != nil || found == "" {
			return err == nil // nothing to delete counts as deleted
		}
		id = found
	}
	if err := c.deleteID(id); err != nil {
		return false
	}
	return true
}

// deleteID deletes a Cloudflare record by ID, again after rate limits
// and server errors (upstream delete_id).
func (c *cloudflare) deleteID(id string) error {
	pause := time.Second
	last := ""
	for attempt := 1; attempt <= deleteTries; attempt++ {
		req, err := http.NewRequest("DELETE", fmt.Sprintf("%s/zones/%s/dns_records/%s", c.api, c.zoneID, id), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		response, err := c.client.Do(req)
		if err != nil {
			last = err.Error()
		} else {
			defer func() { response.Body.Close() }()
			if response.StatusCode < 300 || response.StatusCode == 404 {
				// Gone already (another attempt or the sweep deleted it).
				return nil
			}
			last = fmt.Sprintf("HTTP %d", response.StatusCode)
			if response.StatusCode != 429 && response.StatusCode < 500 {
				break
			}
			if after := response.Header.Get("Retry-After"); after != "" {
				var seconds int64
				if _, err := fmt.Sscanf(strings.TrimSpace(after), "%d", &seconds); err == nil && seconds > 0 {
					if seconds > 30 {
						seconds = 30
					}
					if d := time.Duration(seconds) * time.Second; d > pause {
						pause = d
					}
				}
			}
		}
		if attempt < deleteTries {
			time.Sleep(pause)
			pause *= 2
		}
	}
	return fmt.Errorf("deleting DNS record %s failed: %s", id, last)
}

// Credentials carries every DNS provider's credentials; config fills
// it from the environment.
type Credentials struct {
	CloudflareZoneID       string
	CloudflareAPIToken     string
	DNSPodID               string
	DNSPodKey              string
	AliyunAccessKeyID      string
	AliyunAccessKeySecret  string
	AWSAccessKeyID         string
	AWSSecretAccessKey     string
	AWSSessionToken        string
	AWSRoute53HostedZoneID string
	HuaweiAccessKey        string
	HuaweiSecretKey        string
	HuaweiZoneID           string
}

// NewProvider builds the provider DNS_PROVIDER names.
func NewProvider(provider, hook, challtestsrvURL string, creds Credentials) (Provider, error) {
	switch provider {
	case "cloudflare":
		if creds.CloudflareZoneID == "" || creds.CloudflareAPIToken == "" {
			return nil, errors.New("CLOUDFLARE_ZONE_ID and CLOUDFLARE_API_TOKEN are required")
		}
		return NewCloudflare("https://api.cloudflare.com/client/v4", creds.CloudflareZoneID, creds.CloudflareAPIToken), nil
	case "dnspod":
		if creds.DNSPodID == "" || creds.DNSPodKey == "" {
			return nil, errors.New("DNSPOD_ID and DNSPOD_KEY are required with DNS_PROVIDER=dnspod")
		}
		return NewDNSPod(dnspodAPI, creds.DNSPodID, creds.DNSPodKey), nil
	case "aliyun":
		if creds.AliyunAccessKeyID == "" || creds.AliyunAccessKeySecret == "" {
			return nil, errors.New("ALIYUN_ACCESS_KEY_ID and ALIYUN_ACCESS_KEY_SECRET are required with DNS_PROVIDER=aliyun")
		}
		return NewAliyun(aliyunDNSAPI, creds.AliyunAccessKeyID, creds.AliyunAccessKeySecret), nil
	case "route53":
		if creds.AWSAccessKeyID == "" || creds.AWSSecretAccessKey == "" {
			return nil, errors.New("AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY are required with DNS_PROVIDER=route53")
		}
		if creds.AWSRoute53HostedZoneID == "" {
			return nil, errors.New("AWS_ROUTE53_HOSTED_ZONE_ID is required with DNS_PROVIDER=route53")
		}
		return NewRoute53(route53API, creds.AWSAccessKeyID, creds.AWSSecretAccessKey, creds.AWSSessionToken, creds.AWSRoute53HostedZoneID), nil
	case "huawei":
		if creds.HuaweiAccessKey == "" || creds.HuaweiSecretKey == "" {
			return nil, errors.New("HUAWEI_ACCESS_KEY and HUAWEI_SECRET_KEY are required with DNS_PROVIDER=huawei")
		}
		if creds.HuaweiZoneID == "" {
			return nil, errors.New("HUAWEI_ZONE_ID is required with DNS_PROVIDER=huawei")
		}
		return NewHuawei(huaweiDNSAPI, creds.HuaweiAccessKey, creds.HuaweiSecretKey, creds.HuaweiZoneID), nil
	case "exec":
		if hook == "" {
			return nil, errors.New("DNS_HOOK is required with DNS_PROVIDER=exec")
		}
		if _, err := os.Stat(hook); err != nil {
			return nil, fmt.Errorf("DNS_HOOK %s: %w", hook, err)
		}
		return &exec_{hook: hook}, nil
	case "challtestsrv":
		if challtestsrvURL == "" {
			return nil, errors.New("CHALLTESTSRV_URL is required with DNS_PROVIDER=challtestsrv")
		}
		return NewChallTestSrv(challtestsrvURL), nil
	default:
		return nil, fmt.Errorf("invalid DNS_PROVIDER %q: must be cloudflare, dnspod, aliyun, route53, huawei, exec or challtestsrv", provider)
	}
}
