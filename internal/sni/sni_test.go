// Ported test cases from crates/opentunnel-server/src/sni.rs.
package sni

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func u16be(n int) []byte {
	out := make([]byte, 2)
	binary.BigEndian.PutUint16(out, uint16(n))
	return out
}

// clientHello is a minimal ClientHello naming sni and offering alpn,
// in one TLS record (upstream sni.rs tests::client_hello).
func clientHello(sni string, alpn []string) []byte {
	var extensions []byte
	name := []byte(sni)
	names := append([]byte{0}, u16be(len(name))...)
	names = append(names, name...)
	list := append(u16be(len(names)), names...)
	extensions = append(extensions, 0, 0)
	extensions = append(extensions, u16be(len(list))...)
	extensions = append(extensions, list...)
	if len(alpn) > 0 {
		var protocols []byte
		for _, protocol := range alpn {
			protocols = append(protocols, byte(len(protocol)))
			protocols = append(protocols, protocol...)
		}
		body := append(u16be(len(protocols)), protocols...)
		extensions = append(extensions, 0, 16)
		extensions = append(extensions, u16be(len(body))...)
		extensions = append(extensions, body...)
	}
	hello := []byte{3, 3}
	hello = append(hello, make([]byte, 32)...)
	hello = append(hello, 0, 0, 2, 0x13, 1, 1, 0)
	hello = append(hello, u16be(len(extensions))...)
	hello = append(hello, extensions...)
	handshake := append([]byte{1, 0}, u16be(len(hello))...)
	handshake = append(handshake, hello...)
	record := append([]byte{0x16, 3, 1}, u16be(len(handshake))...)
	record = append(record, handshake...)
	return record
}

func TestReadsSNIAndALPN(t *testing.T) {
	hello := clientHello("API.Example.Test", []string{"h2", "http/1.1"})
	got := ParseClientHello(hello)
	if got.Kind != Complete || got.ServerName != "api.example.test" || got.ALPN != "h2" {
		t.Fatalf("got %+v, want Complete{api.example.test, h2}", got)
	}
}

func TestWaitsForMoreBytes(t *testing.T) {
	hello := clientHello("example.test", nil)
	for _, cut := range []int{0, 3, 5, len(hello) - 1} {
		if got := ParseClientHello(hello[:cut]); got.Kind != Incomplete {
			t.Fatalf("cut %d: got %+v, want Incomplete", cut, got)
		}
	}
}

func TestSplitAcrossRecords(t *testing.T) {
	hello := clientHello("split.example.test", []string{"http/1.1"})
	handshake := hello[5:]
	first, second := handshake[:20], handshake[20:]
	var data []byte
	data = append(data, 0x16, 3, 1, 0, byte(len(first)))
	data = append(data, first...)
	data = append(data, 0x16, 3, 1)
	data = append(data, u16be(len(second))...)
	data = append(data, second...)
	got := ParseClientHello(data)
	if got.Kind != Complete || got.ServerName != "split.example.test" || got.ALPN != "http/1.1" {
		t.Fatalf("got %+v", got)
	}
}

func TestByteByByteTrickle(t *testing.T) {
	// Many one-byte records: each call must only look at what is new.
	hello := clientHello("trickle.example.test", []string{"h2"})
	var data []byte
	for _, b := range hello[5:] {
		data = append(data, 0x16, 3, 1, 0, 1, b)
	}
	var parser HelloParser
	for end := 1; end < len(data); end++ {
		if got := parser.Parse(data[:end]); got.Kind != Incomplete {
			t.Fatalf("at %d: got %+v, want Incomplete", end, got)
		}
	}
	if parser.recordOffset != len(data)-6 {
		t.Fatalf("record offset = %d, want %d", parser.recordOffset, len(data)-6)
	}
	got := parser.Parse(data)
	if got.Kind != Complete || got.ServerName != "trickle.example.test" || got.ALPN != "h2" {
		t.Fatalf("got %+v", got)
	}
}

func TestRejectsNonTLSAndMissingSNI(t *testing.T) {
	got := ParseClientHello([]byte("GET / HTTP/1.1\r\n\r\n"))
	if got.Kind != Invalid || got.Reason != "expected TLS handshake record" {
		t.Fatalf("got %+v", got)
	}
	hello := []byte{3, 3}
	hello = append(hello, make([]byte, 32)...)
	hello = append(hello, 0, 0, 2, 0x13, 1, 1, 0)
	handshake := append([]byte{1, 0}, u16be(len(hello))...)
	handshake = append(handshake, hello...)
	record := append([]byte{0x16, 3, 1}, u16be(len(handshake))...)
	record = append(record, handshake...)
	got = ParseClientHello(record)
	if got.Kind != Invalid || got.Reason != "ClientHello has no SNI" {
		t.Fatalf("got %+v", got)
	}
}

func TestRejectsOtherHandshakeMessages(t *testing.T) {
	hello := clientHello("example.test", nil)
	hello[5] = 2
	got := ParseClientHello(hello)
	if got.Kind != Invalid || got.Reason != "expected TLS ClientHello" {
		t.Fatalf("got %+v", got)
	}
}

// TestNeverPanicsOnGarbage mutates every byte of a hello and expects
// no panic, as upstream never_panics_on_garbage does.
func TestNeverPanicsOnGarbage(t *testing.T) {
	hello := clientHello("fuzz.example.test", []string{"h2"})
	for index := 5; index < len(hello); index++ {
		for _, value := range []byte{0, 1, 0x7f, 0xff} {
			mutated := bytes.Clone(hello)
			mutated[index] = value
			_ = ParseClientHello(mutated)
			_ = ParseClientHello(mutated[:index])
		}
	}
}
