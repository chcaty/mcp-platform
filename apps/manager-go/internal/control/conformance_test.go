package control

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/mcpclient"
	"github.com/mcp-platform/mcpapps"
	"github.com/mcp-platform/mcptasks"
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
			snapshot := ServerSnapshot{ID: "weather", Status: ServerConnected, GatewayURL: httpServer.URL}
			registry := NewRegistry(RegistryOptions{ControlToken: "check-token"})
			registry.store(&registryEntry{snapshot: snapshot})
			report := NewConformanceRunner().Run(t.Context(), snapshot, registry)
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
	registry := NewRegistry(RegistryOptions{ControlToken: "check-token"})
	registry.store(&registryEntry{snapshot: ServerSnapshot{
		ID: "redirect", Status: ServerConnected, GatewayURL: source.URL,
	}})
	_, err := registry.WithAppsSDKClient(t.Context(), "redirect", registry.ControlAuthorization(),
		func(*mcp.ClientSession) (any, error) { return nil, nil })
	if err == nil || redirected.Load() {
		t.Fatalf("redirect result = %v, target reached = %v", err, redirected.Load())
	}
}

func TestNativeCheckUnavailableWithoutGateway(t *testing.T) {
	runner := NewConformanceRunner()
	report := runner.Run(context.Background(), ServerSnapshot{ID: "demo", Status: ServerConnected}, nil)
	if report.Status != "unavailable" || report.Reason == "" {
		t.Fatalf("report = %#v, want unavailable with reason", report)
	}
	if !strings.Contains(report.Output, "尚未完整覆盖") {
		t.Fatalf("report output does not distinguish platform checks: %q", report.Output)
	}
	if latest := runner.Latest("demo"); latest == nil || latest.Status != "unavailable" {
		t.Fatalf("latest = %#v, want cached unavailable report", latest)
	}
}

func TestNativeToolChecksRejectInvalidDeclarations(t *testing.T) {
	var failures []string
	checkNativeTools([]mcpclient.Tool{
		{Name: "search", InputSchema: map[string]any{"type": "object"}},
		{Name: "search", InputSchema: map[string]any{"type": "array"}, OutputSchema: map[string]any{"type": "string"}},
	}, func(id, status, _ string) {
		if status == "fail" {
			failures = append(failures, id)
		}
	})
	for _, id := range []string{"tool-name", "tool-schema", "tool-output-schema"} {
		found := false
		for _, failure := range failures {
			if failure == id {
				found = true
			}
		}
		if !found {
			t.Errorf("missing %s failure in %v", id, failures)
		}
	}
}

func TestNativeAppsAcceptUnlistedBlobResource(t *testing.T) {
	uri := "ui://weather/dashboard?build=1"
	tools := []mcpclient.Tool{{Name: "weather", Meta: map[string]any{"ui": map[string]any{"resourceUri": uri}}}}
	called := false
	var failed bool
	checkNativeApps(context.Background(), func(_ context.Context, gotURI string) (map[string]any, error) {
		called = true
		if gotURI != uri {
			t.Errorf("read URI = %q, want %q", gotURI, uri)
		}
		return map[string]any{"contents": []any{map[string]any{
			"uri": uri, "mimeType": mcpAppMIME,
			"blob": base64.StdEncoding.EncodeToString([]byte("<!doctype html><html></html>")),
		}}}, nil
	}, tools, nil, func(_, status, _ string) {
		failed = failed || status == "fail"
	})
	if !called || failed {
		t.Fatalf("unlisted blob resource: read = %v, failed = %v", called, failed)
	}
}

func TestServiceCheckDoesNotFailUnlistedAppResource(t *testing.T) {
	report := ServiceCheckReport(ServerSnapshot{
		ID: "weather", Status: ServerConnected,
		Tools: []mcpclient.Tool{{Name: "weather", InputSchema: map[string]any{"type": "object"},
			Meta: map[string]any{"ui": map[string]any{"resourceUri": "ui://weather/dashboard"}}}},
	}, nil)
	for _, check := range report.Checks {
		if check.ID == "mcp-apps" {
			if check.Status != contracts.CheckPass {
				t.Fatalf("unlisted UI resource status = %q, want pass", check.Status)
			}
			return
		}
	}
	t.Fatal("MCP Apps check is missing")
}

func TestNativeAppsRejectsDifferentResourceBuild(t *testing.T) {
	uri := "ui://weather/dashboard?build=2"
	tools := []mcpclient.Tool{{Name: "weather", Meta: map[string]any{"ui": map[string]any{"resourceUri": uri}}}}
	var failed bool
	checkNativeApps(context.Background(), func(context.Context, string) (map[string]any, error) {
		return map[string]any{"contents": []any{map[string]any{
			"uri": "ui://weather/dashboard?build=1", "mimeType": mcpAppMIME,
			"text": "<!doctype html><html></html>",
		}}}, nil
	}, tools, nil, func(id, status, _ string) {
		failed = failed || (id == "mcp-app-read-uri" && status == "fail")
	})
	if !failed {
		t.Fatal("resources/read returned a different build without a failure")
	}
}

func TestNativeTasksDeclarationChecksVersionAndShape(t *testing.T) {
	valid := map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: map[string]any{}}}
	for _, tc := range []struct {
		name, version, wantStatus string
		capabilities              map[string]any
	}{
		{"current", mcptasks.SpecVersion, "pass", valid},
		{"legacy", "2025-03-26", "fail", valid},
		{"malformed", mcptasks.SpecVersion, "fail", map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: nil}}},
		{"absent", mcptasks.SpecVersion, "pass", map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var statuses []string
			checkNativeTasks(tc.version, tc.capabilities, func(_, status, _ string) {
				statuses = append(statuses, status)
			})
			if len(statuses) == 0 || statuses[0] != tc.wantStatus {
				t.Fatalf("Tasks checks = %v, want %s", statuses, tc.wantStatus)
			}
		})
	}
}

func TestServiceCheckReportsMalformedTasksDeclaration(t *testing.T) {
	report := ServiceCheckReport(ServerSnapshot{
		ID: "tasks", Status: ServerConnected,
		Protocol: &contracts.McpProtocolDiagnostics{
			NegotiatedVersion: mcptasks.SpecVersion, Era: "modern",
			Capabilities: map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: nil}},
		},
	}, nil)
	for _, check := range report.Checks {
		if check.ID == "mcp-tasks" {
			if check.Status != contracts.CheckFail {
				t.Fatalf("Tasks declaration check = %+v", check)
			}
			return
		}
	}
	t.Fatal("Tasks declaration check is missing")
}
