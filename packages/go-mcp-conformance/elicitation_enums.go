package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RunLegacyElicitationEnums ports all five SEP-1330 enum schema checks.
func RunLegacyElicitationEnums(ctx context.Context, endpoint, version string, httpClient *http.Client) []Check {
	captured := new(capturedElicitation)
	session, err := connectLegacyInteractive(ctx, endpoint, version, httpClient, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, request *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			captured.set(request.Params.RequestedSchema)
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{
				"untitledSingle": "option1", "titledSingle": "value1", "legacyEnum": "opt1",
				"untitledMulti": []string{"option1", "option2"}, "titledMulti": []string{"value1", "value2"},
			}}, nil
		},
	})
	if err != nil {
		return []Check{failure("elicitation-sep1330-general", "ElicitationSEP1330General", "Server requests elicitation with enum schemas", "Failed: "+err.Error())}
	}
	defer session.Close()
	return runLegacyElicitationEnumsOnSession(ctx, session, captured)
}

func runLegacyElicitationEnumsOnSession(ctx context.Context, session *mcp.ClientSession, captured *capturedElicitation) []Check {
	const generalID, generalName, generalDescription = "elicitation-sep1330-general", "ElicitationSEP1330General", "Server requests elicitation with enum schemas"
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "test_elicitation_sep1330_enums", Arguments: map[string]any{}}); err != nil {
		return []Check{failure(generalID, generalName, generalDescription, "Failed: "+err.Error())}
	}
	if captured.get() == nil {
		return []Check{failure(generalID, generalName, generalDescription, "Server did not request elicitation from client")}
	}
	var schema struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	encoded, err := json.Marshal(captured.get())
	if err == nil {
		err = json.Unmarshal(encoded, &schema)
	}
	if err != nil {
		return []Check{failure(generalID, generalName, generalDescription, "Invalid requestedSchema: "+err.Error())}
	}
	type enumCase struct {
		field, id, name, description string
		validate                     func(map[string]any) []string
	}
	cases := []enumCase{
		{"untitledSingle", "elicitation-sep1330-untitled-single", "ElicitationSEP1330UntitledSingle", "Untitled single-select enum schema uses enum array", func(property map[string]any) []string {
			var problems []string
			if property["type"] != "string" {
				problems = append(problems, fmt.Sprintf("Expected type string, got %v", property["type"]))
			}
			if _, ok := property["enum"].([]any); !ok {
				problems = append(problems, "Missing or invalid enum array")
			}
			if _, ok := property["oneOf"]; ok {
				problems = append(problems, "Untitled enum should not have oneOf property")
			}
			if _, ok := property["enumNames"]; ok {
				problems = append(problems, "Untitled enum should not have enumNames property")
			}
			return problems
		}},
		{"titledSingle", "elicitation-sep1330-titled-single", "ElicitationSEP1330TitledSingle", "Titled single-select enum schema uses oneOf with const/title", func(property map[string]any) []string {
			var problems []string
			if property["type"] != "string" {
				problems = append(problems, fmt.Sprintf("Expected type string, got %v", property["type"]))
			}
			problems = append(problems, checkConstTitleArray(property["oneOf"], "Missing or invalid oneOf array for titled enum", "oneOf items must have \"const\" (string) and \"title\" (string) properties")...)
			if _, ok := property["enum"]; ok {
				problems = append(problems, "Titled enum should use oneOf instead of enum array")
			}
			return problems
		}},
		{"legacyEnum", "elicitation-sep1330-legacy-enumnames", "ElicitationSEP1330LegacyEnumNames", "Legacy titled enum schema uses enumNames (deprecated)", func(property map[string]any) []string {
			var problems []string
			if property["type"] != "string" {
				problems = append(problems, fmt.Sprintf("Expected type string, got %v", property["type"]))
			}
			values, validValues := property["enum"].([]any)
			if !validValues {
				problems = append(problems, "Missing or invalid enum array")
			}
			names, validNames := property["enumNames"].([]any)
			if !validNames {
				problems = append(problems, "Missing or invalid enumNames array for legacy titled enum")
			}
			if validValues && validNames && len(values) != len(names) {
				problems = append(problems, fmt.Sprintf("enumNames length (%d) must match enum length (%d)", len(names), len(values)))
			}
			return problems
		}},
		{"untitledMulti", "elicitation-sep1330-untitled-multi", "ElicitationSEP1330UntitledMulti", "Untitled multi-select enum schema uses array with items.enum", func(property map[string]any) []string {
			var problems []string
			if property["type"] != "array" {
				problems = append(problems, fmt.Sprintf("Expected type array, got %v", property["type"]))
			}
			items, ok := property["items"].(map[string]any)
			if !ok {
				return append(problems, "Missing items property for array type")
			}
			if items["type"] != "string" {
				problems = append(problems, fmt.Sprintf("Expected items.type string, got %v", items["type"]))
			}
			if _, ok := items["enum"].([]any); !ok {
				problems = append(problems, "Missing or invalid items.enum array")
			}
			if _, ok := items["anyOf"]; ok {
				problems = append(problems, "Untitled multi-select should use items.enum, not items.anyOf")
			}
			return problems
		}},
		{"titledMulti", "elicitation-sep1330-titled-multi", "ElicitationSEP1330TitledMulti", "Titled multi-select enum schema uses array with items.anyOf", func(property map[string]any) []string {
			var problems []string
			if property["type"] != "array" {
				problems = append(problems, fmt.Sprintf("Expected type array, got %v", property["type"]))
			}
			items, ok := property["items"].(map[string]any)
			if !ok {
				return append(problems, "Missing items property for array type")
			}
			problems = append(problems, checkConstTitleArray(items["anyOf"], "Missing or invalid items.anyOf array for titled multi-select", "items.anyOf entries must have \"const\" (string) and \"title\" (string) properties")...)
			if _, ok := items["enum"]; ok {
				problems = append(problems, "Titled multi-select should use items.anyOf, not items.enum")
			}
			return problems
		}},
	}
	checks := make([]Check, 0, len(cases))
	for _, tc := range cases {
		property, exists := schema.Properties[tc.field]
		var problems []string
		if !exists {
			problems = append(problems, fmt.Sprintf("Missing enum field %q", tc.field))
		} else {
			problems = tc.validate(property)
		}
		check := newCheck(tc.id, tc.name, tc.description, problems)
		check.Details = map[string]any{"field": tc.field, "schema": property}
		checks = append(checks, check)
	}
	return checks
}

func checkConstTitleArray(value any, missing, invalid string) []string {
	items, ok := value.([]any)
	if !ok {
		return []string{missing}
	}
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			return []string{invalid}
		}
		if _, ok := entry["const"].(string); !ok {
			return []string{invalid}
		}
		if _, ok := entry["title"].(string); !ok {
			return []string{invalid}
		}
	}
	return nil
}
