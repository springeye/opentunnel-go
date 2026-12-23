// A small ACME (RFC 8555) client for DNS-01 issuance, with optional
// external account binding (Let's Encrypt, ZeroSSL, Pebble), written
// against the upstream Rust client's behavior
// (crates/opentunnel-server/src/acme.rs): one Issue call is
// one attempt — a fresh order, its challenges, finalization with the
// tunnel's CSR, and the certificate chain. Retries of whole attempts
// are the job runner's (internal/jobs); an attempt only repeats
// requests that are safe to repeat: getting a nonce, a rejected
// nonce, and POST-as-GET reads.
package acme

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/dns"
)

// Requests in one attempt that are safe to repeat are tried this many
// times, doubled pause each time (upstream REQUEST_TRIES /
// REQUEST_RETRY_PAUSE).
const (
	requestTries      = 3
	requestRetryPause = 500 * time.Millisecond
	// Reads of the answered authorizations, one authorization poll
	// apart, before giving up on them (AUTHORIZATION_POLLS).
	authorizationPolls = 60
	// Orders per attempt: one more after abandoning an order whose
	// authorizations an earlier attempt left unusable (ORDERS).
	orders = 2
)

// Config is the ACME client configuration.
type Config struct {
	// Directory is the ACME directory URL (ACME_URL).
	Directory string
	// Email is the account contact (ACME_EMAIL).
	Email string
	// EABKid / EABHMACKey are the external account binding
	// credentials (ACME_EAB_KID / ACME_EAB_HMAC_KEY).
	EABKid     string
	EABHMACKey string
	// AccountKeyJWK is the account key as a P-256 private JWK, when
	// preset; otherwise GenerateAccountJWK supplies one.
	AccountKeyJWK string
	// CABundle is a PEM file of extra roots to trust (Pebble's
	// minica), ACME_CA_BUNDLE.
	CABundle string
	// DNSPropagationTimeout: wait this long for public resolvers to
	// see the challenge TXT records; 0 skips
	// (ACME_DNS_PROPAGATION_TIMEOUT_MS).
	DNSPropagationTimeout time.Duration
	// AuthorizationPoll: pause between authorization reads
	// (ACME_POLL_INTERVAL_MS).
	AuthorizationPoll time.Duration
	// OrderPoll: pause between order reads while finalizing.
	OrderPoll time.Duration
}

// Issued is one attempt's result: the leaf and the rest of the chain
// as PEM, and the leaf's expiry (upstream acme.rs Issued).
type Issued = cert.Issued

// Challenge is the first challenge, which the API shows while
// issuance waits for DNS (upstream acme.rs Challenge).
type Challenge struct {
	Token string
	Key   string
}

// ChallengeFunc receives the first challenge of an attempt (to show
// in the API) and may fail the attempt.
type ChallengeFunc func(Challenge) error

// Client is the ACME client: a directory, an account key, a DNS
// provider, and the account URL once registered.
type Client struct {
	config Config
	http   *http.Client
	dns    dns.Provider
	key    *Key
	// account is the account URL (the JWS kid), set on first use.
	account string
}

