package docker

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/deploy"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	"github.com/mcp-platform/manager/internal/runtime"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	mobyclient "github.com/moby/moby/client"
)

func TestDockerReconcileRequiresDeploymentHealth(t *testing.T) {
	for _, healthPath := range []string{"", "/ready"} {
		t.Run("healthPath="+healthPath, func(t *testing.T) {
			var healthy atomic.Bool
			path := healthPath
			if path == "" {
				path = "/health"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path || !healthy.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(server.Close)
			port := server.Listener.Addr().(*net.TCPAddr).Port
			info := container.InspectResponse{
				ID:    "0123456789abcdef",
				State: &container.State{Status: container.StateRunning, Running: true},
				NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{
					"mcp": {IPAddress: netip.MustParseAddr("127.0.0.1")},
				}},
			}
			fake := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
				return mobyclient.ContainerInspectResult{Container: info}, nil
			}}
			driver, err := New(Options{Client: fake})
			if err != nil {
				t.Fatal(err)
			}
			driver.healthTimeout = 5 * time.Millisecond
			driver.pollInterval = time.Millisecond
			spec := contracts.McpRuntimeSpec{Port: port, HealthPath: healthPath, McpPath: "/custom"}
			manager := deploy.New(deploy.Options{
				Store:  docstore.NewFile[deploy.Document](filepath.Join(t.TempDir(), "deployments.json"), deploy.DefaultDocument, deploy.NormalizeDocument),
				Driver: driver, LogDirectory: filepath.Join(t.TempDir(), "logs"),
			})
			deployment, err := manager.Deploy(t.Context(), deploy.Request{
				RepoID: "repo", McpID: "weather", Tag: "v1",
				Manifest: &contracts.CatalogMcp{RepoID: "repo", ID: "weather", Commit: strings.Repeat("a", 40), ImageRepository: "registry.local/weather", Runtime: spec},
			})
			if err != nil || deployment == nil || deployment.State != contracts.DeploymentError {
				t.Fatalf("failed health gate = %+v, %v", deployment, err)
			}
			for range 2 {
				if err := manager.Reconcile(t.Context()); err != nil {
					t.Fatal(err)
				}
				deployment, err = manager.Get(t.Context(), "weather")
				if err != nil || deployment == nil || deployment.State == contracts.DeploymentHealthy || len(deployment.Pods) != 0 {
					t.Fatalf("unhealthy running container became ready: %+v, %v", deployment, err)
				}
				if routes := gatewaypublish.DeploymentRoutes([]contracts.Deployment{*deployment}, nil); len(routes) != 0 {
					t.Fatalf("failed health gate published routes: %+v", routes)
				}
				if pods, err := driver.ListPods(t.Context(), "weather", spec); err != nil || len(pods) != 0 {
					t.Fatalf("failed health gate published replicas: %+v, %v", pods, err)
				}
			}
			healthy.Store(true)
			if err := manager.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			deployment, err = manager.Get(t.Context(), "weather")
			if err != nil || deployment == nil || deployment.State != contracts.DeploymentHealthy || len(deployment.Pods) != 1 {
				t.Fatalf("health recovery = %+v, %v", deployment, err)
			}
			if routes := gatewaypublish.DeploymentRoutes([]contracts.Deployment{*deployment}, nil); len(routes) != 1 {
				t.Fatalf("recovered routes = %+v", routes)
			}
			if len(fake.createdContainers) != 1 || len(fake.startedContainers) != 1 {
				t.Fatal("health observation recreated the container")
			}
		})
	}
}

func TestDockerObserveUnavailableHealth(t *testing.T) {
	for _, test := range []struct {
		name       string
		address    string
		cancel     bool
		wantProbes int
	}{
		{name: "health failed", address: "10.0.0.4", wantProbes: 1},
		{name: "address missing"},
		{name: "probe cancelled", address: "10.0.0.4", cancel: true, wantProbes: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			info := container.InspectResponse{ID: "running-container", State: &container.State{Status: container.StateRunning, Running: true}}
			if test.address != "" {
				info.NetworkSettings = &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"mcp": {IPAddress: netip.MustParseAddr(test.address)}}}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			probes := 0
			driver := &Driver{
				client: &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
					return mobyclient.ContainerInspectResult{Container: info}, nil
				}},
				probe: func(_ context.Context, url string, timeout time.Duration) bool {
					probes++
					if url != "http://10.0.0.4:8080/health" || timeout != 2*time.Second {
						t.Errorf("probe = %q, %s", url, timeout)
					}
					if test.cancel {
						cancel()
					}
					return false
				},
			}
			observed, err := driver.Observe(ctx, "weather", contracts.McpRuntimeSpec{Port: 8080})
			if test.cancel {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled probe = %+v, %v", observed, err)
				}
			} else if err != nil || observed.Status != runtime.StatusUnhealthy || len(observed.Pods) != 0 || observed.InternalURL != "" {
				t.Fatalf("unavailable health = %+v, %v", observed, err)
			}
			if probes != test.wantProbes {
				t.Fatalf("probes = %d, want %d", probes, test.wantProbes)
			}
		})
	}
}
