package jsonvalue

import (
	"encoding/json"
)

// Decode re-decodes an already parsed JSON value into a typed target.
//
// It exists because the management API validates request bodies as
// `map[string]any` (that is what the TypeScript handlers did) and then needs the
// typed shape: a marshal/unmarshal round trip is the only correct conversion.
func Decode(value, target any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, target)
}
