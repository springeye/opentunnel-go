package tunnel

import (
	"encoding/json"
	"os"
	"testing"
)

// The spec/vectors/names.json vectors, copied verbatim from the
// upstream repository (branch dev).

type vectorCase struct {
	Value string `json:"value"`
	Valid bool   `json:"valid"`
}

type nameVectors struct {
	Route   []vectorCase `json:"route"`
	Profile []vectorCase `json:"profile"`
	Target  []vectorCase `json:"target"`
}

func loadNameVectors(t *testing.T) nameVectors {
	t.Helper()
	data, err := os.ReadFile("../../spec/vectors/names.json")
	if err != nil {
		t.Fatalf("read names.json: %v", err)
	}
	var vectors nameVectors
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatalf("decode names.json: %v", err)
	}
	return vectors
}

func TestNamesVectorsRoute(t *testing.T) {
	for _, c := range loadNameVectors(t).Route {
		if got := IsValidRoute(c.Value); got != c.Valid {
			t.Errorf("IsValidRoute(%q) = %v, want %v", c.Value, got, c.Valid)
		}
	}
}

func TestNamesVectorsProfile(t *testing.T) {
	for _, c := range loadNameVectors(t).Profile {
		if got := IsValidProfile(c.Value); got != c.Valid {
			t.Errorf("IsValidProfile(%q) = %v, want %v", c.Value, got, c.Valid)
		}
	}
}

func TestNamesVectorsTarget(t *testing.T) {
	for _, c := range loadNameVectors(t).Target {
		_, got := ParseTarget(c.Value)
		if got != c.Valid {
			t.Errorf("ParseTarget(%q) ok = %v, want %v", c.Value, got, c.Valid)
		}
	}
}
