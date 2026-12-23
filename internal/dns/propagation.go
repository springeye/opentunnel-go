// Waits until public resolvers (Cloudflare and Google over
// DNS-over-HTTPS) return every challenge value, or the timeout
// passes, after which issuance proceeds anyway, as the Worker did
// (upstream dns.rs wait_for_propagation).
package dns

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"time"
)

type dnsJson struct {
	Status int      `json:"Status"`
	Answer []answer `json:"Answer"`
}

type answer struct {
	Type int    `json:"type"`
	Data string `json:"data"`
}

// WaitForPropagation blocks until one of the public resolvers sees
// every record's value, or timeout passes (timeout 0 skips), polling
// every half second.
func WaitForPropagation(ctx context.Context, client *http.Client, records []TxtRecord, timeout time.Duration) {
	if timeout <= 0 || len(records) == 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for {
		visible := true
		for _, record := range records {
			if !resolversSee(ctx, client, record) {
				visible = false
				break
			}
		}
		if visible {
			return
		}
		if !time.Now().Before(deadline) {
			slog.Warn("DNS challenge records were not visible before the propagation timeout")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// resolversSee asks Cloudflare and Google's DNS-over-HTTPS JSON APIs
// whether either returns the record's value (upstream resolvers_see).
func resolversSee(ctx context.Context, client *http.Client, record TxtRecord) bool {
	for _, resolver := range []string{
		"https://cloudflare-dns.com/dns-query",
		"https://dns.google/resolve",
	} {
		target, err := url.Parse(resolver)
		if err != nil {
			continue
		}
		query := target.Query()
		query.Set("name", record.Name)
		query.Set("type", "TXT")
		target.RawQuery = query.Encode()
		req, err := http.NewRequestWithContext(ctx, "GET", target.String(), nil)
		if err != nil {
			continue
		}
		req.Header.Set("accept", "application/dns-json")
		requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		response, err := client.Do(req.WithContext(requestCtx))
		if err != nil {
			cancel()
			continue
		}
		var body dnsJson
		decodeErr := json.NewDecoder(response.Body).Decode(&body)
		response.Body.Close()
		cancel()
		if decodeErr != nil || body.Status != 0 {
			continue
		}
		for _, entry := range body.Answer {
			if entry.Type == 16 && trimQuotes(entry.Data) == record.Value {
				return true
			}
		}
	}
	return false
}

// trimQuotes removes the quotes DNS-over-HTTPS answers may wrap TXT
// values in.
func trimQuotes(value string) string {
	return trimBoth(value, `"`)
}

func trimBoth(value, cut string) string {
	for len(value) >= len(cut) && value[:len(cut)] == cut {
		value = value[len(cut):]
	}
	for len(value) >= len(cut) && value[len(value)-len(cut):] == cut {
		value = value[:len(value)-len(cut)]
	}
	return value
}
