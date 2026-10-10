package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type capturedElicitation struct {
	mu     sync.Mutex
	schema any
}

func (c *capturedElicitation) set(schema any) {
	c.mu.Lock()
	c.schema = schema
	c.mu.Unlock()
}

func (c *capturedElicitation) get() any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.schema
}

// RunLegacyElicitationDefaults ports every SEP-1034 primitive-default check.
func RunLegacyElicitationDefaults(ctx context.Context, endpoint, version string, httpClient *http.Client) []Check {
	captured := new(capturedElicitation)
	session, err := connectLegacyInteractive(ctx, endpoint, version, httpClient, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, request *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			captured.set(request.Params.RequestedSchema)
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{
				"name": "Jane Smith", "age": 25, "score": 88.0, "status": "inactive", "verified": false,
			}}, nil
		},
	})
	if err != nil {
		return []Check{failure("elicitation-sep1034-general", "ElicitationSEP1034General",
			"Server requests elicitation with default values", "Failed: "+err.Error())}
	}
	defer session.Close()
	return runLegacyElicitationDefaultsOnSession(ctx, session, captured)
}

func runLegacyElicitationDefaultsOnSession(ctx context.Context, session *mcp.ClientSession, captured *capturedElicitation) []Check {
	const generalID, generalName, generalDescription = "elicitation-sep1034-general", "ElicitationSEP1034General", "Server requests elicitation with default values"
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "test_elicitation_sep1034_defaults", Arguments: map[string]any{}}); err != nil {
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
	cases := []struct {
		field, kind, id, name, description string
		value                              any
	}{
		{"name", "string", "elicitation-sep1034-string-default", "ElicitationSEP1034StringDefault", "String schema includes default value", "John Doe"},
		{"age", "integer", "elicitation-sep1034-integer-default", "ElicitationSEP1034IntegerDefault", "Integer schema includes default value", float64(30)},
		{"score", "number", "elicitation-sep1034-number-default", "ElicitationSEP1034NumberDefault", "Number schema includes default value", float64(95.5)},
		{"status", "string", "elicitation-sep1034-enum-default", "ElicitationSEP1034EnumDefault", "Enum schema includes valid default value", "active"},
		{"verified", "boolean", "elicitation-sep1034-boolean-default", "ElicitationSEP1034BooleanDefault", "Boolean schema includes default value", true},
	}
	checks := make([]Check, 0, len(cases))
	for _, tc := range cases {
		property, exists := schema.Properties[tc.field]
		var problems []string
		if !exists {
			problems = append(problems, fmt.Sprintf("Missing %s field %q", tc.kind, tc.field))
		} else {
			if !reflect.DeepEqual(property["type"], tc.kind) {
				problems = append(problems, fmt.Sprintf("Expected type %q, got %q", tc.kind, property["type"]))
			}
			actual, hasDefault := property["default"]
			if !hasDefault {
				problems = append(problems, "Missing default field")
			} else if !reflect.DeepEqual(actual, tc.value) {
				problems = append(problems, fmt.Sprintf("Expected default %v, got %v", tc.value, actual))
			}
			if tc.field == "status" {
				values, valid := property["enum"].([]any)
				if !valid {
					problems = append(problems, "Missing or invalid enum array")
				} else if hasDefault {
					found := false
					for _, value := range values {
						found = found || reflect.DeepEqual(value, actual)
					}
					if !found {
						problems = append(problems, fmt.Sprintf("Default value %q is not a valid enum member", actual))
					}
				}
			}
		}
		check := newCheck(tc.id, tc.name, tc.description, problems)
		check.Details = map[string]any{"field": tc.field, "schema": property}
		checks = append(checks, check)
	}
	return checks
}
