// Package sni parses the server name and ALPN out of a TLS
// ClientHello without terminating TLS, mirroring
// crates/opentunnel-server/src/sni.rs line by line.
package sni

import (
	"strings"
)

// ClientHelloLimit is the number of bytes read while looking for a
// complete ClientHello before giving up (upstream CLIENT_HELLO_LIMIT).
const ClientHelloLimit = 64 * 1024

// Kind is what a Hello parse attempt concluded.
type Kind int

const (
	// Incomplete: more bytes are needed.
	Incomplete Kind = iota
	// Invalid: the bytes are not a usable ClientHello.
	Invalid
	// Complete: the hello carried a server name.
	Complete
)

// Hello is the result of parsing the bytes of a connection so far.
type Hello struct {
	Kind Kind
	// Reason is why the parse failed (Kind == Invalid); the strings
	// match upstream exactly.
	Reason string
	// ServerName is the SNI, lowercased (Kind == Complete).
	ServerName string
	// ALPN is the first protocol offered, or empty.
	ALPN string
}

func u16At(data []byte, offset int) int {
	return int(data[offset])<<8 | int(data[offset+1])
}

// ParseClientHello parses the TLS records at the start of a
// connection, which may split the ClientHello across records.
func ParseClientHello(data []byte) Hello {
	var p HelloParser
	return p.Parse(data)
}

// HelloParser parses a ClientHello while it arrives: each call takes
// the connection's bytes so far and only looks at the records
// completed since the last call, so a hello trickling in byte by byte
// costs linear work, not quadratic.
type HelloParser struct {
	// recordOffset is where the next record starts.
	recordOffset int
	handshake    []byte
	// handshakeLength, once known, is the ClientHello's 3-byte length.
	handshakeLength int
	haveLength      bool
}

// Parse inspects data, which must start with the bytes given to the
// previous calls.
func (p *HelloParser) Parse(data []byte) Hello {
	for {
		if p.haveLength && len(p.handshake) >= p.handshakeLength+4 {
			return parseHelloBody(p.handshake[4 : p.handshakeLength+4])
		}
		offset := p.recordOffset
		if len(data)-offset < 5 {
			return Hello{Kind: Incomplete}
		}
		if data[offset] != 0x16 {
			return Hello{Kind: Invalid, Reason: "expected TLS handshake record"}
		}
		recordLength := u16At(data, offset+3)
		if len(data)-offset-5 < recordLength {
			return Hello{Kind: Incomplete}
		}
		start := offset + 5
		p.handshake = append(p.handshake, data[start:start+recordLength]...)
		p.recordOffset = start + recordLength
		if len(p.handshake) >= 4 {
			if p.handshake[0] != 0x01 {
				return Hello{Kind: Invalid, Reason: "expected TLS ClientHello"}
			}
			if !p.haveLength {
				p.handshakeLength = int(p.handshake[1])<<16 | int(p.handshake[2])<<8 | int(p.handshake[3])
				p.haveLength = true
			}
		}
	}
}

// parseHelloBody reads the SNI and ALPN extensions from the
// ClientHello's body, exactly as upstream parse_hello_body does.
func parseHelloBody(hello []byte) Hello {
	if len(hello) < 35 {
		return Hello{Kind: Invalid, Reason: "truncated ClientHello"}
	}
	offset := 2 + 32
	sessionLength := int(hello[offset])
	offset += 1 + sessionLength
	if offset+2 > len(hello) {
		return Hello{Kind: Invalid, Reason: "invalid session"}
	}
	cipherLength := u16At(hello, offset)
	offset += 2 + cipherLength
	if offset >= len(hello) {
		return Hello{Kind: Invalid, Reason: "invalid cipher suites"}
	}
	compressionLength := int(hello[offset])
	offset += 1 + compressionLength
	if offset == len(hello) {
		return Hello{Kind: Invalid, Reason: "ClientHello has no SNI"}
	}
	if offset+2 > len(hello) {
		return Hello{Kind: Invalid, Reason: "invalid extensions"}
	}
	extensionsLength := u16At(hello, offset)
	offset += 2
	extensionsEnd := offset + extensionsLength
	if extensionsEnd > len(hello) {
		return Hello{Kind: Invalid, Reason: "truncated extensions"}
	}

	serverName := ""
	alpn := ""
	for offset+4 <= extensionsEnd {
		kind := u16At(hello, offset)
		length := u16At(hello, offset+2)
		offset += 4
		end := offset + length
		if end > extensionsEnd {
			return Hello{Kind: Invalid, Reason: "truncated extension"}
		}
		if kind == 0 && length >= 5 {
			listEnd := end
			if candidate := offset + 2 + u16At(hello, offset); candidate < listEnd {
				listEnd = candidate
			}
			nameOffset := offset + 2
			for nameOffset+3 <= listEnd {
				nameType := hello[nameOffset]
				nameLength := u16At(hello, nameOffset+1)
				nameOffset += 3
				if nameOffset+nameLength > listEnd {
					break
				}
				if nameType == 0 {
					serverName = string(hello[nameOffset : nameOffset+nameLength])
					break
				}
				nameOffset += nameLength
			}
		} else if kind == 16 && length >= 3 {
			listEnd := end
			if candidate := offset + 2 + u16At(hello, offset); candidate < listEnd {
				listEnd = candidate
			}
			protocolLength := int(hello[offset+2])
			if offset+3+protocolLength <= listEnd {
				alpn = string(hello[offset+3 : offset+3+protocolLength])
			}
		}
		offset = end
	}

	if serverName == "" {
		return Hello{Kind: Invalid, Reason: "ClientHello has no SNI"}
	}
	return Hello{Kind: Complete, ServerName: strings.ToLower(serverName), ALPN: alpn}
}
