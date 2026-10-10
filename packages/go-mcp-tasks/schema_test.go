package mcptasks

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOfficialSchemaAcceptance(t *testing.T) {
	data, err := os.ReadFile("testdata/upstream-schema-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Commit string
		Cases  []struct {
			Generation, Schema, Label string
			Value                     any
			Valid                     bool
		}
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Commit != "899c1bbc869567670093face3591b39c28ce3219" {
		t.Fatal("unexpected upstream commit", snapshot.Commit)
	}
	covered := map[string]map[string]bool{"v1": {}, "v2": {}}
	for _, test := range snapshot.Cases {
		t.Run(test.Generation+"/"+test.Schema+"/"+test.Label, func(t *testing.T) {
			err := ValidateWire(test.Generation, test.Schema, test.Value)
			if (err == nil) != test.Valid {
				t.Fatalf("valid=%v, official=%v: %v", err == nil, test.Valid, err)
			}
		})
		covered[test.Generation][test.Schema] = true
	}
	for generation, expected := range map[string]int{"v1": 26, "v2": 39} {
		names, err := WireSchemaNames(generation)
		if err != nil {
			t.Fatal(err)
		}
		if len(names) != expected {
			t.Fatalf("%s schemas=%d, want %d", generation, len(names), expected)
		}
		for _, name := range names {
			if !covered[generation][name] {
				t.Errorf("no official acceptance cases for %s/%s", generation, name)
			}
		}
	}
}
