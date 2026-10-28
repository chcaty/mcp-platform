package buildkit

import (
	"slices"
)

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func logSink(onLog func(string)) func(string) {
	if onLog == nil {
		return func(string) {}
	}
	return onLog
}
