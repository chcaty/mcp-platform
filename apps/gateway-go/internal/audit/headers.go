package audit

import (
	"regexp"
	"strconv"
	"strings"
)

var sensitiveHeaderRe = regexp.MustCompile(`(?i)auth|token|cookie|secret|password|passwd|api[-_]?key|signature|credential|session[-_]?id`)

// RedactHeaders returns a copy of the headers with sensitive values masked.
func RedactHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	result := make(map[string]string, len(headers))
	for name, value := range headers {
		result[name] = redactValue(name, value)
	}
	return result
}

func redactValue(name, value string) string {
	if sensitiveHeaderRe.MatchString(name) || isJWT(value) {
		scheme := ""
		lower := strings.ToLower(value)
		for _, prefix := range []string{"bearer ", "basic ", "digest "} {
			if strings.HasPrefix(lower, prefix) {
				scheme = value[:len(prefix)]
				break
			}
		}
		if scheme != "" {
			return scheme + "[REDACTED; length=" + strconv.Itoa(len(value)) + "]"
		}
		return "[REDACTED; length=" + strconv.Itoa(len(value)) + "]"
	}
	return value
}

func isJWT(value string) bool {
	return len(value) > 20 && value[0] == 'e' && value[1] == 'y' && value[2] == 'J'
}
