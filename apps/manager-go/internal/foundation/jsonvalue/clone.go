// Package jsonvalue copies and decodes JSON-compatible management data.
package jsonvalue

import (
	"encoding/json"
)

// Clone returns a value that shares no maps, slices or pointers with the
// original, by round-tripping it through JSON.
//
// Every store in the Manager hands out control-plane documents, and a caller
// that edits one in place would change state that is never persisted — and race
// the next writer. The TypeScript implementation used `structuredClone` for
// exactly this; the round trip is the Go equivalent, so it lives in one place
// instead of five.
//
// It reports an error rather than inventing a value: a document that cannot be
// marshalled is one the store could not have persisted either.
func Clone[T any](value T) (T, error) {
	var clone T
	encoded, err := json.Marshal(value)
	if err != nil {
		return clone, err
	}
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return clone, err
	}
	return clone, nil
}
