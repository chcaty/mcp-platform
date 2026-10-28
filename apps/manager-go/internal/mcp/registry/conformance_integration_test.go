package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	mcpchecks "github.com/mcp-platform/manager/internal/mcp/checks"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/mcpapps"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNativeAppsCheckNegotiatesCurrentAndOlderMCP(t *testing.T) {
	for _, version := range []string{"2026-07-28", "2025-03-26"} {
		t.Run(version, func(t *testing.T) {
			uri := "ui://weather/view.html?build=2"
			server := mcp.NewServer(&mcp.Implementation{Name: "app-server", Version: "1"},
				&mcp.ServerOptions{SupportedProtocolVersions: []string{version}})
			if err := mcpapps.AddTool(server, &mcp.Tool{Name: "weather", Description: "Weather", InputSchema: map[string]any{"type": "object"},
				Meta: mcp.Meta{"ui": map[string]any{"resourceUri": uri}}},
				func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					return &mcp.CallToolResult{}, nil
				}); err != nil {
				t.Fatal(err)
			}
			if err := mcpapps.AddResource(server, &mcp.Resource{Name: "Weather", URI: uri},
				func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
					return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
						URI: uri, MIMEType: mcpapps.ResourceMIMEType, Text: "<!doctype html><html></html>",
					}}}, nil
				}); err != nil {
				t.Fatal(err)
			}
			server.AddPrompt(&mcp.Prompt{Name: "hint", Description: "Weather hint"}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				return &mcp.GetPromptResult{}, nil
			})
			handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
				&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
			httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer check-token" {
					http.Error(w, "missing control credential", http.StatusUnauthorized)
					return
				}
				handler.ServeHTTP(w, r)
			}))
			defer httpServer.Close()
			snapshot := mcpstate.ServerSnapshot{ID: "weather", Status: mcpstate.ServerConnected, GatewayURL: httpServer.URL}
			registry := New(Options{ControlToken: "check-token"})
			registry.store(&registryEntry{snapshot: snapshot})
			report := mcpchecks.NewConformanceRunner().Run(t.Context(), snapshot, registry)
			if report.Status != "passed" {
				t.Fatalf("native check = %+v", report)
			}
			var protocol, content bool
			for _, item := range report.Checks {
				check := item.(map[string]string)
				protocol = protocol || check["id"] == "protocol" && strings.Contains(check["message"], version)
				content = content || check["id"] == "mcp-app-content" && check["status"] == "pass"
			}
			if !protocol || !content {
				t.Fatalf("missing negotiated version or App read check: %+v", report.Checks)
			}
			if version == "2026-07-28" {
				var officialList, coverage bool
				for _, item := range report.Checks {
					check := item.(map[string]string)
					officialList = officialList || check["id"] == "official-tools-list" && check["status"] == "pass"
					coverage = coverage || check["id"] == "official-coverage" && strings.Contains(check["message"], "37/37") && strings.Contains(check["message"], "仅运行 3 项")
				}
				if !officialList || !coverage {
					t.Fatalf("missing official scenario or coverage: %+v", report.Checks)
				}
			}
		})
	}
}

func TestNativeAppsCheckDoesNotFollowRedirectWithControlToken(t *testing.T) {
	var redirected atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Store(true)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer check-token" {
			t.Errorf("probe did not authenticate to its original endpoint")
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	registry := New(Options{ControlToken: "check-token"})
	registry.store(&registryEntry{snapshot: mcpstate.ServerSnapshot{
		ID: "redirect", Status: mcpstate.ServerConnected, GatewayURL: source.URL,
	}})
	_, err := registry.WithAppsSDKClient(t.Context(), "redirect", registry.ControlAuthorization(),
		func(*mcp.ClientSession) (any, error) { return nil, nil })
	if err == nil || redirected.Load() {
		t.Fatalf("redirect result = %v, target reached = %v", err, redirected.Load())
	}
}
