package source

import (
	"os"
	"path/filepath"
	"testing"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestSourceSignatureTracksDeclaredEnvFile(t *testing.T) {
	for _, envFile := range []string{"config/settings.conf", ".cache/runtime.conf"} {
		t.Run(envFile, func(t *testing.T) {
			root := t.TempDir()
			testfiles.Write(t, root, "service/mcp.yaml", "id: service\ndevelopment:\n  startCommand: [run]\n  envFile: "+envFile+"\n")
			signature := func() string {
				t.Helper()
				result, err := sourceTreeSignature(root)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			// Create the parent up front so only the selected file changes.
			file := filepath.Join(root, "service", filepath.FromSlash(envFile))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			missing := signature()
			testfiles.Write(t, root, "service/"+envFile, "VALUE=before\n")
			created := signature()
			if created == missing {
				t.Fatal("creating the declared env file was not detected")
			}
			testfiles.Write(t, root, "service/"+envFile, "VALUE=after-change\n")
			changed := signature()
			if changed == created {
				t.Fatal("editing the declared env file was not detected")
			}
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if deleted := signature(); deleted == changed {
				t.Fatal("deleting the declared env file was not detected")
			}
		})
	}
}

func TestSourceSignatureRefreshesEnvFileSelectionAndPrunesDeletedManifests(t *testing.T) {
	root := t.TempDir()
	cache := make(sourceManifestCache)
	signature := func() string {
		t.Helper()
		value, err := cache.signature(root)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	manifest := func(envFile string) {
		t.Helper()
		testfiles.Write(t, root, "service/mcp.json", `{"development":{"startCommand":["run"],"envFile":"`+envFile+`"}}`)
	}
	manifest("old.conf")
	testfiles.Write(t, root, "service/old.conf", "OLD=before\n")
	signature()
	manifest("new-settings.conf")
	signature()
	testfiles.Write(t, root, "service/new-settings.conf", "NEW=before\n")
	before := signature()
	testfiles.Write(t, root, "service/old.conf", "OLD=no-longer-tracked\n")
	if signature() != before {
		t.Fatal("old env file remained tracked after manifest selection changed")
	}
	testfiles.Write(t, root, "service/new-settings.conf", "NEW=after-change\n")
	if signature() == before {
		t.Fatal("new env file was not tracked after manifest selection changed")
	}
	if err := os.Remove(filepath.Join(root, "service/mcp.json")); err != nil {
		t.Fatal(err)
	}
	signature()
	if len(cache) != 0 {
		t.Fatalf("removed manifests remained cached: %v", cache)
	}
}

func TestSourceSignatureInvalidEnvFileDoesNotBlockOtherServices(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	testfiles.Write(t, root, "service/mcp.yaml", "development:\n  startCommand: [run]\n  envFile: config/settings.conf\n")
	testfiles.Write(t, root, "service/config/settings.conf", "VALUE=inside\n")
	testfiles.Write(t, outside, "settings.conf", "VALUE=outside\n")
	cache := make(sourceManifestCache)
	signature := func() string {
		t.Helper()
		value, err := cache.signature(root)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := signature()
	if err := os.Rename(filepath.Join(root, "service/config"), filepath.Join(root, "service/old-config")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "service/config")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	invalid := signature()
	if invalid == before {
		t.Fatal("replacing an env directory with a symlink was not detected")
	}
	testfiles.Write(t, outside, "settings.conf", "VALUE=outside changed\n")
	if signature() != invalid {
		t.Fatal("watcher followed the env directory symlink")
	}
	testfiles.Write(t, root, "other/main.go", "package main\n")
	if signature() == invalid {
		t.Fatal("invalid env file prevented detection of unrelated changes")
	}
}
