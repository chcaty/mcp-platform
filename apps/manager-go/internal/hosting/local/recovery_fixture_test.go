package local

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

// The test binary is the child, so these regressions exercise real process
// replacement without requiring a language runtime or an installed MCP server.
func TestHostedHTTPChild(t *testing.T) {
	if os.Getenv("MCP_TEST_HOSTED_CHILD") != "1" {
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
	if err != nil {
		t.Fatal(err)
	}
	if err := http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, os.Getpid())
	})); err != nil {
		t.Fatal(err)
	}
}

type recoveryHarness struct {
	root     string
	host     *Host
	registry *generationRegistry
	provider *localprocess.Supervisor
}

func newRecoveryHarness(t *testing.T) *recoveryHarness {
	t.Helper()
	h := &recoveryHarness{root: t.TempDir(), registry: &generationRegistry{reloads: make(map[string]int)}}
	h.provider = localprocess.NewSupervisor(localprocess.Options{Root: t.TempDir(), StartTimeout: 5 * time.Second})
	h.host = New(Options{Directory: h.root, Supervisor: h.provider, Registry: h.registry})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		h.host.Stop(ctx)
	})
	return h
}

func (h *recoveryHarness) writeService(t *testing.T, directory, id, version string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"id": id,
		"development": map[string]any{
			"runtime":      "command",
			"startCommand": []string{executable, "-test.run=^TestHostedHTTPChild$"},
			"env":          map[string]string{"MCP_TEST_HOSTED_CHILD": "1", "RECOVERY_VERSION": version},
		},
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	testfiles.Write(t, h.root, directory+"/Dockerfile", "FROM scratch\n")
	// JSON is valid YAML and safely carries the executable path on each OS.
	testfiles.Write(t, h.root, directory+"/mcp.yaml", string(encoded))
}

func (h *recoveryHarness) reconcile(t *testing.T) {
	t.Helper()
	if _, err := h.host.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (h *recoveryHarness) route(t *testing.T, id string) contracts.RouteServerEntry {
	t.Helper()
	route, ok := h.host.Routes()[id]
	if !ok || route.URL == "" || route.CapabilityRevision == "" {
		t.Fatalf("missing running route %q: %+v; error: %v", id, route, h.host.ServiceError(id))
	}
	return route
}

func runningPID(t *testing.T, endpoint string) int {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	response, err := client.Get(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 0 || response.StatusCode != http.StatusOK {
		t.Fatalf("endpoint %s did not report a running child: %q, %v", endpoint, body, err)
	}
	return pid
}

func (h *recoveryHarness) breakManifest(t *testing.T, directory string) {
	t.Helper()
	testfiles.Write(t, h.root, directory+"/mcp.yaml", "development: [\n")
}

func (h *recoveryHarness) removeManifest(t *testing.T, directory string) {
	t.Helper()
	if err := os.Remove(filepath.Join(h.root, filepath.FromSlash(directory), "mcp.yaml")); err != nil {
		t.Fatal(err)
	}
}
