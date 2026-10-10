package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunJSONSchema2020 checks the official JSON Schema 2020-12 tool fixture.
func RunJSONSchema2020(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/list", map[string]any{}, 4101)
	if err != nil || rpcErrorCode(response.Body) != 0 {
		return []Check{failure("json-schema-2020-12-error", "JsonSchema2020_12Error", "List tool schemas", fmt.Sprintf("transport=%v code=%d", err, rpcErrorCode(response.Body)))}
	}
	tools, _ := objectField(response.Body, "result")["tools"].([]any)
	var schema map[string]any
	for _, item := range tools {
		tool, _ := item.(map[string]any)
		if tool["name"] == "json_schema_2020_12_tool" {
			schema = objectField(tool, "inputSchema")
			break
		}
	}
	checks := []Check{}
	appendCheck := func(id, name, description string, valid bool, detail string, soft bool) {
		check := newCheck(id, name, description, nil)
		if !valid {
			check.Status, check.ErrorMessage = "FAILURE", detail
			if soft && version != "2026-07-28" {
				check.Status = "SKIPPED"
			}
		}
		checks = append(checks, check)
	}
	appendCheck("json-schema-2020-12-tool-found", "JsonSchema2020_12ToolFound", "JSON Schema 2020-12 fixture tool exists", schema != nil, "tool json_schema_2020_12_tool not found", false)
	if schema == nil {
		return checks
	}
	appendCheck("json-schema-2020-12-$schema", "JsonSchema2020_12$Schema", "$schema dialect preserved", schema["$schema"] == "https://json-schema.org/draft/2020-12/schema", "unexpected $schema dialect", false)
	defs := objectField(schema, "$defs")
	address := objectField(defs, "address")
	appendCheck("json-schema-2020-12-$defs", "JsonSchema2020_12$Defs", "$defs.address preserved", len(address) != 0, "$defs.address missing", false)
	appendCheck("json-schema-2020-12-additionalProperties", "JsonSchema2020_12AdditionalProperties", "additionalProperties false preserved", schema["additionalProperties"] == false, "additionalProperties false missing", false)
	allOf, _ := schema["allOf"].([]any)
	composition := false
	for _, item := range allOf {
		if entry, ok := item.(map[string]any); ok {
			_, composition = entry["anyOf"].([]any)
			if composition {
				break
			}
		}
	}
	appendCheck("sep-2106-composition-keywords-preserved", "JsonSchema2020_12CompositionKeywords", "allOf/anyOf preserved", composition, "allOf/anyOf missing", true)
	_, hasIf := schema["if"]
	_, hasThen := schema["then"]
	_, hasElse := schema["else"]
	appendCheck("sep-2106-conditional-keywords-preserved", "JsonSchema2020_12ConditionalKeywords", "if/then/else preserved", hasIf && hasThen && hasElse, "conditional keywords missing", true)
	_, hasAnchor := address["$anchor"]
	appendCheck("sep-2106-anchor-keyword-preserved", "JsonSchema2020_12AnchorKeyword", "$defs.address.$anchor preserved", hasAnchor, "$anchor missing", true)
	return checks
}
