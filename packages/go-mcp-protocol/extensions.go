package mcpprotocol

import (
	"encoding/json"
	"sort"
	"strings"
)

// ExtensionDeclarationIssue describes a malformed generic MCP capability.
// Extension-specific settings are checked by their respective Go packages.
type ExtensionDeclarationIssue struct {
	ID      string
	Code    string
	Message string
}

// InspectExtensionDeclarations checks the shared extensions envelope while
// preserving unknown extension identifiers and settings for forward compatibility.
func InspectExtensionDeclarations(capabilities map[string]any) []ExtensionDeclarationIssue {
	raw, present := capabilities["extensions"]
	if !present {
		return nil
	}
	extensions, ok := raw.(map[string]any)
	if !ok {
		return []ExtensionDeclarationIssue{{Code: "extensions-object", Message: "capabilities.extensions must be an object"}}
	}
	ids := make([]string, 0, len(extensions))
	for id := range extensions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var issues []ExtensionDeclarationIssue
	for _, id := range ids {
		if !validExtensionID(id) {
			issues = append(issues, ExtensionDeclarationIssue{
				ID: id, Code: "extension-id", Message: "extension identifier must have vendor/name form: " + id,
			})
		}
		settings, ok := extensions[id].(map[string]any)
		_, jsonErr := json.Marshal(settings)
		if !ok || settings == nil || jsonErr != nil {
			issues = append(issues, ExtensionDeclarationIssue{
				ID: id, Code: "extension-settings", Message: "extension settings must be an object: " + id,
			})
		}
	}
	return issues
}

// Extension identifiers follow the prefixed _meta key syntax, with a
// mandatory prefix. Like MetaObject names, the name may be empty.
func validExtensionID(id string) bool {
	prefix, name, found := strings.Cut(id, "/")
	if !found || prefix == "" || strings.Contains(name, "/") {
		return false
	}
	for _, label := range strings.Split(prefix, ".") {
		if len(label) == 0 || !asciiLetter(label[0]) || !asciiLetterOrDigit(label[len(label)-1]) {
			return false
		}
		for i := 1; i < len(label)-1; i++ {
			if !asciiLetterOrDigit(label[i]) && label[i] != '-' {
				return false
			}
		}
	}
	if name == "" {
		return true
	}
	if !asciiLetterOrDigit(name[0]) || !asciiLetterOrDigit(name[len(name)-1]) {
		return false
	}
	for i := 1; i < len(name)-1; i++ {
		if !asciiLetterOrDigit(name[i]) && name[i] != '-' && name[i] != '_' && name[i] != '.' {
			return false
		}
	}
	return true
}

func asciiLetter(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z'
}

func asciiLetterOrDigit(value byte) bool {
	return asciiLetter(value) || value >= '0' && value <= '9'
}
