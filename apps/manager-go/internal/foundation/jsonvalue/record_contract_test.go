package jsonvalue

import (
	"testing"
)

func TestStringRecord(t *testing.T) {
	record, ok := StringRecord(map[string]any{"A": "1", "B": "2"})
	if !ok || len(record) != 2 {
		t.Fatalf("expected a two-entry record, got %v %v", record, ok)
	}
	if _, ok := StringRecord(map[string]any{"A": 1}); ok {
		t.Fatal("expected a non-string value to be rejected")
	}
	if _, ok := StringRecord([]any{"A"}); ok {
		t.Fatal("expected a non-object to be rejected")
	}
}
