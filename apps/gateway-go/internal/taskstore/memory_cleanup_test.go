package taskstore

import (
	"fmt"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestMemoryTaskCleanupIsBatched(t *testing.T) {
	s := NewMemory()
	for i := range 1100 {
		if err := s.Set(t.Context(), &contracts.TaskRecord{TaskID: fmt.Sprint(i), ExpiresAt: time.Now().Add(-time.Hour).Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.Cleanup(t.Context())
	if err != nil || first != 500 {
		t.Fatalf("first batch=%d err=%v", first, err)
	}
	total := first
	for range 3 {
		count, err := s.Cleanup(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		total += count
	}
	if total != 1100 || len(s.records) != 0 {
		t.Fatalf("removed=%d retained=%d", total, len(s.records))
	}
}
