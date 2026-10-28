// Package testfixture supplies offline backends for Manager tests only.
package testfixture

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// --- fake Gateway --------------------------------------------------------

// Gateway is an httptest stand-in for the Gateway: it answers the health
// endpoints the Settings status panel probes, the control-status document the
// registry polls, and a minimal Streamable-HTTP JSON-RPC MCP surface the
// Manager-side mcpclient speaks.
type Gateway struct {
	*httptest.Server

	mu             sync.Mutex
	rpcs           []string
	authorizations []string
}

// AuthorizationsSeen returns the Authorization header of every RPC the fake
// Gateway received, in order.
func (g *Gateway) AuthorizationsSeen() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.authorizations...)
}

func NewGateway(t *testing.T) *Gateway {
	t.Helper()
	gateway := &Gateway{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/health" || r.URL.Path == "/health/ready"):
			writeJSONBody(w, http.StatusOK, map[string]any{"status": "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/internal/control-status":
			writeJSONBody(w, http.StatusOK, map[string]any{"revision": 1})
		default:
			gateway.serveRPC(w, r)
		}
	}))
	gateway.Server = server
	t.Cleanup(server.Close)
	return gateway
}

func (g *Gateway) Calls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.rpcs...)
}

type rpcEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

func (g *Gateway) serveRPC(w http.ResponseWriter, r *http.Request) {
	var envelope rpcEnvelope
	if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
		http.Error(w, "bad rpc", http.StatusBadRequest)
		return
	}
	g.mu.Lock()
	g.rpcs = append(g.rpcs, envelope.Method)
	g.authorizations = append(g.authorizations, r.Header.Get("Authorization"))
	g.mu.Unlock()

	if len(envelope.ID) == 0 || string(envelope.ID) == "null" {
		// JSON-RPC notification (e.g. notifications/initialized): no response body.
		w.WriteHeader(http.StatusAccepted)
		return
	}

	var result any
	switch envelope.Method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
				"prompts":   map[string]any{},
			},
			"serverInfo": map[string]any{"name": "fake-gateway", "version": "1.0.0"},
		}
	case "tools/list":
		result = map[string]any{"tools": []any{map[string]any{
			"name": "echo", "description": "Echo input",
			"inputSchema": map[string]any{"type": "object"},
		}}}
	case "resources/list":
		result = map[string]any{"resources": []any{map[string]any{
			"uri": "file:///a", "name": "a",
		}}}
	case "prompts/list":
		result = map[string]any{"prompts": []any{map[string]any{"name": "greet"}}}
	case "tools/call":
		result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok"}}}
	case "resources/read":
		result = map[string]any{"contents": []any{map[string]any{"uri": "file:///a", "text": "hello"}}}
	case "prompts/get":
		result = map[string]any{"messages": []any{map[string]any{
			"role": "user", "content": map[string]any{"type": "text", "text": "hi"},
		}}}
	default: // ping and anything else
		result = map[string]any{}
	}
	writeJSONBody(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": envelope.ID, "result": result})
}

func writeJSONBody(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// --- subsystem fakes -----------------------------------------------------

// BuildExecutor stands in for the docker/buildx executor.
