package managementmcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/managementmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testCode = "manager-secret-code"

type authenticatorFunc func(context.Context, string) (*authorization.Grant, error)

func (f authenticatorFunc) Authenticate(ctx context.Context, code string) (*authorization.Grant, error) {
	return f(ctx, code)
}

type executorFunc func(context.Context, string, json.RawMessage, *authorization.Grant) (any, error)

func (f executorFunc) Execute(ctx context.Context, name string, args json.RawMessage, grant *authorization.Grant) (any, error) {
	return f(ctx, name, args, grant)
}

func validGrant(permissions ...string) *authorization.Grant {
	return &authorization.Grant{Record: authorization.Record{
		ID: "grant-id", Name: "Test model", MCPIDs: []string{"allowed-mcp"},
		Permissions: permissions, Enabled: true, CreatedAt: time.Now().UTC(),
	}}
}

func staticAuth(grant *authorization.Grant) authenticatorFunc {
	return func(_ context.Context, code string) (*authorization.Grant, error) {
		if code != testCode {
			return nil, nil
		}
		return grant, nil
	}
}

func TestHTTPAuthorizationAndDisabledEndpoint(t *testing.T) {
	t.Parallel()
	expired := validGrant()
	past := time.Now().Add(-time.Hour)
	expired.ExpiresAt = &past
	disabled := validGrant()
	disabled.Enabled = false
	backendError := authenticatorFunc(func(context.Context, string) (*authorization.Grant, error) {
		return nil, errors.New("storage failure containing " + testCode)
	})
	tests := []struct {
		name    string
		enabled bool
		auth    managementmcp.Authenticator
		header  string
		method  string
		want    int
	}{
		{name: "disabled by default", want: http.StatusNotFound},
		{name: "missing credential", enabled: true, auth: staticAuth(validGrant()), want: http.StatusUnauthorized},
		{name: "wrong scheme", enabled: true, auth: staticAuth(validGrant()), header: "Basic " + testCode, want: http.StatusUnauthorized},
		{name: "empty bearer", enabled: true, auth: staticAuth(validGrant()), header: "Bearer ", want: http.StatusUnauthorized},
		{name: "extra bearer field", enabled: true, auth: staticAuth(validGrant()), header: "Bearer " + testCode + " extra", want: http.StatusUnauthorized},
		{name: "invalid credential", enabled: true, auth: staticAuth(validGrant()), header: "Bearer invalid", want: http.StatusUnauthorized},
		{name: "disabled credential", enabled: true, auth: staticAuth(disabled), header: "Bearer " + testCode, want: http.StatusUnauthorized},
		{name: "expired credential", enabled: true, auth: staticAuth(expired), header: "Bearer " + testCode, want: http.StatusUnauthorized},
		{name: "missing MCP scope", enabled: true, auth: staticAuth(&authorization.Grant{Record: authorization.Record{Enabled: true}}), header: "Bearer " + testCode, want: http.StatusUnauthorized},
		{name: "backend unavailable", enabled: true, auth: backendError, header: "Bearer " + testCode, want: http.StatusServiceUnavailable},
		{name: "get still requires credential", enabled: true, auth: staticAuth(validGrant()), method: http.MethodGet, want: http.StatusUnauthorized},
		{name: "authenticated get cannot create stream", enabled: true, auth: staticAuth(validGrant()), header: "Bearer " + testCode, method: http.MethodGet, want: http.StatusMethodNotAllowed},
		{name: "authenticated delete cannot access sessions", enabled: true, auth: staticAuth(validGrant()), header: "Bearer " + testCode, method: http.MethodDelete, want: http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			handler := managementmcp.New(managementmcp.Options{
				Enabled: tt.enabled, Authorization: tt.auth,
				Executor: executorFunc(func(context.Context, string, json.RawMessage, *authorization.Grant) (any, error) {
					t.Error("executor must not run")
					return nil, nil
				}),
			})
			method := tt.method
			if method == "" {
				method = http.MethodPost
			}
			request := httptest.NewRequest(method, "/mcp/management", strings.NewReader(`{}`))
			request.Header.Set("Authorization", tt.header)
			request.Header.Set("Mcp-Session-Id", "old-session")
			request.AddCookie(&http.Cookie{Name: "authorization", Value: testCode})
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tt.want {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, tt.want, response.Body.String())
			}
			if strings.Contains(response.Body.String(), testCode) {
				t.Fatal("response leaked the authorization code")
			}
			if tt.want == http.StatusUnauthorized && response.Header().Get("WWW-Authenticate") == "" {
				t.Error("missing Bearer challenge")
			}
		})
	}
}

