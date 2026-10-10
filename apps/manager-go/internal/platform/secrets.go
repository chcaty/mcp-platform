// Package platform holds cross-cutting Manager helpers that every other
// package depends on: secret resolution, keyed serialisation, port probing,
// HTTP helpers and hosting-mode detection.
package platform

import (
	"strings"

	"github.com/mcp-platform/contracts/secretref"
)

// ReadSecret resolves a platform secret reference:
//
//   - `env:NAME` reads the environment variable NAME;
//   - `file:/absolute/path` reads the file at that path;
//   - a bare absolute path is shorthand for `file:`;
//   - a plain name reads the environment variable first, then /run/secrets/<name>.
//
// Mirrors the removed apps/manager/src/secrets.ts.
//
// The rules live in packages/go-contracts/secretref so the Manager and the
// Gateway cannot resolve the same reference differently; this wrapper keeps the
// Manager's existing call sites.
func ReadSecret(reference string) (string, error) {
	return secretref.Read(reference)
}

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
