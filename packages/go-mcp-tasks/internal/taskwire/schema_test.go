package taskwire

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestCanonicalSchemaSnapshotProvenance(t *testing.T) {
	// Git may check out text with CRLF on Windows. Apart from line endings this
	// is the upstream dated JSON, not a conversion from SDK runtime validators.
	data := strings.ReplaceAll(string(definitionData), "\r\n", "\n")
	got := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	const want = "bf30afb7ac251e3e22c037b7a685f60ef6603031b5484c0d08b1fa0bbe86d460"
	if got != want {
		t.Fatalf("2026-07-28 schema differs from ext-tasks commit 899c1bbc869567670093face3591b39c28ce3219: sha256=%s", got)
	}
}
