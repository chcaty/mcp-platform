package mcptasks

import "github.com/mcp-platform/mcptasks/internal/taskwire"

// ValidateWire checks any exported official V1 or V2 schema. Generation is
// "v1" (2025-11-25) or "v2" (2026-07-28); name is returned by WireSchemaNames.
// This validates acceptance and does not apply Zod's property-stripping transform.
func ValidateWire(generation, name string, value any) error {
	return taskwire.Validate(generation, name, value)
}

func WireSchemaNames(generation string) ([]string, error) {
	return taskwire.SchemaNames(generation)
}
