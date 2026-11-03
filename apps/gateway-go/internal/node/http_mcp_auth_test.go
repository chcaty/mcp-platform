package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/mcpapps"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestServeTrustedGatewayPreservesOptionalBearer(t *testing.T) {
	t.Parallel()
	h := newJWKSHarness(t)
	for _, test := range []struct {
		name, authorization, subject string
		status                       int
	}{
		{name: "no token", subject: "anonymous", status: http.StatusOK},
		{name: "simulated user", authorization: "Bearer " + h.token(t, nil), subject: "user-1", status: http.StatusOK},
		{name: "invalid token", authorization: "Bearer invalid", status: http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			n := newTestNode(t, func(c *config.Config) {
				c.AuthMode = "trusted-gateway"
				c.DevAuth = false
			})
			downstream := newFakeDownstream(t)
			registerServer(t, n, "srv-1", downstream, true)
			header := make(http.Header)
			if test.authorization != "" {
				header.Set("Authorization", test.authorization)
			}
			w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, header)
			if w.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, test.status, w.Body.String())
			}
			if test.status == http.StatusOK {
				if !downstreamSawSubject(t, downstream, test.subject) {
					t.Fatalf("identity %q was not forwarded: %+v", test.subject, downstream.seen())
				}
			} else if calls := downstream.seenMethod("tools/call"); len(calls) != 0 {
				t.Fatalf("invalid token reached downstream: %+v", calls)
			}
		})
	}
}

func TestServeAppResourceWithoutToken(t *testing.T) {
	t.Parallel()
	const uri = "ui://entry/view.html"
	const html = "<!doctype html><html><body>Entry</body></html>"
	server := mcp.NewServer(&mcp.Implementation{Name: "entry", Version: "1"}, nil)
	if err := mcpapps.AddResource(server, &mcp.Resource{Name: "Entry", URI: uri},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
				URI: uri, MIMEType: mcpapps.ResourceMIMEType, Text: html,
			}}}, nil
		}); err != nil {
		t.Fatal(err)
	}
	downstream := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	t.Cleanup(downstream.Close)
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(manager.Close)
	h := newJWKSHarness(t)
	for _, mode := range []string{"keycloak", "trusted-gateway"} {
		t.Run(mode, func(t *testing.T) {
			n := newTestNode(t, func(c *config.Config) {
				h.configure(c)
				c.AuthMode = mode
				c.Production = true
				c.LearnedEnabled = true
				c.ControlAddress = manager.URL
			})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if err := n.reg.Reload(ctx, "entry", registry.RouteConfig{
				URL: downstream.URL, Transport: "http", Enabled: true, Expose: true,
			}); err != nil {
				t.Fatal(err)
			}
			setDocument(n, allAccess())
			gateway := httptest.NewServer(n.handler())
			t.Cleanup(gateway.Close)
			client := mcp.NewClient(&mcp.Implementation{Name: "console", Version: "1"},
				&mcp.ClientOptions{Capabilities: mcpapps.SDKClientCapabilities()})
			session, err := client.Connect(ctx,
				&mcp.StreamableClientTransport{Endpoint: gateway.URL + "/mcp/entry", DisableStandaloneSSE: true},
				&mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
			if err != nil {
				t.Fatalf("initialize without token: %v", err)
			}
			t.Cleanup(func() { _ = session.Close() })
			result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
			if err != nil {
				t.Fatalf("read App resource without token: %v", err)
			}
			if len(result.Contents) != 1 || result.Contents[0].URI != uri ||
				result.Contents[0].MIMEType != mcpapps.ResourceMIMEType || result.Contents[0].Text != html {
				t.Fatalf("App resource = %+v", result)
			}
		})
	}
}
