package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCloseAllCancelsConnectedClientOperations(t *testing.T) {
	for _, clientType := range []string{"playground", "apps"} {
		t.Run(clientType, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			server := mcp.NewServer(&mcp.Implementation{Name: "gateway", Version: "1"}, nil)
			server.AddTool(&mcp.Tool{Name: "slow", InputSchema: map[string]any{"type": "object"}},
				func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					close(entered)
					select {
					case <-ctx.Done():
					case <-release:
					}
					return &mcp.CallToolResult{}, ctx.Err()
				})
			handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
				&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
			httpServer := httptest.NewServer(handler)
			defer httpServer.Close()
			defer close(release)
			r := New(Options{GatewayBaseURL: httpServer.URL})
			r.store(&registryEntry{snapshot: mcpstate.ServerSnapshot{
				ID: "route", Status: mcpstate.ServerConnected, GatewayURL: httpServer.URL,
			}})
			operationDone := make(chan error, 1)
			go func() {
				var err error
				if clientType == "playground" {
					_, err = r.WithUserClient(context.Background(), "route", "", "", func(client *mcpclient.Client) (any, error) {
						return client.CallTool(context.Background(), "slow", map[string]any{})
					})
				} else {
					_, err = r.WithAppsSDKClient(context.Background(), "route", "", func(session *mcp.ClientSession) (any, error) {
						return session.CallTool(context.Background(), &mcp.CallToolParams{Name: "slow"})
					})
				}
				operationDone <- err
			}()
			waitShutdownSignal(t, entered, "tool call")
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := r.CloseAll(ctx); err != nil {
				t.Fatal(err)
			}
			if err := waitShutdownError(t, operationDone); err == nil {
				t.Fatal("blocked tool call succeeded during shutdown")
			}
		})
	}
}

func TestCloseAllClosesInventoryAfterReloadNotification(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "gateway", Version: "1"},
		&mcp.ServerOptions{SupportedProtocolVersions: []string{"2025-03-26"}})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{JSONResponse: true})
	deleted := make(chan struct{})
	var deletedOnce sync.Once
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodDelete {
			deletedOnce.Do(func() { close(deleted) })
		}
		handler.ServeHTTP(w, request)
	}))
	defer httpServer.Close()
	r := New(Options{GatewayBaseURL: httpServer.URL})
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	r.Subscribe(func() { close(entered); <-release })
	reloadDone := make(chan error, 1)
	go func() {
		_, err := r.Reload(context.Background(), "route", contracts.McpServerConfig{Enabled: true, Transport: "http"})
		reloadDone <- err
	}()
	waitShutdownSignal(t, entered, "reload notification")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := r.CloseAll(ctx); err != context.DeadlineExceeded {
		t.Fatalf("CloseAll returned %v while notification was running", err)
	}
	select {
	case <-deleted:
		t.Fatal("inventory connection closed before its callback finished")
	default:
	}
	releaseOnce.Do(func() { close(release) })
	if err := waitShutdownError(t, reloadDone); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := r.CloseAll(ctx); err != nil {
		t.Fatal(err)
	}
	waitShutdownSignal(t, deleted, "inventory session cleanup")
}