// New builds a client. The DNS provider must not be nil.
func New(config Config, provider dns.Provider) (*Client, error) {
	jwk := config.AccountKeyJWK
	if jwk == "" {
		generated, err := GenerateAccountJWK()
		if err != nil {
			return nil, err
		}
		jwk = generated
	}
	key, err := AccountKey(jwk)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{}
	if config.CABundle != "" {
		pemText, err := os.ReadFile(config.CABundle)
		if err != nil {
			return nil, fmt.Errorf("reading ACME_CA_BUNDLE: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pemText) {
			return nil, fmt.Errorf("ACME_CA_BUNDLE contains no certificates")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	return &Client{
		config: config,
		http:   &http.Client{Transport: transport},
		dns:    provider,
		key:    key,
	}, nil
}

// JWK returns the account key as a private JWK (persisting it so the
// same account is reused across restarts).
func (c *Client) JWK() string { return jwkFromKey(c.key.private) }

// Thumbprint is the account key's RFC 7638 thumbprint.
func (c *Client) Thumbprint() string { return c.key.thumbprint }

type directory struct {
	NewNonce   string `json:"newNonce"`
	NewAccount string `json:"newAccount"`
	NewOrder   string `json:"newOrder"`
}

type order struct {
	Status         string   `json:"status"`
	Authorizations []string `json:"authorizations"`
	Finalize       string   `json:"finalize"`
	Certificate    string   `json:"certificate"`
}

type identifier struct {
	Value string `json:"value"`
}

type authorization struct {
	Status     string          `json:"status"`
	Identifier identifier      `json:"identifier"`
	Challenges []acmeChallenge `json:"challenges"`
}

type acmeChallenge struct {
	Type   string          `json:"type"`
	URL    string          `json:"url"`
	Token  string          `json:"token"`
	Status string          `json:"status"`
	Error  *problemBuilder `json:"error"`
}

// problemBuilder reads a problem document, keeping its type and
// detail (RFC 8555 section 6.7).
type problemBuilder struct {
	Type   string `json:"type"`
	Detail string `json:"detail"`
}

func (a *authorization) dnsChallenge() *acmeChallenge {
	for i := range a.Challenges {
		if a.Challenges[i].Type == "dns-01" {
			return &a.Challenges[i]
		}
	}
	return nil
}

// errorDetail is the CA's reasons for failed validation, from the
// challenges' error documents (upstream error_detail).
func (a *authorization) errorDetail() string {
	var parts []string
	for _, challenge := range a.Challenges {
		if challenge.Error == nil {
			continue
		}
		kind, detail := challenge.Error.Type, challenge.Error.Detail
		switch {
		case kind != "" && detail != "":
			parts = append(parts, kind+": "+detail)
		case kind == "" && detail == "":
			parts = append(parts, fmt.Sprintf("%v", *challenge.Error))
		default:
			parts = append(parts, kind+detail)
		}
	}
	return strings.Join(parts, "; ")
}

// pending is a pending authorization this attempt answers.
type pending struct {
	url          string
	identifier   string
	challengeURL string
	token        string
	// value is the TXT record value.
	value string
}

// attemptState is one attempt's in-flight bookkeeping: the
// authorizations answered but not yet in a final state, and the
// challenge records set for them (both cleaned up afterwards, as the
// upstream attempt does).
type attemptState struct {
	session    *session
	orderURL   string
	pendings   []*pending
	records    []dns.TxtRecord
	unsettled  []*pending
	answerable bool
}

// session is one attempt's signing context.
type session struct {
	client   *Client
	origin   *url.URL
	newNonce string
	// nonce from the last response, reused once.
	nonce string
	// kid is the account URL, empty before registration.
	kid string
}

type response struct {
	header http.Header
	body   []byte
	status int
}

// Issue runs one attempt: an order for identifiers, the DNS-01
// challenges answered through the DNS provider, finalization with
// csrPEM, and the certificate chain. onChallenge is called with the
// first challenge (to show in the API).
func (c *Client) Issue(ctx context.Context, identifiers []string, csrPEM string, onChallenge ChallengeFunc) (*Issued, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.dns == nil {
		return nil, PermanentError("DNS_PROVIDER must name a provider (cloudflare, exec or challtestsrv)")
	}
	parsed, err := url.Parse(c.config.Directory)
	if err != nil {
		return nil, PermanentError("ACME_URL is not a URL")
	}
	dir, err := c.fetchDirectory(ctx)
	if err != nil {
		return nil, err
	}
	s := &session{client: c, origin: parsed, newNonce: dir.NewNonce, kid: c.account}
	if s.kid == "" {
		// newAccount is idempotent: a key already registered answers
		// 200 with the account's Location again, so a restarted
		// server reuses its account (upstream registers once per
		// process and keeps the URL in memory).
		if (c.config.EABKid == "") != (c.config.EABHMACKey == "") {
			return nil, PermanentError("ACME_EAB_KID and ACME_EAB_HMAC_KEY are required")
		}
		payload := map[string]any{
			"contact":              []string{"mailto:" + c.config.Email},
			"termsOfServiceAgreed": true,
		}
		if c.config.EABKid != "" {
			binding, err := ExternalAccountBinding(c.key, c.config.EABKid, c.config.EABHMACKey, dir.NewAccount)
			if err != nil {
				return nil, err
			}
			payload["externalAccountBinding"] = binding
		}
		response, err := s.post(ctx, dir.NewAccount, payload)
		if err != nil {
			return nil, err
		}
		location := response.header.Get("Location")
		if location == "" {
			return nil, fmt.Errorf("ACME account has no location URL")
		}
		c.account = location
		s.kid = location
	}

	orderURL, pendings, err := placeOrder(ctx, s, dir.NewOrder, identifiers)
	if err != nil {
		return nil, err
	}
	state := &attemptState{session: s, orderURL: orderURL, pendings: pendings}
	if len(pendings) > 0 && onChallenge != nil {
		if err := onChallenge(Challenge{Token: pendings[0].token, Key: pendings[0].value}); err != nil {
			return nil, err
		}
	}
	issued, issueErr := c.run(ctx, state, csrPEM)
	c.cleanup(ctx, state, issueErr)
	return issued, issueErr
}

// run is the attempt proper: the DNS records, the challenge answers,
// the authorization polls, the finalization and the download.
func (c *Client) run(ctx context.Context, state *attemptState, csrPEM string) (*Issued, error) {
	// A hostname and its wildcard share one record name, and may
	// share a token (so one value): dedupe.
	var wanted []dns.TxtRecord
	for _, p := range state.pendings {
		name := "_acme-challenge." + strings.TrimPrefix(p.identifier, "*.")
		dup := false
		for _, record := range wanted {
			if record.Name == name && record.Value == p.value {
				dup = true
				break
			}
		}
		if !dup {
			wanted = append(wanted, dns.TxtRecord{Name: name, Value: p.value})
		}
	}
	for _, record := range wanted {
		created, err := c.dns.CreateTXT(record.Name, record.Value)
		if err != nil {
			return nil, fmt.Errorf("creating the DNS challenge record: %w", err)
		}
		state.records = append(state.records, created)
	}
	dns.WaitForPropagation(ctx, c.http, state.records, c.config.DNSPropagationTimeout)

	// Answer every challenge, then poll the authorizations until each
	// is valid (or failed). The CA may still be checking answered
	// authorizations, so they stay in `unsettled` until they reach a
	// final state.
	state.unsettled = append(state.unsettled, state.pendings...)
	s := state.session
	for _, p := range state.pendings {
		if _, err := s.post(ctx, p.challengeURL, map[string]any{}); err != nil {
			return nil, err
		}
	}
	polls := 0
	for {
		i := 0
		for i < len(state.unsettled) {
			current := state.unsettled[i]
			response, err := s.get(ctx, current.url)
			if err != nil {
				return nil, err
			}
			var authz authorization
			if err := parseJSON(response.body, "authorization", &authz); err != nil {
				return nil, err
			}
			switch authz.Status {
			case "valid":
				state.unsettled = append(state.unsettled[:i], state.unsettled[i+1:]...)
			case "pending":
				i++
			default:
				state.unsettled = append(state.unsettled[:i], state.unsettled[i+1:]...)
				detail := authz.errorDetail()
				if detail == "" {
					return nil, fmt.Errorf("ACME authorization for %s ended in %s", current.identifier, authz.Status)
				}
				return nil, fmt.Errorf("ACME authorization for %s ended in %s: %s", current.identifier, authz.Status, detail)
			}
		}
		if len(state.unsettled) == 0 {
			break
		}
		polls++
		if polls > authorizationPolls {
			return nil, &Transient{Message: "ACME authorization ended in pending"}
		}
		if err := sleep(ctx, c.config.AuthorizationPoll); err != nil {
			return nil, err
		}
	}

	csrDER, err := pemDER(csrPEM)
	if err != nil {
		return nil, err
	}
	ord, err := readOrder(ctx, s, state.orderURL)
	if err != nil {
		return nil, err
	}
	for i := 0; i < 30 && ord.Status == "pending"; i++ {
		if err := sleep(ctx, c.config.OrderPoll); err != nil {
			return nil, err
		}
		if ord, err = readOrder(ctx, s, state.orderURL); err != nil {
			return nil, err
		}
	}
	// An order an earlier attempt already finalized is not finalized
	// again.
	if ord.Status == "ready" {
		if ord.Finalize == "" {
			return nil, fmt.Errorf("ACME order has no finalize URL")
		}
		if _, err := s.post(ctx, ord.Finalize, map[string]string{"csr": b64url.EncodeToString(csrDER)}); err != nil {
			return nil, err
		}
		if ord, err = readOrder(ctx, s, state.orderURL); err != nil {
			return nil, err
		}
	}
	for i := 0; i < 30 && ord.Status == "processing"; i++ {
		if err := sleep(ctx, c.config.OrderPoll); err != nil {
			return nil, err
		}
		if ord, err = readOrder(ctx, s, state.orderURL); err != nil {
			return nil, err
		}
	}
	var certificateURL string
	switch {
	case ord.Status == "valid" && ord.Certificate != "":
		certificateURL = ord.Certificate
	case ord.Status == "pending" || ord.Status == "processing":
		return nil, &Transient{Message: fmt.Sprintf("ACME order ended in %s", ord.Status)}
	default:
		return nil, fmt.Errorf("ACME order ended in %s", ord.Status)
	}
	response, err := s.get(ctx, certificateURL)
	if err != nil {
		return nil, err
	}
	return chainFromPEM(string(response.body), csrDER)
}

// cleanup deactivates the authorizations an attempt left pending (so
// the next attempt gets a new one), and deletes its challenge records
// once the CA can no longer be checking them (upstream's cleanup after
// the attempt; a shutdown ends attempts the same way).
func (c *Client) cleanup(ctx context.Context, state *attemptState, issueErr error) {
	if len(state.unsettled) == 0 {
		for _, record := range state.records {
			c.dns.DeleteTXT(record)
		}
		return
	}
	settled := true
	for _, p := range state.unsettled {
		if err := deactivate(ctx, state.session, p.url); err != nil {
			settled = false
		}
	}
	if settled && issueErr != nil && ctx.Err() == nil {
		for _, record := range state.records {
			c.dns.DeleteTXT(record)
		}
	}
}

// readOrder is a POST-as-GET read of the order.
func readOrder(ctx context.Context, s *session, orderURL string) (order, error) {
	response, err := s.get(ctx, orderURL)
	if err != nil {
		return order{}, err
	}
	var result order
	if err := parseJSON(response.body, "order", &result); err != nil {
		return order{}, err
	}
	return result, nil
}

// placeOrder places an order and reads its authorizations: the order's
// URL and the pending ones to answer. The CA hands back authorizations
// from earlier orders for the same identifiers: valid ones are skipped,
// and an order with one that cannot succeed (a challenge an earlier
// attempt answered whose validation never finished, or a failed
// authorization) is abandoned for a fresh one, after deactivating the
// stuck ones so they are not reused (upstream place_order).
func placeOrder(ctx context.Context, s *session, newOrder string, identifiers []string) (string, []*pending, error) {
	values := make([]map[string]string, len(identifiers))
	for i, value := range identifiers {
		values[i] = map[string]string{"type": "dns", "value": value}
	}
	for range orders {
		response, err := s.post(ctx, newOrder, map[string]any{"identifiers": values})
		if err != nil {
			return "", nil, err
		}
		orderURL := response.header.Get("Location")
		if orderURL == "" {
			return "", nil, fmt.Errorf("ACME order has no location URL")
		}
		var ord order
		if err := parseJSON(response.body, "order", &ord); err != nil {
			return "", nil, err
		}
		var pendings []*pending
		var stale []string
		usable := true
		for _, authzURL := range ord.Authorizations {
			response, err := s.get(ctx, authzURL)
			if err != nil {
				return "", nil, err
			}
			var authz authorization
			if err := parseJSON(response.body, "authorization", &authz); err != nil {
				return "", nil, err
			}
			id := authz.Identifier.Value
			switch authz.Status {
			case "valid":
				continue
			case "pending":
				// answered below
			default:
				// invalid, deactivated, expired or revoked: the order
				// cannot become ready.
				usable = false
				continue
			}
			challenge := authz.dnsChallenge()
			if challenge == nil {
				return "", nil, PermanentError("ACME server did not offer dns-01")
			}
			// A challenge already in progress was left by an attempt
			// that was cut off; such validation may never finish, and
			// the CA keeps handing the authorization out until it is
			// deactivated.
			if challenge.Status != "" && challenge.Status != "pending" {
				stale = append(stale, authzURL)
				usable = false
				continue
			}
			keyAuthorization := challenge.Token + "." + s.client.key.thumbprint
			sum := sha256.Sum256([]byte(keyAuthorization))
			pendings = append(pendings, &pending{
				url:          authzURL,
				identifier:   id,
				challengeURL: challenge.URL,
				token:        challenge.Token,
				value:        b64url.EncodeToString(sum[:]),
			})
		}
		if usable {
			return orderURL, pendings, nil
		}
		// Its unanswered authorizations are fine for the next order.
		for _, url := range stale {
			if err := deactivate(ctx, s, url); err != nil {
				return "", nil, err
			}
		}
	}
	return "", nil, &Transient{Message: "ACME server kept handing out authorizations that cannot succeed"}
}

// deactivate deactivates an authorization so the CA stops validating
// it and hands out a new one. One that reached a final state meanwhile
// needs nothing (upstream deactivate).
func deactivate(ctx context.Context, s *session, authzURL string) error {
	_, err := s.post(ctx, authzURL, map[string]string{"status": "deactivated"})
	if err == nil {
		return nil
	}
	response, readErr := s.get(ctx, authzURL)
	if readErr != nil {
		return err
	}
	var authz authorization
	if parseErr := parseJSON(response.body, "authorization", &authz); parseErr != nil || authz.Status == "pending" {
		return err
	}
	return nil
}

// freshNonce returns the nonce from the last response, or a new one:
// HEAD first, then GET, retried (upstream session::fresh_nonce).
func (s *session) freshNonce(ctx context.Context) (string, error) {
	if s.nonce != "" {
		nonce := s.nonce
		s.nonce = ""
		return nonce, nil
	}
	if err := s.checkURL(s.newNonce); err != nil {
		return "", err
	}
	pause := requestRetryPause
	last := ""
	for attempt := 1; attempt <= requestTries; attempt++ {
		method := "HEAD"
		if attempt > 1 {
			method = "GET"
		}
		req, err := http.NewRequestWithContext(ctx, method, s.newNonce, nil)
		if err != nil {
			return "", err
		}
		response, err := s.client.http.Do(req)
		if err == nil {
			if nonce := response.Header.Get("Replay-Nonce"); nonce != "" {
				response.Body.Close()
				return nonce, nil
			}
			last = fmt.Sprintf(" (HTTP %d)", response.StatusCode)
			response.Body.Close()
		} else {
			last = ": " + err.Error()
		}
		if attempt < requestTries {
			if err := sleep(ctx, pause); err != nil {
				return "", err
			}
			pause *= 2
		}
	}
	return "", &Transient{Message: "ACME server returned no nonce" + last}
}

// get is a POST-as-GET read, retried a few times on a transient
// failure (a 502 from the CA's proxy, a reset connection), since
// reading twice is harmless (upstream session::get).
func (s *session) get(ctx context.Context, requestURL string) (*response, error) {
	if err := s.checkURL(requestURL); err != nil {
		return nil, err
	}
	pause := requestRetryPause
	for attempt := 1; ; attempt++ {
		result, err := s.post(ctx, requestURL, nil)
		if err != nil && attempt < requestTries && Classify(err).Transient {
			if sleepErr := sleep(ctx, pause); sleepErr != nil {
				return nil, sleepErr
			}
			pause *= 2
			continue
		}
		return result, err
	}
}

// post is a signed POST; payload nil is POST-as-GET. Retries a
// rejected nonce with the one the rejection carries, which servers may
// do at any time (upstream session::post).
func (s *session) post(ctx context.Context, requestURL string, payload any) (*response, error) {
	if err := s.checkURL(requestURL); err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		nonce, err := s.freshNonce(ctx)
		if err != nil {
			return nil, err
		}
		body, err := s.sign(requestURL, nonce, payload)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", requestURL, bytes.NewReader([]byte(body)))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/jose+json")
		raw, err := do(ctx, s.client.http, req, 60*time.Second)
		if err != nil {
			return nil, fmt.Errorf("ACME request to %s failed: %w", requestURL, err)
		}
		s.nonce = raw.header.Get("Replay-Nonce")
		if raw.status < 400 {
			return raw, nil
		}
		var problem problemBuilder
		if json.Unmarshal(raw.body, &problem) != nil {
			problem = problemBuilder{}
		}
		if strings.HasSuffix(problem.Type, ":badNonce") && attempt < 3 {
			continue
		}
		message := fmt.Sprintf("ACME request to %s failed", requestURL)
		if problem.Detail != "" || problem.Type != "" {
			message = strings.TrimLeft(problem.Type+": "+problem.Detail, ": ")
		}
		message = fmt.Sprintf("%s | HTTP %d | %s", message, raw.status, preview(raw.body, 300))
		p := &Problem{Status: raw.status, Kind: problem.Type, Message: message}
		if after := raw.header.Get("Retry-After"); after != "" {
			var seconds int64
			if _, err := fmt.Sscanf(strings.TrimSpace(after), "%d", &seconds); err == nil {
				d := time.Duration(seconds) * time.Second
				p.RetryAfter = &d
			}
		}
		return nil, p
	}
}

// checkURL refuses a URL the CA named unless it is on the directory's
// own origin (an HTTPS directory: HTTPS only), with default ports
// normalized away as a URL origin does (upstream check_url).
func (s *session) checkURL(requestURL string) error {
	parsed, err := url.Parse(requestURL)
	if err != nil {
		return fmt.Errorf(
			"the ACME server named a URL outside its directory's origin: %s", preview([]byte(requestURL), 200))
	}
	if originHost(parsed) != originHost(s.origin) || parsed.Scheme != s.origin.Scheme {
		return fmt.Errorf(
			"the ACME server named a URL outside its directory's origin: %s", preview([]byte(requestURL), 200))
	}
	return nil
}

// originHost is a URL's host with an implicit default port removed.
func originHost(parsed *url.URL) string {
	host := parsed.Hostname()
	port := parsed.Port()
	if (parsed.Scheme == "https" && port == "443") || (parsed.Scheme == "http" && port == "80") {
		return host
	}
	if port != "" {
		return host + ":" + port
	}
	return host
}

func do(ctx context.Context, client *http.Client, req *http.Request, timeout time.Duration) (*response, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer raw.Body.Close()
	body, err := io.ReadAll(raw.Body)
	if err != nil {
		return nil, err
	}
	return &response{header: raw.Header, body: body, status: raw.StatusCode}, nil
}

func (s *session) sign(requestURL, nonce string, payload any) (string, error) {
	protected := map[string]any{"alg": "ES256", "nonce": nonce, "url": requestURL}
	if s.kid != "" {
		protected["kid"] = s.kid
	} else {
		// An embedded JWK: the account key's public JWK object.
		protected["jwk"] = s.client.key.jwk
	}
	protectedB64 := mustB64JSON(protected)
	payloadB64 := ""
	if payload != nil {
		payloadB64 = mustB64JSON(payload)
	}
	signature, err := s.client.key.es256Sign([]byte(protectedB64 + "." + payloadB64))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`{"protected":%q,"payload":%q,"signature":%q}`, protectedB64, payloadB64, signature), nil
}

