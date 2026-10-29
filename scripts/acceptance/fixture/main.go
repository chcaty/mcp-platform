// The acceptance fixture runs as a supervised local process or a Docker MCP.
// It uses the platform's pinned SDK without introducing another Go module.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	callURL := flag.String("call-url", "", "call a Gateway MCP endpoint instead of starting the fixture")
	callTool := flag.String("call-tool", "echo", "tool name used with -call-url")
	message := flag.String("message", "acceptance", "message used with -call-url")
	sleep := flag.Duration("sleep", 0, "sleep for up to five minutes without serving HTTP, for build cancellation checks")
	flag.Parse()
	if *sleep < 0 || *sleep > 5*time.Minute {
		return fmt.Errorf("-sleep must be between 0 and 5m")
	}
	if *sleep > 0 {
		time.Sleep(*sleep)
		return nil
	}
	if *callURL != "" {
		return call(*callURL, *callTool, *message)
	}
	version, err := fixtureVersion()
	if err != nil {
		return err
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = os.Getenv("MCP_PORT")
	}
	if port == "" {
		port = "8080"
	}
	if value, err := strconv.Atoi(port); err != nil || value < 1 || value > 65535 {
		return fmt.Errorf("PORT must be between 1 and 65535")
	}
	delay, err := startupDelay()
	if err != nil {
		return err
	}
	readyAt := time.Now().Add(delay)
	server := mcp.NewServer(&mcp.Implementation{Name: "acceptance-fixture", Version: version}, nil)
	installTools(server, version)
	server.AddResource(&mcp.Resource{Name: "Fixture version", URI: "fixture://version", MIMEType: "text/plain"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "fixture://version", MIMEType: "text/plain", Text: version}}}, nil
		})
	server.AddPrompt(&mcp.Prompt{Name: "fixture_prompt", Description: "A deterministic acceptance prompt"},
		func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{Description: "Fixture version " + version,
				Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "Acceptance fixture " + version}}}}, nil
		})
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		status := "ok"
		if time.Now().Before(readyAt) {
			status = "starting"
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "version": version, "pid": os.Getpid()})
	})
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	httpServer := &http.Server{Addr: ":" + port, Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
	}()
	fmt.Fprintf(os.Stdout, "acceptance fixture listening: port=%s version=%s pid=%d\n", port, version, os.Getpid())
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func fixtureVersion() (string, error) {
	path := os.Getenv("VERSION_FILE")
	if path == "" {
		path = "/version.txt"
	}
	data, err := os.ReadFile(path)
	if err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data)), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read fixture version: %w", err)
	}
	if version := strings.TrimSpace(os.Getenv("FIXTURE_VERSION")); version != "" {
		return version, nil
	}
	return "dev", nil
}

func startupDelay() (time.Duration, error) {
	raw := os.Getenv("FIXTURE_START_DELAY_MS")
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 || value > 60_000 {
		return 0, fmt.Errorf("FIXTURE_START_DELAY_MS must be between 0 and 60000")
	}
	return time.Duration(value) * time.Millisecond, nil
}

func installTools(server *mcp.Server, version string) {
	server.AddTool(&mcp.Tool{Name: "echo", Description: "Return a message, fixture version and process ID", InputSchema: map[string]any{
		"type": "object", "properties": map[string]any{"message": map[string]any{"type": "string"}}}},
		func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var arguments struct {
				Message string `json:"message"`
			}
			if len(request.Params.Arguments) > 0 {
				if err := json.Unmarshal(request.Params.Arguments, &arguments); err != nil {
					return nil, fmt.Errorf("invalid echo arguments")
				}
			}
			return toolResult(arguments.Message, version, false)
		})
	server.AddTool(&mcp.Tool{Name: "fail", Description: "Return a deterministic business error", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return toolResult("acceptance fixture failure", version, true)
		})
	server.AddTool(&mcp.Tool{Name: "wait", Description: "Wait up to five seconds and respect request cancellation", InputSchema: map[string]any{
		"type": "object", "properties": map[string]any{"delayMs": map[string]any{"type": "integer", "minimum": 0, "maximum": 5000}}}},
		func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var arguments struct {
				DelayMs int `json:"delayMs"`
			}
			if len(request.Params.Arguments) > 0 {
				if err := json.Unmarshal(request.Params.Arguments, &arguments); err != nil {
					return nil, fmt.Errorf("invalid wait arguments")
				}
			}
			if arguments.DelayMs < 0 || arguments.DelayMs > 5000 {
				return toolResult("delayMs must be between 0 and 5000", version, true)
			}
			timer := time.NewTimer(time.Duration(arguments.DelayMs) * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
				return toolResult("wait completed", version, false)
			}
		})
}

func toolResult(message, version string, failed bool) (*mcp.CallToolResult, error) {
	value := map[string]any{"message": message, "version": version, "pid": os.Getpid()}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}, StructuredContent: value, IsError: failed}, nil
}

func call(endpoint, tool, message string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "acceptance-fixture-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint}, nil)
	if err != nil {
		return fmt.Errorf("connect MCP: %w", err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		return fmt.Errorf("list MCP tools: %w", err)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{"message": message}})
	if err != nil {
		return fmt.Errorf("call MCP tool: %w", err)
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"tools": tools, "echo": result})
}
