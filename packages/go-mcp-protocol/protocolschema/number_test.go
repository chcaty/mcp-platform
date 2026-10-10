package protocolschema

import (
	"encoding/json"
	"math"
	"testing"
)

func TestSafeIntegerMatchesJSONNumericBoundary(t *testing.T) {
	type milliseconds int32
	for _, value := range []any{int8(10), int16(10), int32(10), int64(10), uint(10), uint64(10), float32(10), float64(10), milliseconds(10), json.Number("1e1")} {
		if got, ok := SafeInteger(value); !ok || got != 10 {
			t.Errorf("%T(%v): %d, %v", value, value, got, ok)
		}
	}
	for _, value := range []any{nil, true, "10", math.NaN(), math.Inf(1), 0.5, uint64(1 << 53), json.Number("1e100")} {
		if _, ok := SafeInteger(value); ok {
			t.Errorf("non-safe integer accepted: %T(%v)", value, value)
		}
	}
}
