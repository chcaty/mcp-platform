package testfixture

import (
	"strings"
)

// isLowerHex reports whether every byte is 0-9a-f.
func IsLowerHex(value string) bool {
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func Digest(char string) string { return "sha256:" + strings.Repeat(char, 64) }