func TestBodyLimit(t *testing.T) {
	t.Parallel()
	handler := managementmcp.New(managementmcp.Options{
		Enabled: true, Authorization: staticAuth(validGrant()),
		Executor: executorFunc(func(context.Context, string, json.RawMessage, *authorization.Grant) (any, error) {
			t.Error("oversized body reached executor")
			return nil, nil
		}),
	})
	request := httptest.NewRequest(http.MethodPost, "/mcp/management", strings.NewReader(strings.Repeat(" ", 2<<20)))
	request.Header.Set("Authorization", "Bearer "+testCode)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413; body = %s", response.Code, response.Body.String())
	}
}

type bearerTransport struct {
	base http.RoundTripper
	code *atomic.Value
}

func (b bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+b.code.Load().(string))
	return b.base.RoundTrip(request)
}

func connectClient(t *testing.T, handler http.Handler) *mcp.ClientSession {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return connectWithCode(t, server, testCode)
}

func connectWithCode(t *testing.T, server *httptest.Server, token string) *mcp.ClientSession {
	t.Helper()
	var code atomic.Value
	code.Store(token)
	client := mcp.NewClient(&mcp.Implementation{Name: "management-mcp-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: server.URL, DisableStandaloneSSE: true,
		HTTPClient: &http.Client{Transport: bearerTransport{base: server.Client().Transport, code: &code}},
	}, nil)
	if err != nil {
		t.Fatalf("connect official SDK: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	result, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return result
}

func TestConcurrentClientsHaveIndependentToolVisibilityAndScope(t *testing.T) {
	grants := map[string]*authorization.Grant{"build-client": validGrant("deploy"), "publish-client": validGrant("publish")}
	for code, grant := range grants {
		grant.MCPIDs = []string{code}
	}
	server := httptest.NewServer(managementmcp.New(managementmcp.Options{
		Enabled: true, WriteEnabled: true,
		Authorization: authenticatorFunc(func(_ context.Context, code string) (*authorization.Grant, error) {
			return grants[code], nil
		}),
		Executor: executorFunc(func(_ context.Context, _ string, _ json.RawMessage, grant *authorization.Grant) (any, error) {
			return map[string]string{"owner": grant.MCPIDs[0]}, nil
		}),
	}))
	t.Cleanup(server.Close)
	for code := range grants {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			session := connectWithCode(t, server, code)
			names := toolNames(t, session)
			if slices.Contains(names, "build_mcp") != (code == "build-client") ||
				slices.Contains(names, "publish_tools") != (code == "publish-client") {
				t.Fatalf("wrong tool visibility for %s: %v", code, names)
			}
			result := callTool(t, session, "list_mcps", map[string]any{})
			content, err := json.Marshal(result.StructuredContent)
			if err != nil || string(content) != `{"owner":"`+code+`"}` {
				t.Fatalf("wrong execution scope for %s: %s (%v)", code, content, err)
			}
		})
	}
}

func TestOfficialSDKToolsRespectWriteSwitchAndPermissions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		write       bool
		permissions []string
		deploy      bool
		publish     bool
	}{
		{name: "writes disabled", permissions: []string{"deploy", "publish"}},
		{name: "read only grant", write: true},
		{name: "deploy grant", write: true, permissions: []string{"deploy"}, deploy: true},
		{name: "publish grant", write: true, permissions: []string{"publish"}, publish: true},
		{name: "both permissions", write: true, permissions: []string{"deploy", "publish"}, deploy: true, publish: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			session := connectClient(t, managementmcp.New(managementmcp.Options{
				Enabled: true, WriteEnabled: tt.write, Authorization: staticAuth(validGrant(tt.permissions...)),
				Executor: executorFunc(func(_ context.Context, _ string, _ json.RawMessage, grant *authorization.Grant) (any, error) {
					if grant.ID != "grant-id" || !grant.AllowsMCP("allowed-mcp") {
						t.Error("executor did not receive current grant")
					}
					calls.Add(1)
					return map[string]any{"ok": true}, nil
				}),
			}))
			names := toolNames(t, session)
			for _, name := range []string{"list_mcps", "list_repositories", "list_builds", "list_deployments", "read_build_log", "read_deployment_log"} {
				if !slices.Contains(names, name) {
					t.Errorf("read tool %q is missing: %v", name, names)
				}
			}
			for _, name := range []string{"build_mcp", "deploy_mcp", "create_pipeline", "retry_deployment", "rollback_deployment"} {
				if slices.Contains(names, name) != tt.deploy {
					t.Errorf("deploy tool %q does not match grant: %v", name, names)
				}
			}
			if slices.Contains(names, "publish_tools") != tt.publish {
				t.Errorf("publish tool does not match grant: %v", names)
			}
			for _, call := range []struct {
				name string
				args any
				want bool
			}{
				{name: "build_mcp", args: map[string]any{"repoId": "repo", "mcpId": "allowed-mcp", "ref": strings.Repeat("a", 40)}, want: tt.deploy},
				{name: "create_pipeline", args: map[string]any{"repoId": "repo", "mcpId": "allowed-mcp", "ref": strings.Repeat("a", 40)}, want: tt.deploy},
				{name: "deploy_mcp", args: map[string]any{"repoId": "repo", "mcpId": "allowed-mcp", "tag": "image-tag", "deploymentId": "deployment"}, want: tt.deploy},
				{name: "retry_deployment", args: map[string]any{"deploymentId": "deployment"}, want: tt.deploy},
				{name: "rollback_deployment", args: map[string]any{"deploymentId": "deployment"}, want: tt.deploy},
				{name: "publish_tools", args: map[string]any{"publicationId": "publication"}, want: tt.publish},
			} {
				before := calls.Load()
				result := callTool(t, session, call.name, call.args)
				if result.IsError == call.want {
					t.Errorf("call %s IsError = %v, allowed = %v", call.name, result.IsError, call.want)
				}
				if (calls.Load() > before) != call.want {
					t.Errorf("call %s executed without permission or did not execute", call.name)
				}
			}
		})
	}
}

