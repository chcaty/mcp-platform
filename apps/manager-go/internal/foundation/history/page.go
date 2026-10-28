// Package history selects bounded history pages without copying or sorting the
// complete collection. Storage remains document based; mutations are unchanged.
package history

import (
	"container/heap"
	"fmt"
	"sort"
)

const MaxLimit = 1000
const MaxOffset = 10000

func Validate(limit, offset int) error {
	if limit < 1 || limit > MaxLimit || offset < 0 || offset > MaxOffset {
		return fmt.Errorf("history limit must be 1..%d and offset 0..%d", MaxLimit, MaxOffset)
	}
	return nil
}

type selection[T any] struct {
	items []T
	newer func(T, T) bool
}

func (s selection[T]) Len() int           { return len(s.items) }
func (s selection[T]) Less(i, j int) bool { return s.newer(s.items[j], s.items[i]) }
func (s selection[T]) Swap(i, j int)      { s.items[i], s.items[j] = s.items[j], s.items[i] }
func (s *selection[T]) Push(item any)     { s.items = append(s.items, item.(T)) }
func (s *selection[T]) Pop() any {
	last := len(s.items) - 1
	item := s.items[last]
	s.items = s.items[:last]
	return item
}

// Page filters before pagination so inaccessible records cannot consume slots.
// The result aliases input values and must be cloned before exposing it outside
// the store projection. limit and offset must have passed Validate.
func Page[T any](items map[string]T, limit, offset int, include func(T) bool, newer func(T, T) bool) []T {
	selected := &selection[T]{items: make([]T, 0, min(len(items), limit+offset)), newer: newer}
	capacity := limit + offset
	for _, item := range items {
		if !include(item) {
			continue
		}
		if selected.Len() < capacity {
			heap.Push(selected, item)
		} else if newer(item, selected.items[0]) {
			selected.items[0] = item
			heap.Fix(selected, 0)
		}
	}
	sort.Slice(selected.items, func(i, j int) bool { return newer(selected.items[i], selected.items[j]) })
	start := min(offset, len(selected.items))
	return selected.items[start:]
}
