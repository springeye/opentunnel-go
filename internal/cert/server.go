// The API domain's current certificate, swapped in place when it
// renews (upstream tls.rs ServerCertificate).
package cert

import (
	"crypto/tls"
	"fmt"
	"sync/atomic"
)

// ServerCertificate holds the certificate tls.Server uses for the API
// domain. Install swaps it atomically; ongoing handshakes keep the
// old one, new ones take the new.
type ServerCertificate struct {
	current atomic.Pointer[tls.Certificate]
}

// Install parses chainPEM and keyPEM and makes them current.
func (sc *ServerCertificate) Install(chainPEM, keyPEM string) error {
	pair, err := tls.X509KeyPair([]byte(chainPEM), []byte(keyPEM))
	if err != nil {
		return fmt.Errorf("parse the API domain certificate: %w", err)
	}
	sc.current.Store(&pair)
	return nil
}

// Certificate returns the current certificate, or nil before the
// first Install.
func (sc *ServerCertificate) Certificate() *tls.Certificate {
	return sc.current.Load()
}
