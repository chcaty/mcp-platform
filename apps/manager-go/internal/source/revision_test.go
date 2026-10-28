package source

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestBuildContextRevisionPreservesEncoding(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "b/main.go", "package main\n")
	testfiles.Write(t, root, "a.txt", "content\x00with separator")
	config := sourceRevisionConfig{ImageRepository: "registry/service"}
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	// Existing persisted revisions use this framing and lexical traversal order.
	legacy := append([]byte("f\x00a.txt\x00content\x00with separator\x00d\x00b\x00f\x00b/main.go\x00package main\n\x00config\x00"), encoded...)
	want := sha256.Sum256(legacy)
	got, err := buildContextRevision(root, config)
	if err != nil || got != hex.EncodeToString(want[:]) {
		t.Fatalf("revision = %q, error = %v; legacy = %x", got, err, want)
	}
}

func BenchmarkBuildContextRevision(b *testing.B) {
	for _, size := range []int{1 << 20, 8 << 20} {
		b.Run(fmt.Sprintf("%dMiB", size>>20), func(b *testing.B) {
			root := b.TempDir()
			if err := os.WriteFile(filepath.Join(root, "asset.bin"), bytes.Repeat([]byte("x"), size), 0o600); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(size))
			for b.Loop() {
				if _, err := buildContextRevision(root, sourceRevisionConfig{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
