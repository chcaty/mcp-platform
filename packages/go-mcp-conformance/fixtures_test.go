package mcpconformance

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOfficialFixtureScenariosAgainstDedicatedSDKServer(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "conformance-fixture", Version: "1"}, &mcp.ServerOptions{
		CompletionHandler: func(context.Context, *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
			return &mcp.CompleteResult{Completion: mcp.CompletionResultDetails{Values: []string{}}}, nil
		},
	})
	server.AddResource(&mcp.Resource{Name: "Text", URI: "test://static-text"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "test://static-text", MIMEType: "text/plain", Text: "fixture text"}}}, nil
		})
	server.AddResource(&mcp.Resource{Name: "Binary", URI: "test://static-binary"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "test://static-binary", MIMEType: "image/png", Blob: []byte{1, 2, 3}}}}, nil
		})
	server.AddResource(&mcp.Resource{Name: "Template", URI: "test://template/123/data"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "test://template/123/data", Text: `{"id":"123"}`}}}, nil
		})
	server.AddPrompt(&mcp.Prompt{Name: "test_simple_prompt"},
		func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "hello"}}}}, nil
		})
	server.AddPrompt(&mcp.Prompt{Name: "test_prompt_with_arguments"},
		func(_ context.Context, request *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			args := request.Params.Arguments
			return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{
				Text: fmt.Sprintf("arg1=%s arg2=%s", args["arg1"], args["arg2"]),
			}}}}, nil
		})
	server.AddPrompt(&mcp.Prompt{Name: "test_prompt_with_embedded_resource"},
		func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.EmbeddedResource{
				Resource: &mcp.ResourceContents{URI: "test://example-resource", Text: "embedded"},
			}}}}, nil
		})
	server.AddPrompt(&mcp.Prompt{Name: "test_prompt_with_image"},
		func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.ImageContent{
				Data: []byte{1, 2, 3}, MIMEType: "image/png",
			}}}}, nil
		})
	server.AddTool(&mcp.Tool{Name: "test_simple_text", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fixture text"}}}, nil
		})
	for _, fixture := range []struct {
		name   string
		result *mcp.CallToolResult
	}{
		{"test_image_content", &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: []byte{1}, MIMEType: "image/png"}}}},
		{"test_audio_content", &mcp.CallToolResult{Content: []mcp.Content{&mcp.AudioContent{Data: []byte{1}, MIMEType: "audio/wav"}}}},
		{"test_embedded_resource", &mcp.CallToolResult{Content: []mcp.Content{&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "test://embedded-resource", MIMEType: "text/plain", Text: "embedded"}}}}},
		{"test_multiple_content_types", &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "mixed"}, &mcp.ImageContent{Data: []byte{1}, MIMEType: "image/png"},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "test://mixed-content-resource", Text: "mixed"}},
		}}},
		{"test_error_handling", &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "intentional error"}}}},
	} {
		server.AddTool(&mcp.Tool{Name: fixture.name, InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) { return fixture.result, nil })
	}
	session := connectFixture(t, server)
	checks := RunFixtures(ctx, session)
	if len(checks) != 14 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("%s: %s: %s", check.ID, check.Status, check.ErrorMessage)
		}
		if len(check.SpecReferences) == 0 {
			t.Errorf("%s: missing upstream specReferences", check.ID)
		}
	}
}

func TestFixtureScenarioReportsMissingSubstitution(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "bad-fixture", Version: "1"}, nil)
	server.AddPrompt(&mcp.Prompt{Name: "test_prompt_with_arguments"},
		func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "fixed"}}}}, nil
		})
	session := connectFixture(t, server)
	check := getFixturePrompt(ctx, session, true)
	if check.Status != "FAILURE" || !strings.Contains(check.ErrorMessage, "arg1 not substituted") || !strings.Contains(check.ErrorMessage, "arg2 not substituted") {
		t.Fatalf("check = %+v", check)
	}
}

func connectFixture(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ctx := t.Context()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "conformance", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestResourceFixturesRejectNullContent(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "null-content", Version: "1"}, nil)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "resources/read" {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{nil}}, nil
			}
			return next(ctx, method, req)
		}
	})
	session := connectFixture(t, server)
	for _, check := range []Check{
		readFixtureResource(t.Context(), session, "test://static-text", false),
		readFixtureResource(t.Context(), session, "test://static-binary", true),
		readTemplateResource(t.Context(), session),
	} {
		if check.Status != "FAILURE" {
			t.Errorf("%s returned %s for contents [null]", check.ID, check.Status)
		}
	}
}
