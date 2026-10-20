package database

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// ---------------------------------------------------------------------------
// ConfigStore: wire shape
// ---------------------------------------------------------------------------

// TestConfigStoreWireShapeUsesConsoleCamelCaseKeys is the breaking-change guard:
// the Console is unchanged, so the persisted document must keep the exact
// camelCase keys the TypeScript store wrote. A rename here silently breaks the
// Console and the Gateway.
func TestConfigStoreWireShapeUsesConsoleCamelCaseKeys(t *testing.T) {
	config := &contracts.PlatformConfig{
		MCPServers: map[string]contracts.McpServerConfig{
			"http-server": {
				DisplayName: "HTTP Server",
				Transport:   "http",
				URL:         "http://s:8080",
				Headers:     map[string]string{"X-Tenant": "acme"},
				Authentication: &contracts.DownstreamAuthentication{
					Type: "api-key", SecretRef: "env:TOKEN", Header: "X-API-Key",
				},
				Enabled: true,
				Expose:  true,
			},
			"stdio-server": {
				DisplayName: "Stdio Server",
				Transport:   "stdio",
				Command:     "node",
				Args:        []string{"server.js"},
				Cwd:         "/srv",
				Env:         map[string]string{"NODE_ENV": "production"},
				Enabled:     false,
				Expose:      false,
			},
		},
		DownstreamAuth: map[string]*contracts.DownstreamAuthentication{
			"http-server": {Type: "bearer", SecretRef: "env:TOKEN"},
		},
		Playground: map[string]contracts.ServerPlaygroundConfig{
			"http-server": {Tools: map[string]struct {
				FileInputs map[string]contracts.PlaygroundFileInput `json:"fileInputs,omitempty"`
			}{"upload": {FileInputs: map[string]contracts.PlaygroundFileInput{
				"file": {Encoding: "base64", Accept: []string{"application/pdf"}, MaxSize: 1024, FilenameArgument: "name"},
			}}}},
		},
		AccessGrants: []contracts.AccessGrant{
			{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover", "call"}},
		},
		ClaimMapping: contracts.ClaimMapping{
			Username: "preferred_username", Email: "email", TenantID: "tenant_id",
			Groups: "groups", Roles: "realm_access.roles",
			Department: &contracts.DepartmentClaimMapping{Source: "wecom_department_ids", Strategy: "priority", PriorityIDs: []int{7}, OnNoMatch: "omit"},
		},
	}

	// This is exactly the call ConfigStore.save makes.
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal platform config: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal platform config: %v", err)
	}

	required := []string{"mcpServers", "downstreamAuth", "playground", "accessGrants", "claimMapping"}
	for _, key := range required {
		if _, present := decoded[key]; !present {
			t.Errorf("platform config is missing the camelCase key %q: %s", key, encoded)
		}
	}
	claimMapping, _ := decoded["claimMapping"].(map[string]any)
	for _, key := range []string{"username", "email", "tenantId", "groups", "roles", "department"} {
		if _, present := claimMapping[key]; !present {
			t.Errorf("claimMapping is missing %q: %v", key, claimMapping)
		}
	}
	servers, _ := decoded["mcpServers"].(map[string]any)
	httpServer, _ := servers["http-server"].(map[string]any)
	for _, key := range []string{"displayName", "transport", "url", "headers", "authentication", "enabled", "expose"} {
		if _, present := httpServer[key]; !present {
			t.Errorf("http server is missing %q: %v", key, httpServer)
		}
	}
	auth, _ := httpServer["authentication"].(map[string]any)
	for _, key := range []string{"type", "secretRef", "header"} {
		if _, present := auth[key]; !present {
			t.Errorf("authentication is missing %q: %v", key, auth)
		}
	}
	stdioServer, _ := servers["stdio-server"].(map[string]any)
	for _, key := range []string{"command", "args", "cwd", "env"} {
		if _, present := stdioServer[key]; !present {
			t.Errorf("stdio server is missing %q: %v", key, stdioServer)
		}
	}
	grant, _ := decoded["accessGrants"].([]any)[0].(map[string]any)
	for _, key := range []string{"subjectType", "subjectId", "serverId", "actions"} {
		if _, present := grant[key]; !present {
			t.Errorf("access grant is missing %q: %v", key, grant)
		}
	}

	// And no snake_case spelling may appear as a *key* anywhere. (Matching the
	// quoted key plus its colon avoids false positives from values such as the
	// default claim name "tenant_id".)
	for _, forbidden := range []string{
		"mcp_servers", "access_grants", "claim_mapping", "downstream_auth",
		"display_name", "secret_ref", "subject_type", "subject_id", "server_id",
		"file_inputs", "tenant_id", "priority_ids", "on_no_match",
	} {
		if strings.Contains(string(encoded), `"`+forbidden+`":`) {
			t.Errorf("platform config uses the snake_case key %q: %s", forbidden, encoded)
		}
	}

	// The same guard on a document that actually went through the store.
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	mustSetServer(t, store, "weather", testServer("Weather"))
	if err := store.SetDownstreamAuth(context.Background(), "weather", &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:W"}); err != nil {
		t.Fatalf("SetDownstreamAuth: %v", err)
	}
	persisted := string(fake.storedConfig())
	for _, key := range []string{`"mcpServers"`, `"downstreamAuth"`, `"accessGrants"`, `"claimMapping"`, `"displayName"`, `"transport"`, `"enabled"`, `"expose"`, `"secretRef"`} {
		if !strings.Contains(persisted, key) {
			t.Errorf("persisted document is missing %s: %s", key, persisted)
		}
	}
}
