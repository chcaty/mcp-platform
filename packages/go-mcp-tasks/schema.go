package mcptasks

import "github.com/mcp-platform/mcptasks/internal/taskwire"

// ValidateWire checks the versioned wire contract using names from the pinned
// SDK. V2 protocol shapes use canonical JSON Schema; SDK-only helpers and V1
// retain SDK acceptance rules, without Zod's property-stripping transform.
// Generation is "v1" (2025-11-25) or "v2" (2026-07-28).
func ValidateWire(generation, name string, value any) error {
	return taskwire.Validate(generation, name, value)
}

func WireSchemaNames(generation string) ([]string, error) {
	return taskwire.SchemaNames(generation)
}
