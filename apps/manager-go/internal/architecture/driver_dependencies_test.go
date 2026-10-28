package architecture

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRBACScanFindsCallsInProviderSubpackages(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "kubernetes")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	source := "package kubernetes\nfunc remove() { client.PersistentVolumeClaims(\"ns\").DeleteCollection(ctx, options, selector) }\n"
	if err := os.WriteFile(filepath.Join(directory, "remove.go"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "remove_test.go"), []byte("invalid test source is excluded"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sites := deleteCollectionCallSites(t, root); len(sites) != 1 || !sites["PersistentVolumeClaims"] {
		t.Fatalf("provider RBAC calls = %v", sites)
	}
}
