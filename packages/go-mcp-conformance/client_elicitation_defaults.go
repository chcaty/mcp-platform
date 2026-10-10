package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var clientDefaultFields = []struct {
	field, kind, id, name string
	expected              any
}{
	{"name", "string", "client-elicitation-sep1034-string-default", "ClientElicitationSEP1034StringDefault", "John Doe"},
	{"age", "integer", "client-elicitation-sep1034-integer-default", "ClientElicitationSEP1034IntegerDefault", 30},
	{"score", "number", "client-elicitation-sep1034-number-default", "ClientElicitationSEP1034NumberDefault", 95.5},
	{"status", "enum", "client-elicitation-sep1034-enum-default", "ClientElicitationSEP1034EnumDefault", "active"},
	{"verified", "boolean", "client-elicitation-sep1034-boolean-default", "ClientElicitationSEP1034BooleanDefault", true},
}

// RunClientElicitationDefaults ports the old-protocol SEP-1034 client fixture.
func RunClientElicitationDefaults(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("client-elicitation-sep1034-general", "ClientElicitationSEP1034General", "Client handles elicitation defaults", "client executable is required")}
	}
	return runClientElicitationDefaults(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "elicitation-sep1034-client-defaults", "2025-11-25", url)
	})
}

func runClientElicitationDefaults(ctx context.Context, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	checks := map[string]Check{}
	server := mcp.NewServer(&mcp.Implementation{Name: "elicitation-defaults-test-server", Version: "1.0.0"}, &mcp.ServerOptions{SupportedProtocolVersions: []string{"2025-11-25"}})
	server.AddTool(&mcp.Tool{Name: "test_client_elicitation_defaults", Description: "Tests client default values", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}}}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		properties := map[string]any{}
		for _, field := range clientDefaultFields {
			typeName := field.kind
			if typeName == "enum" {
				typeName = "string"
			}
			property := map[string]any{"type": typeName, "default": field.expected}
			if field.kind == "enum" {
				property["enum"] = []string{"active", "inactive", "pending"}
			}
			properties[field.field] = property
		}
		result, err := request.Session.Elicit(ctx, &mcp.ElicitParams{Message: "Test client default value handling - please accept with defaults", RequestedSchema: map[string]any{"type": "object", "properties": properties, "required": []any{}}})
		mu.Lock()
		defer mu.Unlock()
		if err != nil || result == nil || result.Action != "accept" {
			check := newCheck("client-elicitation-sep1034-general", "ClientElicitationSEP1034General", "Client accepts elicitation request", nil)
			check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("Elicitation failed or was not accepted: %v", err)
			checks[check.ID] = check
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Elicitation was not accepted"}}}, nil
		}
		for _, field := range clientDefaultFields {
			check := newCheck(field.id, field.name, "Client applies "+field.kind+" default value for elicitation", nil)
			value, present := result.Content[field.field]
			check.Details = map[string]any{"field": field.field, "expectedDefault": field.expected, "receivedValue": value}
			valid := present
			switch field.kind {
			case "string", "enum":
				text, ok := value.(string)
				valid = valid && ok
				if field.kind == "enum" {
					valid = valid && (text == "active" || text == "inactive" || text == "pending")
				}
			case "integer", "number":
				_, valid = value.(float64)
				if !valid {
					_, valid = value.(int)
				}
			case "boolean":
				_, valid = value.(bool)
			}
			if !valid {
				check.Status, check.ErrorMessage = "FAILURE", "Missing or invalid "+field.field+" default value"
			}
			checks[field.id] = check
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Elicitation completed"}}}, nil
	})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: false}))
	defer endpoint.Close()
	driveErr := drive(ctx, endpoint.URL)
	mu.Lock()
	defer mu.Unlock()
	result := make([]Check, 0, 6)
	if general, ok := checks["client-elicitation-sep1034-general"]; ok {
		result = append(result, general)
	}
	for _, field := range clientDefaultFields {
		if check, ok := checks[field.id]; ok {
			result = append(result, check)
			continue
		}
		check := newCheck(field.id, field.name, "Client applies "+field.kind+" default value for elicitation", nil)
		check.Status, check.ErrorMessage = "FAILURE", "Tool was not called by client"
		check.Details = map[string]any{"message": "Tool was not called by client"}
		if driveErr != nil {
			check.Details["processError"] = driveErr.Error()
		}
		result = append(result, check)
	}
	return result
}
