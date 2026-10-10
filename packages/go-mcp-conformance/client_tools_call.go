package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ClientProcess describes an executable client under test. The runner appends
// the fixture server URL as its final argument, as the official CLI does.
type ClientProcess struct {
	Executable  string
	Arguments   []string
	Environment []string
}

// RunClientToolsCall ports the official client-role tools_call scenario. It
// starts a local fixture server, runs the client process, and inspects the
// recorded tools/call arguments rather than trusting the client's stdout.
func RunClientToolsCall(ctx context.Context, version string, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("tool-add-numbers", "ToolAddNumbers", "Validates that the add_numbers tool works correctly", "client executable is required")}
	}
	drive := func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "tools_call", version, url)
	}
	return runClientToolsCall(ctx, version, drive)
}

func runClientProcess(ctx context.Context, process ClientProcess, scenario, version, url string) error {
	command := exec.CommandContext(ctx, process.Executable, append(append([]string{}, process.Arguments...), url)...)
	command.Env = append(os.Environ(), process.Environment...)
	command.Env = append(command.Env, "MCP_CONFORMANCE_SCENARIO="+scenario, "MCP_CONFORMANCE_PROTOCOL_VERSION="+version)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("client process: %w: %s", err, string(output))
	}
	return nil
}

func runClientToolsCall(ctx context.Context, version string, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	var called bool
	var a, b any
	server := mcp.NewServer(&mcp.Implementation{Name: "mcp-conformance-go-tools-call", Version: "1.0.0"}, &mcp.ServerOptions{SupportedProtocolVersions: []string{version}})
	server.AddTool(&mcp.Tool{
		Name: "add_numbers", Description: "Add two numbers together",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "number", "description": "First number"}, "b": map[string]any{"type": "number", "description": "Second number"}}, "required": []string{"a", "b"}},
	}, func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var arguments map[string]any
		if err := json.Unmarshal(request.Params.Arguments, &arguments); err != nil {
			return &mcp.CallToolResult{IsError: true}, nil
		}
		left, leftOK := arguments["a"].(float64)
		right, rightOK := arguments["b"].(float64)
		mu.Lock()
		called = true
		a, b = arguments["a"], arguments["b"]
		mu.Unlock()
		if !leftOK || !rightOK {
			return &mcp.CallToolResult{IsError: true}, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("The sum of %v and %v is %v", left, right, left+right)}}}, nil
	})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: version >= "2026-07-28"}))
	defer endpoint.Close()
	driveErr := drive(ctx, endpoint.URL)
	mu.Lock()
	defer mu.Unlock()
	check := newCheck("tool-add-numbers", "ToolAddNumbers", "Validates that the add_numbers tool works correctly", nil)
	if driveErr != nil {
		check.Details = map[string]any{"processError": driveErr.Error()}
	}
	left, leftOK := a.(float64)
	right, rightOK := b.(float64)
	if called && leftOK && rightOK {
		check.Details = map[string]any{"a": left, "b": right, "result": left + right}
		if driveErr != nil {
			check.Details["processError"] = driveErr.Error()
		}
	} else {
		check.Status, check.ErrorMessage = "FAILURE", "Tool was not called by client with numeric a and b arguments"
		check.Details = map[string]any{"message": "Tool was not called by client", "processError": fmt.Sprint(driveErr)}
	}
	return []Check{check}
}
