package sourcecatalog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKnownHostsWriteTargetDoesNotDependOnExistingTrustFiles(t *testing.T) {
	for _, key := range []string{"MCP_SSH_KEY_DIR", "MCP_DATA_DIR", "PLATFORM_ROOT"} {
		unsetEnv(t, key)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	want := filepath.Join(home, ".ssh", "known_hosts")
	// This must hold before the user's file exists, even on CI hosts which
	// install /etc/ssh/ssh_known_hosts. Checking trust files is a read concern;
	// their presence must not redirect writes away from the user's location.
	if got := knownHostsWritePath(); got != want {
		t.Fatalf("missing user file: write target=%q, want %q", got, want)
	}
	if err := os.MkdirAll(filepath.Dir(want), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(want, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := knownHostsWritePath(); got != want {
		t.Fatalf("existing user file: write target=%q, want %q", got, want)
	}
	// An explicit Manager state directory still takes precedence whether or
	// not it exists. No test writes into the real system trust directory.
	state := filepath.Join(t.TempDir(), "state")
	t.Setenv("MCP_SSH_KEY_DIR", state)
	if got, want := knownHostsWritePath(), filepath.Join(state, "known_hosts"); got != want {
		t.Fatalf("manager state: write target=%q, want %q", got, want)
	}
}
