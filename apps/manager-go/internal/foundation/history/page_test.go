package history

import (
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