func (c *Client) fetchDirectory(ctx context.Context) (directory, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.config.Directory, nil)
	if err != nil {
		return directory{}, PermanentError("ACME_URL is not a URL")
	}
	raw, err := do(ctx, c.http, req, 30*time.Second)
	if err != nil {
		return directory{}, fmt.Errorf("fetching the ACME directory: %w", err)
	}
	if raw.status >= 400 {
		return directory{}, fmt.Errorf("fetching the ACME directory | HTTP %d | %s", raw.status, preview(raw.body, 300))
	}
	var result directory
	if err := parseJSON(raw.body, "directory", &result); err != nil {
		return directory{}, err
	}
	return result, nil
}

// parseJSON reads a JSON response. A 2xx response that is not the
// JSON it should be came from a struggling proxy in front of the CA,
// so it is transient (upstream parse).
func parseJSON(body []byte, what string, into any) error {
	if err := json.Unmarshal(body, into); err != nil {
		return &Transient{Message: fmt.Sprintf(
			"ACME %s response could not be read (%v): %s", what, err, preview(body, 100))}
	}
	return nil
}

// chainFromPEM splits a PEM chain into the leaf and the rest,
// checking the leaf certifies the CSR's key, and reads the leaf's
// expiry (upstream chain_from_pem / certifies_key / expiry).
func chainFromPEM(pemText string, csrDER []byte) (*Issued, error) {
	certificates, err := x509.ParseCertificates(pemAllDER(pemText))
	if err != nil || len(certificates) == 0 {
		return nil, fmt.Errorf("ACME response did not contain a certificate")
	}
	leaf := certificates[0]
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil || !bytes.Equal(leaf.RawSubjectPublicKeyInfo, csr.RawSubjectPublicKeyInfo) {
		return nil, PermanentError("ACME returned a certificate for another key")
	}
	leafPEM := marshalPEMCertificate(leaf.Raw)
	var chain []string
	for _, certificate := range certificates[1:] {
		chain = append(chain, strings.TrimRight(marshalPEMCertificate(certificate.Raw), "\n"))
	}
	return &Issued{
		Certificate: strings.TrimRight(leafPEM, "\n"),
		Chain:       strings.Join(chain, "\n"),
		Expiry:      leaf.NotAfter,
	}, nil
}

// pemAllDER concatenates the DER of every PEM block in the text.
func pemAllDER(pemText string) []byte {
	var out []byte
	rest := []byte(pemText)
	for {
		block, remainder := pemSplitDER(rest)
		if block == nil {
			return out
		}
		out = append(out, block...)
		rest = remainder
	}
}

func preview(body []byte, n int) string {
	text := string(body)
	if len(text) > n {
		text = text[:n]
	}
	return text
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
