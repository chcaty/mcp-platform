package toolpublication

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/mcp-platform/contracts"
)

// publicationIDPattern mirrors TOOL_PUBLICATION_ID_PATTERN in tool-publications.ts.
var publicationIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// validatePublicationDraft trims and validates every draft entry, rejecting a
// missing field, an invalid id, the reserved platform_ namespace and duplicate
// exposed names. Mirrors validatePublicationDraft in tool-publications.ts.
func validatePublicationDraft(bindings []contracts.ToolPublicationDraftBinding) ([]contracts.ToolPublicationDraftBinding, error) {
	exposedNames := make(map[string]bool, len(bindings))
	validated := make([]contracts.ToolPublicationDraftBinding, 0, len(bindings))
	for index, binding := range bindings {
		exposedName, err := validatePublicationID(binding.ExposedName, fmt.Sprintf("draft[%d].exposedName", index))
		if err != nil {
			return nil, err
		}
		// PlatformCurrentUserToolName lives in the reserved platform_ namespace.
		if strings.HasPrefix(exposedName, "platform_") {
			return nil, fmt.Errorf("draft[%d].exposedName uses the reserved platform_ namespace", index)
		}
		if exposedNames[exposedName] {
			return nil, fmt.Errorf("duplicate exposed tool name: %s", exposedName)
		}
		exposedNames[exposedName] = true
		sourceServerID, err := validatePublicationID(binding.SourceServerID, fmt.Sprintf("draft[%d].sourceServerId", index))
		if err != nil {
			return nil, err
		}
		sourceToolName, err := publicationNonEmpty(binding.SourceToolName, fmt.Sprintf("draft[%d].sourceToolName", index))
		if err != nil {
			return nil, err
		}
		validated = append(validated, contracts.ToolPublicationDraftBinding{
			ExposedName:    exposedName,
			SourceServerID: sourceServerID,
			SourceToolName: sourceToolName,
			Title:          strings.TrimSpace(binding.Title),
			Description:    strings.TrimSpace(binding.Description),
		})
	}
	return validated, nil
}

// publicationNonEmpty trims a required string field.
func publicationNonEmpty(value, field string) (string, error) {
	normalized := strings.TrimSpace(value)
	if normalized == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	return normalized, nil
}

// validatePublicationID trims and pattern-checks an identifier field.
func validatePublicationID(value, field string) (string, error) {
	normalized, err := publicationNonEmpty(value, field)
	if err != nil {
		return "", err
	}
	if !publicationIDPattern.MatchString(normalized) {
		return "", fmt.Errorf("%s must match %s", field, publicationIDPattern.String())
	}
	return normalized, nil
}
