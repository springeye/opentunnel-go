// The spec/vectors control.json and frames.json vectors, from
// opentunnel-upstream/spec/vectors.
package bridge

import (
	"embed"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"
)

// The upstream vectors, copied from opentunnel-upstream/spec/vectors.
//
//go:embed vectors
var vectors embed.FS

func readVectors(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	raw, err := vectors.ReadFile("vectors/control.json")
	if err != nil {
		t.Fatalf("read control.json: %v", err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatalf("parse control.json: %v", err)
	}
	return all
}

func TestClientControlVectors(t *testing.T) {
	all := readVectors(t)
	var clients []map[string]any
	if err := json.Unmarshal(all["client"], &clients); err != nil {
		t.Fatal(err)
	}
	for _, vector := range clients {
		b, err := json.Marshal(vector)
		if err != nil {
			t.Fatal(err)
		}
		kind, fields, ok := decodeControl(b)
		if !ok {
			t.Errorf("vector %v: expected to decode", vector)
			continue
		}
		switch kind {
		case "attach":
			var token string
			json.Unmarshal(fields["token"], &token)
			if token != "tok_123" {
				t.Errorf("attach token = %q", token)
			}
			var routes []string
			json.Unmarshal(fields["routes"], &routes)
			if !reflect.DeepEqual(routes, []string{"@", "api"}) {
				t.Errorf("attach routes = %v", routes)
			}
			var client struct {
				Version  string `json:"version"`
				MaxConns uint64 `json:"max_conns"`
			}
			json.Unmarshal(fields["client"], &client)
			if client.Version != "0.1.0" || client.MaxConns != 256 {
				t.Errorf("attach client = %+v", client)
			}
		case "ping":
			conn, ok := parseConnField(fields["time_sent"])
			_ = conn
			_ = ok
			var value float64
			if err := json.Unmarshal(fields["time_sent"], &value); err != nil || value != 1700000000000 {
				t.Errorf("ping time_sent parse: %v %v", value, err)
			}
		case "end":
			conn, ok := parseConnField(fields["conn"])
			if !ok || conn != 7 {
				t.Errorf("end conn = %d %v", conn, ok)
			}
		case "pong":
			var value float64
			if err := json.Unmarshal(fields["time_sent"], &value); err != nil || value != 1700000000000 {
				t.Errorf("pong time_sent parse: %v %v", value, err)
			}
		case "reset":
			conn, ok := parseConnField(fields["conn"])
			if !ok || conn != 4294967295 {
				t.Errorf("reset conn = %d %v", conn, ok)
			}
			var code string
			json.Unmarshal(fields["code"], &code)
			if code != "unknown_route" {
				t.Errorf("reset code = %q", code)
			}
		default:
			t.Errorf("vector %v: unexpected kind %q", vector, kind)
		}
	}
}

func TestServerControlVectors(t *testing.T) {
	all := readVectors(t)
	var servers []map[string]any
	if err := json.Unmarshal(all["server"], &servers); err != nil {
		t.Fatal(err)
	}
	built := map[string][]byte{
		"attached": attachedMessage{Type: "attached", Session: "sess_1",
			Routes: []string{"api"}, HeartbeatMS: 15000, IdleTimeoutMS: 45000}.json(),
		"attach_error": attachErrorMessage{Type: "attach_error", Code: "bad_token"}.json(),
		"open": openMessage{Type: "open", Conn: 1, Peer: "203.0.113.9",
			SNI: "api.demo.opentunnel.xyz", ALPN: "h2,http/1.1"}.json(),
		"ping":  pingMessage{Type: "ping", TimeSent: 1700000000000}.json(),
		"pong":  pongMessage{Type: "pong", TimeSent: json.RawMessage("1700000000000")}.json(),
		"drain": drainMessage{Type: "drain", Reason: "deploy"}.json(),
		"end":   endMessage{Type: "end", Conn: 1}.json(),
		"reset": resetMessage{Type: "reset", Conn: 1, Code: "client_io_error"}.json(),
	}
	seen := 0
	for _, vector := range servers {
		kind, _ := vector["type"].(string)
		want, present := built[kind]
		if !present {
			t.Errorf("no builder for server message type %q", kind)
			continue
		}
		seen++
		var builtValue map[string]any
		if err := json.Unmarshal(want, &builtValue); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(builtValue, vector) {
			t.Errorf("server message %q: got %s, want %s", kind, want, vector)
		}
	}
	if seen != len(built) {
		t.Errorf("vectors covered %d of %d server message kinds", seen, len(built))
	}
}

func TestIgnoredControlVectors(t *testing.T) {
	all := readVectors(t)
	var ignored []map[string]any
	if err := json.Unmarshal(all["ignored"], &ignored); err != nil {
		t.Fatal(err)
	}
	for _, vector := range ignored {
		b, err := json.Marshal(vector)
		if err != nil {
			t.Fatal(err)
		}
		kind, _, ok := decodeControl(b)
		if !ok {
			t.Errorf("vector %v: expected to decode as an object", vector)
			continue
		}
		// Unknown types are ignored after attach (upstream
		// handle_control's fall-through).
		if kind != "future_message" {
			t.Errorf("unexpected kind %q", kind)
		}
	}
}

func TestInvalidControlVectors(t *testing.T) {
	all := readVectors(t)
	var invalid []map[string]any
	if err := json.Unmarshal(all["invalid"], &invalid); err != nil {
		t.Fatal(err)
	}
	if len(invalid) == 0 {
		t.Fatal("no invalid vectors")
	}
	for _, vector := range invalid {
		// The invalid vectors are schema-level: what the Go side must
		// honor is conn parsing (u32 range) and required fields. The
		// `{"conn": 1}` vector is invalid for its missing type, which
		// decodeControl rejects below.
		if raw, present := vector["conn"]; present && len(vector) > 1 {
			b, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := parseConnField(b); ok {
				t.Errorf("conn %s: expected rejection", b)
			}
		}
	}
	// A control message without a type is invalid.
	if _, _, ok := decodeControl([]byte(`{"conn": 1}`)); ok {
		t.Error("missing type: expected rejection")
	}
	// `end` without a conn is invalid.
	var end map[string]json.RawMessage
	json.Unmarshal([]byte(`{"type":"end"}`), &end)
	if _, ok := parseConnField(end["conn"]); ok {
		t.Error("end without conn: expected rejection")
	}
}

func TestFrameVectors(t *testing.T) {
	raw, err := vectors.ReadFile("vectors/frames.json")
	if err != nil {
		t.Fatalf("read frames.json: %v", err)
	}
	var vectors []struct {
		Conn    uint32 `json:"conn"`
		Payload string `json:"payload"`
		Frame   string `json:"frame"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatalf("parse frames.json: %v", err)
	}
	for _, vector := range vectors {
		frame, err := hex.DecodeString(vector.Frame)
		if err != nil {
			t.Fatalf("frame hex: %v", err)
		}
		payload, err := hex.DecodeString(vector.Payload)
		if err != nil {
			t.Fatalf("payload hex: %v", err)
		}
		// Build.
		if got := BuildFrame(vector.Conn, payload); !reflect.DeepEqual(got, frame) {
			t.Errorf("conn %d: build = %x, want %s", vector.Conn, got, vector.Frame)
		}
		// Parse.
		conn, gotPayload, ok := ParseFrame(frame)
		if !ok || conn != vector.Conn || !reflect.DeepEqual(gotPayload, payload) {
			t.Errorf("frame %s: parsed conn=%d payload=%x ok=%v", vector.Frame, conn, gotPayload, ok)
		}
	}
	// Fewer than 4 bytes carries no conn ID.
	if _, _, ok := ParseFrame([]byte{0, 0, 0}); ok {
		t.Error("3-byte frame: expected rejection")
	}
}
