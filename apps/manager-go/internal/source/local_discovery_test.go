package source

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestDiscoverLocalResultIsolatesInvalidServices(t *testing.T) {
	for _, test := range []struct {
		name, manifest   string
		removeDockerfile bool
	}{
		{name: "parse", manifest: "development: ["},
		{name: "invalid start command", manifest: "id: broken\ndevelopment:\n  startCommand: []\n"},
		{name: "invalid id", manifest: "id: invalid!\ndevelopment:\n  startCommand: [server]\n"},
		{name: "missing Dockerfile", manifest: "id: broken\ndevelopment:\n  startCommand: [server]\n", removeDockerfile: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeReloadableService(t, root, "healthy", "")
			writeReloadableService(t, root, "broken", "")
			testfiles.Write(t, root, "broken/mcp.yaml", test.manifest)
			if test.removeDockerfile {
				if err := os.Remove(filepath.Join(root, "broken/Dockerfile")); err != nil {
					t.Fatal(err)
				}
			}
			result, err := DiscoverLocalResult(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Services) != 1 || result.Services[0].ID != "healthy" {
				t.Fatalf("valid services=%+v", result.Services)
			}
			if len(result.Failures) != 1 || result.Failures[0].Directory != filepath.Join(root, "broken") || result.Failures[0].Err == nil {
				t.Fatalf("invalid source must carry a structured location: %+v", result.Failures)
			}
		})
	}
}

func TestDiscoverLocalResultRejectsEveryDuplicateClaimant(t *testing.T) {
	root := t.TempDir()
	for _, directory := range []string{"a", "b", "c"} {
		writeReloadableService(t, root, directory, "")
		testfiles.Write(t, root, directory+"/mcp.yaml", "id: same\ndevelopment:\n  startCommand: [server]\n")
	}
	result, err := DiscoverLocalResult(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Services) != 0 || len(result.Failures) != 3 {
		t.Fatalf("duplicate source results=%+v", result)
	}
	for _, failure := range result.Failures {
		if !strings.Contains(failure.Err.Error(), "duplicate") {
			t.Fatalf("failure=%+v", failure)
		}
	}
	// Repository scan remains backward compatible: it reports later duplicates
	// while keeping its deterministic first entry.
	scanned, err := Scan(ScanOptions{Root: root, RepoID: "repo"})
	if err != nil || len(scanned.Mcps) != 1 || len(scanned.Issues) != 2 {
		t.Fatalf("repository scan changed: %+v, %v", scanned, err)
	}
}

func TestDiscoverLocalResultDistinguishesRemovalAndGroupingWarning(t *testing.T) {
	root := t.TempDir()
	writeReloadableService(t, root, "disabled", "")
	testfiles.Write(t, root, "disabled/mcp.yaml", "id: disabled\n")
	writeReloadableService(t, root, "removed", "")
	if err := os.Remove(filepath.Join(root, "removed/mcp.yaml")); err != nil {
		t.Fatal(err)
	}
	writeReloadableService(t, root, "group/healthy", "")
	testfiles.Write(t, root, "group/healthy/mcp.yaml", "id: healthy\ndevelopment:\n  startCommand: [server]\n")
	testfiles.Write(t, root, "group/Dockerfile", "FROM scratch\n")
	result, err := DiscoverLocalResult(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Services) != 1 || result.Services[0].ID != "healthy" || len(result.Failures) != 0 {
		t.Fatalf("removal or warning classified as failure: %+v", result)
	}
}

func TestDiscoverLocalResultMarksBlockingAncestor(t *testing.T) {
	root := t.TempDir()
	writeReloadableService(t, root, "group/old", "")
	testfiles.Write(t, root, "group/mcp.yaml", "development: [")
	result, err := DiscoverLocalResult(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Services) != 0 || len(result.Failures) != 1 || !result.Failures[0].CoversDescendants || result.Failures[0].Directory != filepath.Join(root, "group") {
		t.Fatalf("blocking ancestor=%+v", result)
	}
}

func TestDiscoverLocalResultHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DiscoverLocalResult(ctx, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled discovery=%v", err)
	}
}

func TestDiscoverLocalResultIsolatesUnreadableSourceContent(t *testing.T) {
	root := t.TempDir()
	writeReloadableService(t, root, "healthy", "")
	writeReloadableService(t, root, "broken", "")
	file := filepath.Join(root, "broken", "main.go")
	testfiles.Write(t, root, "broken/main.go", "package main\n")
	makeUnreadable(t, file)
	result, err := DiscoverLocalResult(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Services) != 1 || result.Services[0].ID != "healthy" || len(result.Failures) != 1 {
		t.Fatalf("unreadable content blocked a sibling: %+v", result)
	}
	if result.Failures[0].Directory != filepath.Dir(file) || !errors.Is(result.Failures[0].Err, fs.ErrPermission) {
		t.Fatalf("content failure lost its directory or underlying error: %+v", result.Failures)
	}
}

func TestDiscoverLocalResultReturnsGlobalScanErrors(t *testing.T) {
	root := t.TempDir()
	writeReloadableService(t, root, "service", "")
	makeUnreadable(t, filepath.Join(root, "service", "mcp.yaml"))
	if _, err := DiscoverLocalResult(context.Background(), root); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("scan read error = %v, want permission error", err)
	}
}

func makeUnreadable(t *testing.T, file string) {
	t.Helper()
	if err := os.Chmod(file, 0); err != nil {
		t.Skipf("cannot set file read permissions: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(file, 0o600) })
	if opened, err := os.Open(file); err == nil {
		_ = opened.Close()
		t.Skip("current user or filesystem bypasses file read permissions")
	} else if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unexpected read error: %v", err)
	}
}
