package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
)

const authBackcompatMetadata = "auth/2025-03-26-oauth-metadata-backcompat"
const authBackcompatFallback = "auth/2025-03-26-oauth-endpoint-fallback"

// RunClientAuthBackcompat ports the two registered 2025-03-26-only OAuth
// scenarios. The mock resource and authorization server share one origin.
func RunClientAuthBackcompat(ctx context.Context, process ClientProcess, scenario string) []Check {
	return runClientAuthBackcompat(ctx, scenario, func(ctx context.Context, endpoint string) error {
		return runClientProcess(ctx, process, scenario, "2025-03-26", endpoint)
	})
}

func runClientAuthBackcompat(ctx context.Context, scenario string, drive func(context.Context, string) error) []Check {
	if scenario != authBackcompatMetadata && scenario != authBackcompatFallback {
		return []Check{failure("auth-backcompat-scenario", "AuthBackcompatScenario", "2025-03-26 OAuth compatibility", "unknown scenario")}
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	checks := []Check{}
	add := func(id, name, description string, details map[string]any) {
		check := newCheck(id, name, description, nil)
		check.Source = &CheckSource{IntroducedIn: "2025-03-26"}
		check.Details = details
		if scenario == authBackcompatMetadata {
			check.SpecReferences = []SpecReference{{ID: "MCP-2025-03-26-Authorization-metadata-discovery", URL: "https://modelcontextprotocol.io/specification/2025-03-26/basic/authorization#server-metadata-discovery"}}
		} else {
			check.SpecReferences = []SpecReference{{ID: "MCP-2025-03-26-Authorization-metadata-url-fallback", URL: "https://modelcontextprotocol.io/specification/2025-03-26/basic/authorization#fallbacks-for-servers-without-metadata-discovery"}}
		}
		mu.Lock()
		seen[id] = true
		checks = append(checks, check)
		mu.Unlock()
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		path := request.URL.Path
		prefix := ""
		if scenario == authBackcompatMetadata {
			prefix = "/oauth"
		}
		switch {
		case scenario == authBackcompatMetadata && request.Method == http.MethodGet && path == "/.well-known/oauth-authorization-server":
			add("authorization-server-metadata", "AuthorizationServerMetadata", "Client requested OAuth metadata at origin root", nil)
			writeJSON(writer, http.StatusOK, map[string]any{"issuer": server.URL, "authorization_endpoint": server.URL + prefix + "/authorize", "token_endpoint": server.URL + prefix + "/token", "registration_endpoint": server.URL + prefix + "/register", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}})
		case request.Method == http.MethodPost && path == prefix+"/register":
			var body map[string]any
			_ = json.NewDecoder(request.Body).Decode(&body)
			add("client-registration", "ClientRegistration", "Client registered with authorization server", map[string]any{"endpoint": path})
			writeJSON(writer, http.StatusCreated, map[string]any{"client_id": "test-client-id", "client_secret": "test-client-secret", "client_name": body["client_name"], "redirect_uris": body["redirect_uris"]})
		case request.Method == http.MethodGet && path == prefix+"/authorize":
			query := request.URL.Query()
			add("authorization-request", "AuthorizationRequest", "Client made authorization request", map[string]any{"endpoint": path, "response_type": query.Get("response_type"), "client_id": query.Get("client_id"), "code_challenge_method": query.Get("code_challenge_method")})
			redirect, err := url.Parse(query.Get("redirect_uri"))
			if err != nil || redirect.Scheme == "" {
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			params := redirect.Query()
			params.Set("code", "test-auth-code")
			if state := query.Get("state"); state != "" {
				params.Set("state", state)
			}
			redirect.RawQuery = params.Encode()
			http.Redirect(writer, request, redirect.String(), http.StatusFound)
		case request.Method == http.MethodPost && path == prefix+"/token":
			_ = request.ParseForm()
			add("token-request", "TokenRequest", "Client requested access token", map[string]any{"endpoint": path, "grantType": request.Form.Get("grant_type")})
			writeJSON(writer, http.StatusOK, map[string]any{"access_token": "test-token", "token_type": "Bearer", "expires_in": 3600})
		case request.Method == http.MethodPost && path == "/mcp":
			if !strings.EqualFold(request.Header.Get("Authorization"), "Bearer test-token") {
				writer.Header().Set("WWW-Authenticate", "Bearer")
				writer.WriteHeader(http.StatusUnauthorized)
				return
			}
			defer request.Body.Close()
			var rpc struct {
				ID     any            `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.NewDecoder(request.Body).Decode(&rpc) != nil {
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			if rpc.ID == nil {
				writer.WriteHeader(http.StatusAccepted)
				return
			}
			result := map[string]any{}
			switch rpc.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": "2025-03-26", "serverInfo": map[string]string{"name": "auth-backcompat-server", "version": "1.0.0"}, "capabilities": map[string]any{"tools": map[string]any{}}}
			case "tools/list":
				result = map[string]any{"tools": []map[string]any{{"name": "test-tool", "inputSchema": map[string]any{"type": "object"}}}}
			case "tools/call":
				result = map[string]any{"content": []map[string]string{{"type": "text", "text": "test"}}}
			}
			writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	driveErr := drive(ctx, server.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	expected := []string{"client-registration", "authorization-request", "token-request"}
	if scenario == authBackcompatMetadata {
		expected = append([]string{"authorization-server-metadata"}, expected...)
	}
	for _, id := range expected {
		if !seen[id] {
			check := failure(id, "ExpectedCheckMissing", "Expected check missing: "+id, "client did not complete the 2025-03-26 OAuth flow")
			check.Source = &CheckSource{IntroducedIn: "2025-03-26"}
			checks = append(checks, check)
		}
	}
	if driveErr != nil {
		for index := range checks {
			if checks[index].Status == "FAILURE" {
				if checks[index].Details == nil {
					checks[index].Details = map[string]any{}
				}
				checks[index].Details["clientError"] = fmt.Sprint(driveErr)
			}
		}
	}
	return checks
}
