package source

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestSourceSignatureTracksCodeAndDependencyEdits(t *testing.T) {
	for _, name := range []string{"main.go", "go.mod", "go.sum", "go.work", "go.work.sum", "requirements.txt", "constraints.txt", "uv.lock", "poetry.lock", "yarn.lock", ".env.local", "Dockerfile", ".dockerignore"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			testfiles.Write(t, root, name, "before")
			before, err := sourceTreeSignature(root)
			if err != nil {
				t.Fatal(err)
			}
			testfiles.Write(t, root, name, "after change")
			after, err := sourceTreeSignature(root)
			if err != nil || before == after {
				t.Fatalf("edit was not detected: before=%q, after=%q, error=%v", before, after, err)
			}
		})
	}
}

func TestSourceSignatureIgnoresCacheAndUntrackedFileChurn(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "service/mcp.yaml", "id: service\n")
	before, err := sourceTreeSignature(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"service/session.log", "service/.cache/runtime.py", "service/.venv-app/lib/module.py", "service/node_modules/dependency/index.js"} {
		testfiles.Write(t, root, path, "generated output")
	}
	// Creating ignored children updates their parent's mtime. That metadata
	// change must not turn ignored output into a source change.
	stamp := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "service"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	after, err := sourceTreeSignature(root)
	if err != nil || before != after {
		t.Fatalf("ignored output changed the source signature: error=%v", err)
	}
}

func TestSourceSignatureDetectsRemovedRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sources")
	testfiles.Write(t, root, "main.go", "package main\n")
	before, err := sourceTreeSignature(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "main.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	after, err := sourceTreeSignature(root)
	if err != nil || before == after {
		t.Fatalf("removed source root was not detected: error=%v", err)
	}
}
