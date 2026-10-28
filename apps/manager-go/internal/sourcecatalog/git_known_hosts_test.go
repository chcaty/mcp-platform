package sourcecatalog

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// newTestHostKey generates a distinct ed25519 host key.
func newTestHostKey(t *testing.T) gossh.PublicKey {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	key, err := gossh.NewPublicKey(public)
	if err != nil {
		t.Fatalf("wrap host key: %v", err)
	}
	return key
}

// testRemoteAddr is the remote address the callback is handed; only the hostname
// string carries the identity.
func testRemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2222}
}

// unsetEnv removes a variable for one test and restores it afterwards, so a
// resolution test can exercise "not configured" without t.Setenv's empty string.
func unsetEnv(t *testing.T, key string) {
	t.Helper()
	previous, present := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if present {
			_ = os.Setenv(key, previous)
			return
		}
		_ = os.Unsetenv(key)
	})
}

// TestAcceptNewHostKeyRecordsTheKeyItAccepts pins the defect: accepting an unknown
// host key never wrote it anywhere, so every connection accepted a freshly
// presented key and a later substitution was undetectable. The key is now
// appended to the Manager's known_hosts file, which makes the second connection a
// verification against the first.
func TestAcceptNewHostKeyRecordsTheKeyItAccepts(t *testing.T) {
	stateDirectory := t.TempDir()
	t.Setenv("MCP_SSH_KEY_DIR", stateDirectory)
	path := filepath.Join(stateDirectory, "known_hosts")
	// A host that cannot already be pinned in the user's or the system's file.
	host := "tofu-" + filepath.Base(stateDirectory) + ".example.com:2222"
	key := newTestHostKey(t)

	if err := acceptNewHostKey()(host, testRemoteAddr(), key); err != nil {
		t.Fatalf("the first contact must be accepted: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the accepted key was not recorded: %v", err)
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "[tofu-"+filepath.Base(stateDirectory)+".example.com]:2222 ") {
		t.Fatalf("recorded line = %q, want a known_hosts entry for the host", line)
	}
	// The recorded line is what ssh would have written: a plain knownhosts
	// verifier accepts it.
	verify, err := knownhosts.New(path)
	if err != nil {
		t.Fatalf("the recorded file is not valid known_hosts: %v", err)
	}
	if err := verify(host, testRemoteAddr(), key); err != nil {
		t.Fatalf("the recorded key does not verify: %v", err)
	}

	// A later connection builds a fresh callback and now verifies against the
	// recorded key: the same key is accepted, a substitution is rejected.
	if err := acceptNewHostKey()(host, testRemoteAddr(), key); err != nil {
		t.Fatalf("the recorded key must be accepted on the next connection: %v", err)
	}
	if err := acceptNewHostKey()(host, testRemoteAddr(), newTestHostKey(t)); err == nil {
		t.Fatal("a substituted host key was accepted, want it rejected")
	}
}

// TestAcceptNewHostKeyAcceptsWhenTheKeyCannotBeRecorded pins the best-effort
// contract: a read-only filesystem must log and continue, never fail the sync.
func TestAcceptNewHostKeyAcceptsWhenTheKeyCannotBeRecorded(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory\n"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	// A state directory under a regular file can never be created, whatever the
	// test runs as: the append fails with ENOTDIR.
	t.Setenv("MCP_SSH_KEY_DIR", filepath.Join(blocker, "ssh"))
	host := "unwritable-" + filepath.Base(blocker) + ".example.com:2222"

	if err := acceptNewHostKey()(host, testRemoteAddr(), newTestHostKey(t)); err != nil {
		t.Fatalf("an unwritable known_hosts must not fail the connection: %v", err)
	}
	if _, err := os.Stat(filepath.Join(blocker, "ssh", "known_hosts")); err == nil {
		t.Fatal("the key was recorded into a path that cannot exist")
	}

	// Nothing was pinned, so the next connection is still a first contact and
	// still accepts.
	if err := acceptNewHostKey()(host, testRemoteAddr(), newTestHostKey(t)); err != nil {
		t.Fatalf("with nothing recorded every key is still a first contact: %v", err)
	}
}

// TestManagerKnownHostsFileFollowsTheManagerStateDirectory documents where the key
// is written: the Manager's SSH state directory (the one that holds the deploy
// keys), resolved like bootstrap resolves MCP_DATA_DIR.
func TestManagerKnownHostsFileFollowsTheManagerStateDirectory(t *testing.T) {
	t.Setenv("MCP_SSH_KEY_DIR", "/var/lib/mcp/ssh-keys")
	if got, want := managerKnownHostsFile(), filepath.Join("/var/lib/mcp/ssh-keys", "known_hosts"); got != want {
		t.Fatalf("managerKnownHostsFile() = %q, want %q", got, want)
	}

	unsetEnv(t, "MCP_SSH_KEY_DIR")
	t.Setenv("MCP_DATA_DIR", "/app/state")
	if got, want := managerKnownHostsFile(), filepath.Join("/app/state/ssh", "known_hosts"); got != want {
		t.Fatalf("managerKnownHostsFile() = %q, want %q", got, want)
	}

	unsetEnv(t, "MCP_DATA_DIR")
	t.Setenv("PLATFORM_ROOT", "/app")
	if got, want := managerKnownHostsFile(), filepath.Join("/app/data/ssh", "known_hosts"); got != want {
		t.Fatalf("managerKnownHostsFile() = %q, want %q", got, want)
	}

	// With nothing configured the ssh default is used.
	unsetEnv(t, "PLATFORM_ROOT")
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, want := knownHostsWritePath(), filepath.Join(home, ".ssh", "known_hosts"); got != want {
		t.Fatalf("knownHostsWritePath() = %q, want the ssh default %q", got, want)
	}
}
