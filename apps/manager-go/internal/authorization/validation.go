package authorization

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxMCPIDs = 1000

var mcpIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

func validMCPID(id string) bool { return mcpIDPattern.MatchString(id) }

func normalizeInput(input CreateInput, now time.Time) (CreateInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	if !utf8.ValidString(input.Name) || utf8.RuneCountInString(input.Name) == 0 || utf8.RuneCountInString(input.Name) > 120 || strings.ContainsFunc(input.Name, unicode.IsControl) {
		return CreateInput{}, fmt.Errorf("%w: name must contain 1 to 120 characters without control characters", ErrValidation)
	}
	if len(input.MCPIDs) == 0 || len(input.MCPIDs) > maxMCPIDs {
		return CreateInput{}, fmt.Errorf("%w: mcpIds must contain 1 to %d exact MCP identifiers", ErrValidation, maxMCPIDs)
	}
	ids := make([]string, 0, len(input.MCPIDs))
	for _, id := range input.MCPIDs {
		id = strings.TrimSpace(id)
		if !validMCPID(id) {
			return CreateInput{}, fmt.Errorf("%w: mcpIds contains an invalid MCP identifier", ErrValidation)
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	input.MCPIDs = slices.Compact(ids)
	if len(input.Permissions) == 0 || len(input.Permissions) > 2*maxMCPIDs {
		return CreateInput{}, fmt.Errorf("%w: at least one deploy or publish permission is required", ErrValidation)
	}
	permissions := make([]string, 0, len(input.Permissions))
	for _, permission := range input.Permissions {
		if permission != PermissionDeploy && permission != PermissionPublish {
			return CreateInput{}, fmt.Errorf("%w: permissions must be deploy or publish", ErrValidation)
		}
		permissions = append(permissions, permission)
	}
	slices.Sort(permissions)
	input.Permissions = slices.Compact(permissions)
	if input.ExpiresAt != nil {
		expires := input.ExpiresAt.UTC()
		if !expires.After(now) || expires.Year() > 9999 {
			return CreateInput{}, fmt.Errorf("%w: expiresAt must be a future timestamp", ErrValidation)
		}
		input.ExpiresAt = &expires
	}
	return input, nil
}

func validStoredScope(record Record) bool {
	if len(record.MCPIDs) == 0 || len(record.MCPIDs) > maxMCPIDs || len(record.Permissions) == 0 {
		return false
	}
	for _, id := range record.MCPIDs {
		if !validMCPID(id) {
			return false
		}
	}
	for _, permission := range record.Permissions {
		if permission != PermissionDeploy && permission != PermissionPublish {
			return false
		}
	}
	return true
}
