package configvalue

import (
	"strings"
)

// FirstNonEmpty returns the first value that is not blank after trimming, with
// the whitespace removed. It replaces five copies that had drifted into three
// behaviours (two did not trim at all, two returned the untrimmed value): the same
// input produced different results depending on which copy a caller reached.
//
// A caller that needs the value untouched should check it explicitly, so the
// difference is visible at the call site instead of hiding in a helper.
func FirstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
