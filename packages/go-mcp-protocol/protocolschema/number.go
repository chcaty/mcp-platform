package protocolschema

import (
	"encoding/json"
	"math"
)

// SafeInteger uses the JSON numeric representation, matching a JavaScript
// safe integer while accepting every Go numeric type and json.Number.
// Null, strings, non-finite numbers, fractions, and unsafe integers fail.
func SafeInteger(value any) (int64, bool) {
	encoded, err := json.Marshal(value)
	if err != nil || string(encoded) == "null" {
		return 0, false
	}
	var number float64
	if err := json.Unmarshal(encoded, &number); err != nil {
		return 0, false
	}
	const maxSafeInteger = 1<<53 - 1
	if math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < -maxSafeInteger || number > maxSafeInteger {
		return 0, false
	}
	return int64(number), true
}
