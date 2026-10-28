package taskstore

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestMemoryTaskResultsAreDetachedAtEveryBoundary(t *testing.T) {
	s := NewMemory()
	record := newRecord(t, "task", "server", contracts.TaskStatusWorking)
	input := map[string]any{"items": []any{map[string]any{"value": "original"}}}
	record.Result = input
	if err := s.Set(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	input["items"].([]any)[0].(map[string]any)["value"] = "changed by caller"
	assertResult := func(want string) {
		t.Helper()
		got, err := s.Get(t.Context(), "task", "server")
		if err != nil || got == nil {
			t.Fatalf("Get=%+v, %v", got, err)
		}
		result := got.Result.(map[string]any)
		if actual := result["items"].([]any)[0].(map[string]any)["value"]; actual != want {
			t.Fatalf("stored nested result=%v, want %s", actual, want)
		}
		result["items"].([]any)[0].(map[string]any)["value"] = "changed through Get"
	}
	assertResult("original")
	assertResult("original")
	update := map[string]any{"items": []any{map[string]any{"value": "updated"}}}
	if err := s.UpdateStatus(t.Context(), "task", "server", Update{Status: contracts.TaskStatusCompleted, Result: update}); err != nil {
		t.Fatal(err)
	}
	update["items"].([]any)[0].(map[string]any)["value"] = "changed after update"
	assertResult("updated")
	assertResult("updated")
}

func TestTaskStoresRejectUnencodableResultsBeforeMutation(t *testing.T) {
	for _, test := range []struct {
		name   string
		result any
	}{
		{"non-finite number", math.NaN()},
		{"channel", make(chan int)},
		{"nested function", map[string]any{"bad": func() {}}},
		{"malformed raw JSON", json.RawMessage("not JSON")},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := test.result
			s := NewMemory()
			record := newRecord(t, "task", "server", contracts.TaskStatusWorking)
			record.Result = map[string]any{"value": "original"}
			if err := s.Set(t.Context(), record); err != nil {
				t.Fatal(err)
			}
			invalid := *record
			invalid.Result = result
			if err := s.Set(t.Context(), &invalid); err == nil {
				t.Fatal("Set accepted an unencodable result")
			}
			if err := s.UpdateStatus(t.Context(), "task", "server", Update{Status: contracts.TaskStatusCompleted, Result: result}); err == nil {
				t.Fatal("UpdateStatus accepted an unencodable result")
			}
			got, err := s.Get(t.Context(), "task", "server")
			if err != nil || got.Status != contracts.TaskStatusWorking || got.Result.(map[string]any)["value"] != "original" {
				t.Fatalf("rejected result changed stored task: %+v, %v", got, err)
			}
			// No connection exists: validation must reject before reaching SQL.
			rejectWithoutDatabase(t, func() error {
				return (&Postgres{}).Set(t.Context(), &contracts.TaskRecord{OwnerHash: strings.Repeat("00", 32), Result: result})
			})
			rejectWithoutDatabase(t, func() error {
				return (&Postgres{}).UpdateStatus(t.Context(), "task", "server", Update{Status: contracts.TaskStatusCompleted, Result: result})
			})
		})
	}
}

func TestMemoryResultReadersCanMutateTheirOwnSnapshots(t *testing.T) {
	s := NewMemory()
	record := newRecord(t, "task", "server", contracts.TaskStatusCompleted)
	record.Result = map[string]any{"nested": map[string]any{"value": "original"}}
	if err := s.Set(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			for range 50 {
				got, err := s.Get(t.Context(), "task", "server")
				if err != nil || got == nil {
					t.Errorf("Get=%+v,%v", got, err)
					return
				}
				nested := got.Result.(map[string]any)["nested"].(map[string]any)
				if nested["value"] != "original" {
					t.Error("another reader changed this snapshot")
					return
				}
				nested["value"] = "reader-owned"
			}
		})
	}
	workers.Wait()
}

func BenchmarkMemoryTaskResultGet(b *testing.B) {
	s := NewMemory()
	record := &contracts.TaskRecord{
		TaskID: "task", SourceServerID: "server", Status: contracts.TaskStatusCompleted,
		ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		Result:    map[string]any{"payload": strings.Repeat("x", 1<<20)},
	}
	if err := s.Set(b.Context(), record); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(1 << 20)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := s.Get(b.Context(), "task", "server"); err != nil {
			b.Fatal(err)
		}
	}
}

func rejectWithoutDatabase(t *testing.T, operation func() error) {
	t.Helper()
	defer func() {
		if value := recover(); value != nil {
			t.Errorf("unencodable result reached the database: %v", value)
		}
	}()
	if err := operation(); err == nil {
		t.Error("unencodable result was silently accepted")
	}
}

func TestMemoryResultMatchesJSONStorageRepresentation(t *testing.T) {
	s := NewMemory()
	record := newRecord(t, "task", "server", contracts.TaskStatusCompleted)
	record.Result = map[string]any{"items": []any{true, "value", 42}, "extension": map[string]any{"unknown": nil}}
	if err := s.Set(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(t.Context(), "task", "server")
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal(record.Result)
	gotJSON, _ := json.Marshal(got.Result)
	if string(wantJSON) != string(gotJSON) {
		t.Fatalf("result JSON changed: %s != %s", gotJSON, wantJSON)
	}
}