func TestOfficialSDKReturnsStructuredScopedResultsAndSafeToolErrors(t *testing.T) {
	t.Parallel()
	var seen []string
	var mu sync.Mutex
	session := connectClient(t, managementmcp.New(managementmcp.Options{
		Enabled: true, WriteEnabled: true, Authorization: staticAuth(validGrant("deploy")),
		Executor: executorFunc(func(_ context.Context, name string, args json.RawMessage, grant *authorization.Grant) (any, error) {
			mu.Lock()
			seen = append(seen, name)
			mu.Unlock()
			if name == "list_mcps" {
				return map[string]any{"mcps": grant.MCPIDs}, nil
			}
			var input struct {
				MCPID string `json:"mcpId"`
			}
			if err := json.Unmarshal(args, &input); err != nil {
				return nil, err
			}
			if !grant.AllowsMCP(input.MCPID) {
				return nil, errors.New("scope rejected; internal secret " + testCode)
			}
			return map[string]any{"mcpId": input.MCPID}, nil
		}),
	}))
	result := callTool(t, session, "list_mcps", map[string]any{})
	if result.IsError || result.StructuredContent == nil {
		t.Fatalf("missing structured success: %+v", result)
	}
	structured, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if string(structured) != `{"mcps":["allowed-mcp"]}` {
		t.Fatalf("scoped result = %s", structured)
	}
	textContent, ok := result.Content[0].(*mcp.TextContent)
	if !ok || textContent.Text != string(structured) {
		t.Fatalf("JSON fallback = %+v, want %s", result.Content, structured)
	}
	result = callTool(t, session, "build_mcp", map[string]any{
		"repoId": "repo", "mcpId": "outside-mcp", "ref": strings.Repeat("a", 40),
	})
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || strings.Contains(string(encoded), testCode) || strings.Contains(string(encoded), "internal") {
		t.Fatalf("unsafe executor error: %s", encoded)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(seen, []string{"list_mcps", "build_mcp"}) {
		t.Fatalf("executor calls = %v", seen)
	}
}

func TestToolSchemasRejectMutableRefsAndUnknownArguments(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	session := connectClient(t, managementmcp.New(managementmcp.Options{
		Enabled: true, WriteEnabled: true, Authorization: staticAuth(validGrant("deploy")),
		Executor: executorFunc(func(context.Context, string, json.RawMessage, *authorization.Grant) (any, error) {
			calls.Add(1)
			return map[string]bool{"ok": true}, nil
		}),
	}))
	for _, args := range []map[string]any{
		{"repoId": "repo", "mcpId": "allowed-mcp", "ref": "main"},
		{"repoId": "repo", "mcpId": "allowed-mcp", "ref": strings.Repeat("g", 40)},
		{"repoId": "repo", "mcpId": "allowed-mcp"},
		{"repoId": "repo", "mcpId": "allowed-mcp", "ref": strings.Repeat("a", 40), "unexpected": true},
		{"repoId": "../other", "mcpId": "allowed-mcp", "ref": strings.Repeat("a", 40)},
		{"repoId": "repo", "mcpId": strings.Repeat("a", 129), "ref": strings.Repeat("a", 40)},
	} {
		if result := callTool(t, session, "build_mcp", args); !result.IsError {
			t.Errorf("accepted invalid arguments: %v", args)
		}
	}
	for _, tag := range []string{"owner/image:tag", strings.Repeat("a", 129)} {
		result := callTool(t, session, "deploy_mcp", map[string]any{"repoId": "repo", "mcpId": "allowed-mcp", "tag": tag})
		if !result.IsError {
			t.Errorf("accepted invalid image tag %q", tag)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid input reached executor %d times", calls.Load())
	}
}

func TestLogCursorRoundTripsWithoutNumericLoss(t *testing.T) {
	t.Parallel()
	const byteOffset int64 = 9007199254740993
	var calls atomic.Int32
	session := connectClient(t, managementmcp.New(managementmcp.Options{
		Enabled: true, Authorization: staticAuth(validGrant()),
		Executor: executorFunc(func(_ context.Context, name string, args json.RawMessage, _ *authorization.Grant) (any, error) {
			var cursor struct {
				BuildID      string `json:"buildId"`
				DeploymentID string `json:"deploymentId"`
				ByteOffset   int64  `json:"byteOffset"`
				Generation   string `json:"generation"`
				LineOffset   int    `json:"lineOffset"`
				Lines        int    `json:"lines"`
			}
			if err := json.Unmarshal(args, &cursor); err != nil {
				return nil, err
			}
			if cursor.ByteOffset != byteOffset || cursor.Generation != "opaque-generation" || cursor.LineOffset != 7 || cursor.Lines != 20 {
				t.Errorf("cursor was changed: %+v", cursor)
			}
			if name == "read_build_log" && cursor.BuildID != "build" || name == "read_deployment_log" && cursor.DeploymentID != "deployment" {
				t.Errorf("log identity was changed: name=%s cursor=%+v", name, cursor)
			}
			calls.Add(1)
			return map[string]any{"lines": []string{"line"}}, nil
		}),
	}))
	for _, name := range []string{"read_build_log", "read_deployment_log"} {
		args := map[string]any{"byteOffset": byteOffset, "generation": "opaque-generation", "lineOffset": 7, "lines": 20}
		if name == "read_build_log" {
			args["buildId"] = "build"
		} else {
			args["deploymentId"] = "deployment"
		}
		if result := callTool(t, session, name, args); result.IsError {
			t.Errorf("log cursor rejected: %+v", result)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("log executions = %d, want 2", calls.Load())
	}
}

func TestAuthorizationIsRecheckedBetweenRequestsAndAtToolExecution(t *testing.T) {
	t.Parallel()
	var mu sync.RWMutex
	grant := validGrant("deploy")
	var revokedDuringCall atomic.Bool
	var checks atomic.Int32
	auth := authenticatorFunc(func(_ context.Context, code string) (*authorization.Grant, error) {
		if code != testCode {
			return nil, nil
		}
		if revokedDuringCall.Load() && checks.Add(1) > 1 {
			return nil, nil
		}
		mu.RLock()
		defer mu.RUnlock()
		return grant, nil
	})
	var calls atomic.Int32
	session := connectClient(t, managementmcp.New(managementmcp.Options{
		Enabled: true, WriteEnabled: true, Authorization: auth,
		Executor: executorFunc(func(context.Context, string, json.RawMessage, *authorization.Grant) (any, error) {
			calls.Add(1)
			return map[string]bool{"ok": true}, nil
		}),
	}))
	if !slices.Contains(toolNames(t, session), "build_mcp") {
		t.Fatal("initial deploy permission missing")
	}
	mu.Lock()
	grant = validGrant()
	mu.Unlock()
	if slices.Contains(toolNames(t, session), "build_mcp") {
		t.Fatal("permission change was cached")
	}
	revokedDuringCall.Store(true)
	result := callTool(t, session, "list_mcps", map[string]any{})
	if !result.IsError || calls.Load() != 0 || checks.Load() != 2 {
		t.Fatalf("tool did not recheck authorization: result=%+v executions=%d checks=%d", result, calls.Load(), checks.Load())
	}
	revokedDuringCall.Store(false)
	mu.Lock()
	grant = nil
	mu.Unlock()
	if _, err := session.ListTools(t.Context(), nil); err == nil {
		t.Fatal("revoked credential retained access on existing SDK session")
	}
}

func TestExecutorSerializationErrorDoesNotLeakDetails(t *testing.T) {
	t.Parallel()
	session := connectClient(t, managementmcp.New(managementmcp.Options{
		Enabled: true, Authorization: staticAuth(validGrant()),
		Executor: executorFunc(func(context.Context, string, json.RawMessage, *authorization.Grant) (any, error) {
			return badJSON{}, nil
		}),
	}))
	result := callTool(t, session, "list_mcps", map[string]any{})
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || strings.Contains(string(encoded), testCode) {
		t.Fatalf("serialization error was leaked: %s", encoded)
	}
}

type badJSON struct{}

func (badJSON) MarshalJSON() ([]byte, error) { return nil, errors.New(testCode) }
