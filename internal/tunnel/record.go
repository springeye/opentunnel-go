package tunnel

import (
	"encoding/json"
	"fmt"
)

// Record and view shapes, matching the Durable Object's StoredTunnel
// JSON (crates/opentunnel-server/src/record.rs) and the
// protocol.md TunnelInfo/CertificateInfo types. Field order in the Go
// structs is the JSON key order; it must not change.

// TunnelState is a tunnel's live state.
type TunnelState string

const (
	StateOffline TunnelState = "offline"
	StateOnline  TunnelState = "online"
)

// TunnelInfo is the tunnel as the API returns it.
type TunnelInfo struct {
	ID            string      `json:"id"`
	Hostname      string      `json:"hostname"`
	State         TunnelState `json:"state"`
	CertificateID string      `json:"certificateID,omitempty"`
}

// Certificate state variants per protocol.md.
const (
	CertStateChallenge = "challenge"
	CertStateIssuing   = "issuing"
	CertStateReady     = "ready"
	CertStateFailed    = "failed"
)

// CertificateState is the tagged union { type: challenge|issuing|ready|failed }.
// Fields beyond Type are populated according to Type.
type CertificateState struct {
	Type        string
	Token       string // challenge
	Key         string // challenge
	Certificate string // ready
	Chain       string // ready
	Expiry      string // ready
	Reason      string // failed
}

// MarshalJSON emits keys in the protocol's order for each variant.
func (s CertificateState) MarshalJSON() ([]byte, error) {
	switch s.Type {
	case CertStateChallenge:
		return json.Marshal(struct {
			Type  string `json:"type"`
			Token string `json:"token"`
			Key   string `json:"key"`
		}{s.Type, s.Token, s.Key})
	case CertStateIssuing:
		return json.Marshal(struct {
			Type string `json:"type"`
		}{s.Type})
	case CertStateReady:
		return json.Marshal(struct {
			Type        string `json:"type"`
			Certificate string `json:"certificate"`
			Chain       string `json:"chain"`
			Expiry      string `json:"expiry"`
		}{s.Type, s.Certificate, s.Chain, s.Expiry})
	case CertStateFailed:
		return json.Marshal(struct {
			Type   string `json:"type"`
			Reason string `json:"reason"`
		}{s.Type, s.Reason})
	default:
		return nil, fmt.Errorf("unknown certificate state type %q", s.Type)
	}
}

// UnmarshalJSON reads any of the four variants.
func (s *CertificateState) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type        string `json:"type"`
		Token       string `json:"token"`
		Key         string `json:"key"`
		Certificate string `json:"certificate"`
		Chain       string `json:"chain"`
		Expiry      string `json:"expiry"`
		Reason      string `json:"reason"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Type = raw.Type
	s.Token, s.Key = raw.Token, raw.Key
	s.Certificate, s.Chain, s.Expiry = raw.Certificate, raw.Chain, raw.Expiry
	s.Reason = raw.Reason
	return nil
}

// CertificateInfo is a tunnel's certificate as the API returns it.
type CertificateInfo struct {
	ID    string           `json:"id"`
	State CertificateState `json:"state"`
}

// Renewal is a certificate renewal issuing alongside the current one.
type Renewal struct {
	CertificateID string `json:"certificateID"`
	StartedAt     string `json:"startedAt"`
}

// StoredTunnel is the stored record. Field names and JSON shape match
// the Durable Object's StoredTunnel, so records exported from the
// upstream Worker import unchanged and export back the same way.
type StoredTunnel struct {
	Version                uint32           `json:"version"`
	ID                     string           `json:"id"`
	Hostname               string           `json:"hostname"`
	State                  TunnelState      `json:"state"`
	CertificateID          string           `json:"certificateID,omitempty"`
	TokenHash              string           `json:"tokenHash"`
	CreatedAt              string           `json:"createdAt"`
	DeletedAt              string           `json:"deletedAt,omitempty"`
	Certificate            *CertificateInfo `json:"certificate,omitempty"`
	CertificateCSR         string           `json:"certificateCsr,omitempty"`
	CertificateIdentifiers []string         `json:"certificateIdentifiers,omitempty"`
	CertificateStartedAt   string           `json:"certificateStartedAt,omitempty"`
	LastConnectedAt        string           `json:"lastConnectedAt,omitempty"`
	Renewal                *Renewal         `json:"renewal,omitempty"`
}

// IsDeleted reports whether the record is a soft-deleted tunnel.
func (t *StoredTunnel) IsDeleted() bool { return t.DeletedAt != "" }

// ReadyExpiry returns the ready certificate's expiry, or "".
func (t *StoredTunnel) ReadyExpiry() string {
	if t.Certificate == nil || t.Certificate.State.Type != CertStateReady {
		return ""
	}
	return t.Certificate.State.Expiry
}

// Issuing reports whether the record's certificate is being issued or
// renewed (the `issuing` derived column; upstream store.rs record_flags).
func (t *StoredTunnel) Issuing() bool {
	if t.Renewal != nil {
		return true
	}
	return t.Certificate != nil && t.Certificate.State.Type == CertStateIssuing
}

// Identifiers returns the certificate's names, defaulting to the tunnel
// hostname.
func (t *StoredTunnel) Identifiers() []string {
	if len(t.CertificateIdentifiers) > 0 {
		return t.CertificateIdentifiers
	}
	return []string{t.Hostname}
}

// MarshalRecord serializes the record for storage, exactly as upstream
// stores serde_json text.
func MarshalRecord(t *StoredTunnel) (string, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// UnmarshalRecord parses a stored record.
func UnmarshalRecord(s string) (*StoredTunnel, error) {
	var t StoredTunnel
	if err := json.Unmarshal([]byte(s), &t); err != nil {
		return nil, err
	}
	return &t, nil
}
