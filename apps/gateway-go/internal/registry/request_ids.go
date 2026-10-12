package registry

import (
	"encoding/json"
	"math"
	"strconv"
)

// jsonRPCIDsEqual reports whether a response id is the one that was sent.
//
// JSON-RPC ids are a string, a number or null, and the two sides have to agree on
// the type as well as the value: the string "1" is not the number 1. The previous
// implementation compared fmt.Sprintf("%v") renderings, so a downstream that
// echoed a differently-typed id was accepted as the answer to the request.
//
// The SDK hands back nil, string or int64 from ID.Raw() (its MakeID coerces
// numeric ids to int64); callers here pass nil, string, int or a decoded float64.
// Both sides are normalised onto JSON's three id shapes first.
func jsonRPCIDsEqual(got, want any) bool {
	gotKind, gotValue := jsonIDShape(got)
	wantKind, wantValue := jsonIDShape(want)
	return gotKind == wantKind && gotValue == wantValue
}

// jsonIDShape normalises an id onto (kind, canonical value), where kind is
// "null", "string" or "number". A value of any other type cannot be a JSON-RPC
// id, so it matches nothing.
//
// A numeric id is canonicalised into the one shape both sides can agree on: an
// integral number becomes the exact int64 decimal the SDK's MakeID derives from
// it (int64(v)), with no magnitude cutoff; a fractional number keeps the
// shortest faithful rendering.
func jsonIDShape(value any) (kind, canonical string) {
	switch typed := value.(type) {
	case nil:
		return "null", ""
	case string:
		return "string", typed
	case int:
		return "number", strconv.FormatInt(int64(typed), 10)
	case int64:
		return "number", strconv.FormatInt(typed, 10)
	case float64:
		// An integral number is the same id however the caller spelled it, and
		// both sides have to render it identically. The response side is an
		// int64: MakeID coerces every numeric id with `int64(v)`, and the request
		// itself is written from that int64. So the canonical form is the exact
		// int64 rendering. The old code used it only below an arbitrary 2^62
		// cutoff and sent everything above through 'g', which produced "5e+18"
		// for an id the SDK carried as 5000000000000000000 — the response was
		// skipped as a mismatch and the call spun until its deadline.
		//
		// `strconv.FormatFloat(typed, 'f', -1, 64)` is NOT an equivalent fix:
		// prec -1 keeps the *shortest* digits that round-trip, so 2^62 renders
		// as 4611686018427388000 while the id on the wire is exactly
		// 4611686018427387904, and it matches only for values whose shortest
		// decimal happens to be the exact integer (5e18 does, 2^62 does not).
		// See TestLargeIntegralIDComparesAcrossShapes.
		if typed == math.Trunc(typed) {
			// The range check avoids the implementation-defined float→int64
			// conversion outside int64; the bounds are exactly representable, so
			// a value equal to 2^63 is excluded rather than wrapping.
			if typed >= -(1<<63) && typed < 1<<63 {
				return "number", strconv.FormatInt(int64(typed), 10)
			}
			// Beyond int64 no response can match anyway (the SDK's coercion has
			// no int64 to derive); keep a faithful rendering rather than wrap.
			return "number", strconv.FormatFloat(typed, 'f', -1, 64)
		}
		// A fractional number has no integer form, and the SDK does not coerce
		// it. Keep the shortest rendering, so non-integral ids compare exactly
		// as they did before.
		return "number", strconv.FormatFloat(typed, 'g', -1, 64)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return "invalid", ""
		}
		return jsonIDShape(parsed)
	}
	return "invalid", ""
}
