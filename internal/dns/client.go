// Shared HTTP plumbing for the DNS providers: a client with a request
// timeout and a bounded retry for transient failures.
package dns

import (
	"net/http"
	"time"
)

// apiTimeout is how long a single provider API request may take.
const apiTimeout = 30 * time.Second

// apiTries is how many times a request is made while the provider
// answers with a rate limit or a server error.
const apiTries = 4

// apiClient is the shared provider-API client.
var apiClient = &http.Client{Timeout: apiTimeout}

// retryOnTransient runs op until it succeeds, it reports a failure
// that is not worth retrying, or apiTries attempts are used up. op
// reports whether its error is transient (rate limits, 5xx).
func retryOnTransient(op func() (transient bool, err error)) error {
	pause := time.Second
	for attempt := 1; attempt <= apiTries; attempt++ {
		transient, err := op()
		if err == nil {
			return nil
		}
		if !transient || attempt == apiTries {
			return err
		}
		time.Sleep(pause)
		pause *= 2
	}
	return nil // unreachable
}
