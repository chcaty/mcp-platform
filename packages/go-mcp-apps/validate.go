package mcpapps

import (
	"bytes"
	"encoding/base64"
	"strings"
)

// ValidateListedResource checks a declaration only when it is present. The
// stable Apps spec permits UI-only resources to be omitted from resources/list
// and recommends, rather than requires, its listed MIME type.
func ValidateListedResource(uri, listedMIME string) []Issue {
	if listedMIME != ResourceMIMEType {
		return []Issue{{"listed-mime", Warning, "listed UI resource MIME differs from the recommended MCP Apps MIME type: " + uri}}
	}
	return nil
}

// ValidateReadResult checks the observable resources/read wire contract. It
// does not claim to validate HTML5 syntax or browser sandbox behavior.
func ValidateReadResult(requestedURI string, result map[string]any) []Issue {
	if !ValidResourceURI(requestedURI) {
		return []Issue{{"read-request-uri", Error, "requested UI resource URI must use ui://"}}
	}
	contents, ok := result["contents"].([]any)
	if !ok || len(contents) == 0 {
		return []Issue{{"read-contents", Error, "resources/read must return a nonempty contents array"}}
	}
	var matched map[string]any
	for _, item := range contents {
		content, ok := item.(map[string]any)
		if ok && content["uri"] == requestedURI {
			matched = content
			break
		}
	}
	if matched == nil {
		return []Issue{{"read-uri", Error, "resources/read must return the exact requested UI resource URI"}}
	}
	issues := validateResourceMeta(matched)
	if matched["mimeType"] != ResourceMIMEType {
		issues = append(issues, Issue{"read-mime", Error, "UI resource content MIME must be " + ResourceMIMEType})
	}
	validContent := false
	if text, ok := matched["text"].(string); ok && strings.TrimSpace(text) != "" {
		validContent = true
	}
	if blob, ok := matched["blob"].(string); ok {
		decoded, err := base64.StdEncoding.DecodeString(blob)
		if err == nil && len(bytes.TrimSpace(decoded)) > 0 {
			validContent = true
		} else {
			issues = append(issues, Issue{"read-blob", Error, "UI resource blob must be nonempty valid base64"})
		}
	}
	if !validContent {
		issues = append(issues, Issue{"read-content", Error, "UI resource must contain nonempty text or base64 blob"})
	}
	return issues
}
