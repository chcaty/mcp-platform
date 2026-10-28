package jsonvalue

// StringRecord reports whether v is a JSON object with non-empty string keys
// and string values.
func StringRecord(v any) (map[string]string, bool) {
	raw, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	result := make(map[string]string, len(raw))
	for key, item := range raw {
		if key == "" {
			return nil, false
		}
		str, ok := item.(string)
		if !ok {
			return nil, false
		}
		result[key] = str
	}
	return result, true
}
