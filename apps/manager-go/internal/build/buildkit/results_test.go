package buildkit

import (
	"strings"
	"testing"
)

// TestBuildFailureHint pins that only the base-image metadata timeout yields a
// hint, and that the hint names the image the operator has to mirror.
func TestBuildFailureHint(t *testing.T) {
	hint := buildFailureHint("failed to resolve source metadata for docker.io/library/node:20: i/o timeout")
	if hint == "" {
		t.Fatal("buildFailureHint() = empty, want an actionable hint")
	}
	if !strings.Contains(hint, "docker.io/library/node") {
		t.Fatalf("buildFailureHint() = %q, want it to name the base image", hint)
	}
	if got := buildFailureHint("pushing manifest: connection refused"); got != "" {
		t.Fatalf("buildFailureHint() = %q, want empty for a transient push failure", got)
	}
}
