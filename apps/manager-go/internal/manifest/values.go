package manifest

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
)

func asRecord(value any, issuePath string, issues *[]Issue) (map[string]any, bool) {
	if value == nil {
		*issues = append(*issues, Issue{Path: issuePath, Message: "expected an object"})
		return nil, false
	}
	object, ok := value.(map[string]any)
	if !ok {
		*issues = append(*issues, Issue{Path: issuePath, Message: "expected an object"})
		return nil, false
	}
	return object, true
}

// recordField reads an optional nested object.
func recordField(record map[string]any, key, issuePath string, issues *[]Issue) (map[string]any, bool) {
	value, present := record[key]
	if !present {
		return nil, false
	}
	return asRecord(value, issuePath, issues)
}

// optionalStringField reads a non-empty string field.
func optionalStringField(record map[string]any, key, issuePath string, issues *[]Issue, label string) (string, bool) {
	value, present := record[key]
	if !present {
		return "", false
	}
	text, ok := value.(string)
	if ok && strings.TrimSpace(text) != "" {
		return text, true
	}
	*issues = append(*issues, Issue{Path: issuePath, Message: label + " must be a non-empty string"})
	return "", false
}

// stringMapField reads a map of environment-style string values.
func stringMapField(record map[string]any, key, issuePath string, issues *[]Issue, label string) map[string]string {
	value, present := record[key]
	if !present {
		return nil
	}
	object, ok := asRecord(value, issuePath, issues)
	if !ok {
		return nil
	}
	result := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(object)) {
		if !envKeyPattern.MatchString(name) {
			*issues = append(*issues, Issue{Path: issuePath + "." + name, Message: "invalid " + label + " name"})
			continue
		}
		text, ok := object[name].(string)
		if !ok {
			*issues = append(*issues, Issue{Path: issuePath + "." + name, Message: label + " value must be a string"})
			continue
		}
		result[name] = text
	}
	return result
}

// stringListField reads a list of non-empty strings.
func stringListField(record map[string]any, key, issuePath string, issues *[]Issue, label string) []string {
	value, present := record[key]
	if !present {
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		*issues = append(*issues, Issue{Path: issuePath, Message: label + " must be a list of non-empty strings"})
		return nil
	}
	result := []string{}
	for index, item := range items {
		text, ok := item.(string)
		if !ok || strings.TrimSpace(text) == "" {
			*issues = append(*issues, Issue{
				Path:    fmt.Sprintf("%s[%d]", issuePath, index),
				Message: label + " item must be a non-empty string",
			})
			continue
		}
		result = append(result, text)
	}
	return result
}

// asNumber converts a decoded YAML/JSON number.
func asNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case uint64:
		return float64(typed), true
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	default:
		return 0, false
	}
}

// asInteger converts a decoded value that must be an exact integer.
func asInteger(value any) (int, bool) {
	number, ok := asNumber(value)
	if !ok || !isFinite(number) || number != math.Trunc(number) {
		return 0, false
	}
	if number < math.MinInt32 || number > math.MaxInt32 {
		return 0, false
	}
	return int(number), true
}

// isFinite reports whether a float is neither NaN nor infinite.
func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
