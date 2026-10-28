package local

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func discoveredHost(t *testing.T, root string) *Host {
	t.Helper()
	return New(Options{Directory: root, Supervisor: &reconcileSupervisor{
		reconcile: func(_ context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
			for i := range sources {
				sources[i].URL = "http://127.0.0.1:9000/" + sources[i].ServiceID
			}
			return sources, nil
		},
	}})
}

func TestReconcileRemovesDeletedServiceUnderFailedAncestor(t *testing.T) {
	for _, replacement := range []string{"deleted directory", "deleted manifest", "symlink directory", "symlink manifest"} {
		t.Run(replacement, func(t *testing.T) {
			root := t.TempDir()
			writeHostedSource(t, root, "group/alpha")
			testfiles.Write(t, root, "group/alpha/mcp.yaml", "id: alpha\ndevelopment:\n  startCommand: [server]\n")
			writeHostedSource(t, root, "beta")
			host := discoveredHost(t, root)
			if _, err := host.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			directory := filepath.Join(root, "group", "alpha")
			manifest := filepath.Join(directory, "mcp.yaml")
			switch replacement {
			case "deleted directory", "symlink directory":
				if err := os.RemoveAll(directory); err != nil {
					t.Fatal(err)
				}
				if replacement == "symlink directory" {
					if err := os.Symlink(t.TempDir(), directory); err != nil {
						t.Skip(err)
					}
				}
			case "deleted manifest", "symlink manifest":
				if err := os.Remove(manifest); err != nil {
					t.Fatal(err)
				}
				if replacement == "symlink manifest" {
					target := filepath.Join(t.TempDir(), "mcp.yaml")
					if err := os.WriteFile(target, []byte("id: other\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, manifest); err != nil {
						t.Skip(err)
					}
				}
			}
			testfiles.Write(t, root, "group/mcp.yaml", "development: [\n")
			configs, err := host.Reconcile(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := configs["alpha"]; ok {
				t.Fatal("ancestor error concealed an explicit removal or unsafe replacement")
			}
			if _, ok := configs["beta"]; !ok {
				t.Fatal("unrelated service was removed")
			}
		})
	}
}

func TestInvalidNewLocalSourceIsRetriedWithoutInventingIdentity(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "broken/mcp.yaml", "id: [\n")
	host := discoveredHost(t, root)
	if err := host.reconcileWatchedSources(t.Context()); err == nil {
		t.Fatal("invalid new source was treated as a successful empty reconciliation")
	}
	if len(host.Sources()) != 0 {
		t.Fatal("invalid source was assigned a fabricated service id")
	}
	writeHostedSource(t, root, "broken")
	if err := host.reconcileWatchedSources(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(host.Configs()) != 1 || host.discoveryError() != nil {
		t.Fatal("repair did not clear discovery failure")
	}
}
