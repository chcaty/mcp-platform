package history

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestPageMatchesSortedFilteredWindow(t *testing.T) {
	items := map[string]int{"a": 8, "b": 5, "c": 3, "d": 9, "e": 1, "f": 7, "g": 2}
	sorted := []int{9, 7, 5, 3, 1}
	for limit := 1; limit <= 8; limit++ {
		for offset := 0; offset <= 8; offset++ {
			got := Page(items, limit, offset, func(value int) bool { return value%2 == 1 }, func(left, right int) bool { return left > right })
			start := min(offset, len(sorted))
			end := min(start+limit, len(sorted))
			if !reflect.DeepEqual(got, sorted[start:end]) {
				t.Fatalf("limit %d offset %d = %v, want %v", limit, offset, got, sorted[start:end])
			}
		}
	}
}

func TestPageContextStopsBeforeReadingCanceledHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	page, err := PageContext(ctx, map[string]int{"one": 1}, 1, 0, func(int) bool {
		t.Fatal("canceled history evaluated authorization")
		return true
	}, func(a, b int) bool { return a > b })
	if !errors.Is(err, context.Canceled) || page != nil {
		t.Fatalf("PageContext = %v, %v", page, err)
	}
}

func TestPageContextStopsDuringHistoryScan(t *testing.T) {
	for _, included := range []bool{true, false} {
		t.Run(map[bool]string{true: "included", false: "denied"}[included], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			visited := 0
			page, err := PageContext(ctx, map[string]int{"one": 1, "two": 2, "three": 3}, 1, 0, func(int) bool {
				visited++
				cancel()
				return included
			}, func(a, b int) bool { return a > b })
			if !errors.Is(err, context.Canceled) || page != nil || visited != 1 {
				t.Fatalf("canceled scan = %v, %v, visited=%d", page, err, visited)
			}
		})
	}
}

func TestPageContextChecksCancellationOnEmptyHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if page, err := PageContext(ctx, map[string]int{}, 1, 0, nil, nil); !errors.Is(err, context.Canceled) || page != nil {
		t.Fatalf("empty canceled page = %v, %v", page, err)
	}
}
