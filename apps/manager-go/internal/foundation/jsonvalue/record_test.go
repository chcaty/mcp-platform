package jsonvalue

import (
	"testing"
)

func TestStringRecordValidation(t *testing.T) {
	record, ok := StringRecord(map[string]any{"A": "1", "B": "2"})
	if !ok || record["A"] != "1" || record["B"] != "2" {
		t.Fatalf("record = %#v ok=%v, want both entries", record, ok)
	}
	if _, ok := StringRecord(map[string]any{"A": 1}); ok {
		t.Fatal("non-string value accepted")
	}
	if _, ok := StringRecord(map[string]any{"": "1"}); ok {
		t.Fatal("empty key accepted")
	}
	if _, ok := StringRecord([]any{"1"}); ok {
		t.Fatal("array accepted")
	}
	if _, ok := StringRecord(nil); ok {
		t.Fatal("nil accepted")
	}
}
