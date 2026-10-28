package adminapi

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/sshkeys"
)

// --- SSH public key ------------------------------------------------------

func TestSettingsSSHPublicKey(t *testing.T) {
	fixture := newAPIFixture(t, false)

	managed := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/settings/ssh-public-key", ""))
	requireKeys(t, managed, "secretRef", "managed", "publicKey")
	if managed["managed"] != true {
		t.Fatalf("managed = %#v, want the auto-generated platform key", managed)
	}
	if publicKey, _ := managed["publicKey"].(string); !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
		t.Fatalf("publicKey = %#v, want an ssh-ed25519 authorized_keys line", managed["publicKey"])
	}

	// An explicit secretRef wins and is reported as unmanaged.
	operatorKeys := sshkeys.NewSSHKeyStore(sshkeys.SSHKeyStoreOptions{Root: t.TempDir()})
	keyPath, err := operatorKeys.EnsurePrivateKeyPath(context.Background())
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	privateKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	t.Setenv("TEST_SSH_PRIVATE_KEY", string(privateKey))
	explicit := decodeObject(t, do(t, fixture.api, http.MethodPost, "/api/settings/ssh-public-key",
		`{"secretRef":"env:TEST_SSH_PRIVATE_KEY"}`))
	if explicit["managed"] != false || explicit["secretRef"] != "env:TEST_SSH_PRIVATE_KEY" {
		t.Fatalf("explicit lookup = %#v, want managed:false for the operator key", explicit)
	}
	if publicKey, _ := explicit["publicKey"].(string); !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
		t.Fatalf("publicKey = %#v, want an ssh-ed25519 line", explicit["publicKey"])
	}
}
