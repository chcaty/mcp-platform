package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

func TestCreateOnlyRegistrationReservesDeploymentIDsBeforeProbe(t *testing.T) {
	deployment := contracts.Deployment{
		ID: "warehouse", McpID: "warehouse", Driver: "kubernetes", State: contracts.DeploymentHealthy,
		InternalURL: "http://warehouse.runtime.svc:8000",
		Endpoints:   []contracts.McpEndpoint{{ID: "stock", Path: "/stock"}, {ID: "orders", Path: "/orders"}},
	}
	registry := mcpregistry.New(mcpregistry.Options{})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	plane := New(Options{
		Config: configstore.NewFile(filepath.Join(t.TempDir(), "config.json")), Registry: registry,
		Deployments: seededDeployments(t, t.Context(), map[string]contracts.Deployment{deployment.ID: deployment}),
	})
	for _, id := range []string{"warehouse", "stock", "orders"} {
		_, err := plane.PutServer(t.Context(), id, contracts.McpServerConfig{Enabled: false}, true)
		if !errors.Is(err, configstore.ErrServerExists) {
			t.Errorf("register %s = %v, want existing deployment conflict", id, err)
		}
		if _, stored := plane.Config().Get().MCPServers[id]; stored {
			t.Errorf("stored external configuration for deployed ID %s", id)
		}
	}
}

func TestServerRemovalWaitsForPendingRegistration(t *testing.T) {
	removeManaged := func(p *Plane, ctx context.Context, id string) error {
		return p.RemoveManagedServer(ctx, id, true, false).CleanupErr
	}
	for _, tc := range []struct {
		name, removeID string
		remove         func(*Plane, context.Context, string) error
	}{
		{"internal", "demo", (*Plane).RemoveServer},
		{"managed", "demo", removeManaged},
		{"sibling deployment endpoint", "other", removeManaged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			publisher := gatewaypublish.NewPublisher(nil)
			waiting, resume := make(chan struct{}), make(chan struct{})
			var first atomic.Bool
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if first.CompareAndSwap(false, true) {
					close(waiting)
					select {
					case <-resume:
					case <-r.Context().Done():
						return
					}
				}
				fmt.Fprintf(w, `{"revision":%d}`, publisher.Current().Revision)
			}))
			t.Cleanup(gateway.Close)
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			registry := mcpregistry.New(mcpregistry.Options{GatewayBaseURL: gateway.URL})
			t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
			options := Options{
				Registry: registry, Gateway: publisher,
				Config: configstore.NewFile(filepath.Join(t.TempDir(), "config.json")),
			}
			if tc.removeID != "demo" {
				options.Deployments = seededDeployments(t, t.Context(), map[string]contracts.Deployment{
					"warehouse": {ID: "warehouse", Driver: "kubernetes", State: contracts.DeploymentStopped,
						Endpoints: []contracts.McpEndpoint{{ID: "demo", Path: "/demo"}, {ID: "other", Path: "/other"}}},
				})
			}
			plane := New(options)
			done := make(chan error, 1)
			go func() {
				_, err := plane.PutServer(t.Context(), "demo", contracts.McpServerConfig{Enabled: false}, false)
				done <- err
			}()
			select {
			case <-waiting: // Config is saved, but the Gateway hasn't acknowledged the PUT.
			case <-time.After(5 * time.Second):
				t.Fatal("registration did not reach the Gateway")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if err := tc.remove(plane, ctx, tc.removeID); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("overlapping removal = %v, want deadline", err)
			}
			if _, exists := plane.Config().Get().MCPServers["demo"]; !exists {
				t.Error("canceled removal deleted a pending registration")
			}
			release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if err := tc.remove(plane, t.Context(), tc.removeID); err != nil {
				t.Fatal(err)
			}
			if _, stored := plane.Config().Get().MCPServers["demo"]; stored {
				t.Error("completed removal kept desired configuration")
			}
			if _, live := registry.Get("demo"); live {
				t.Error("completed removal kept a registry entry")
			}
		})
	}
}
