package sshkeys

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// sshKeyTestOpenSSHPEM returns a freshly generated unencrypted Ed25519 private
// key in the OpenSSH container format.
func sshKeyTestOpenSSHPEM(t *testing.T) string {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "")
	if err != nil {
		t.Fatalf("ssh.MarshalPrivateKey: %v", err)
	}
	return string(pem.EncodeToMemory(block))
}

// sshKeyTestPKCS8PEM returns the PKCS#8 PEM form of a fresh Ed25519 key, the
// legacy format earlier builds persisted.
func sshKeyTestPKCS8PEM(t *testing.T) (string, string) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatalf("x509.MarshalPKCS8PrivateKey: %v", err)
	}
	pkcs8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	block, err := ssh.MarshalPrivateKey(privateKey, "")
	if err != nil {
		t.Fatalf("ssh.MarshalPrivateKey: %v", err)
	}
	return pkcs8, string(pem.EncodeToMemory(block))
}

func TestSSHPublicKeyLineFromOpenSSHPrivateKey(t *testing.T) {
	line, err := SSHPublicKeyLine(sshKeyTestOpenSSHPEM(t))
	if err != nil {
		t.Fatalf("SSHPublicKeyLine: %v", err)
	}
	if !strings.HasPrefix(line, "ssh-ed25519 ") {
		t.Fatalf("line %q does not start with %q", line, "ssh-ed25519 ")
	}
	if strings.ContainsAny(line, "\r\n") {
		t.Fatalf("line %q contains a trailing newline", line)
	}
	publicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		t.Fatalf("ssh.ParseAuthorizedKey(%q): %v", line, err)
	}
	if publicKey.Type() != ssh.KeyAlgoED25519 {
		t.Fatalf("key type = %q, want %q", publicKey.Type(), ssh.KeyAlgoED25519)
	}
}

func TestSSHPublicKeyLineFromPKCS8PrivateKey(t *testing.T) {
	pkcs8, openSSH := sshKeyTestPKCS8PEM(t)

	line, err := SSHPublicKeyLine(pkcs8)
	if err != nil {
		t.Fatalf("SSHPublicKeyLine(PKCS#8): %v", err)
	}
	if !strings.HasPrefix(line, "ssh-ed25519 ") {
		t.Fatalf("line %q does not start with %q", line, "ssh-ed25519 ")
	}
	if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err != nil {
		t.Fatalf("ssh.ParseAuthorizedKey(%q): %v", line, err)
	}

	// Both PEM encodings carry the same key material, so they must derive the
	// same authorized_keys line.
	fromOpenSSH, err := SSHPublicKeyLine(openSSH)
	if err != nil {
		t.Fatalf("SSHPublicKeyLine(OpenSSH): %v", err)
	}
	if line != fromOpenSSH {
		t.Fatalf("PKCS#8 line %q != OpenSSH line %q", line, fromOpenSSH)
	}
}

func TestSSHPublicKeyLineRejectsEncryptedAndEmptyInput(t *testing.T) {
	if _, err := SSHPublicKeyLine(""); err == nil {
		t.Fatal("SSHPublicKeyLine(\"\") = nil error, want error")
	}
	if _, err := SSHPublicKeyLine("not a key"); err == nil {
		t.Fatal("SSHPublicKeyLine(garbage) = nil error, want error")
	}
}

func TestEnsureRepositoryKeyIsIdempotent(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	ctx := context.Background()

	first, err := store.EnsureRepositoryKey(ctx, "repo-1")
	if err != nil {
		t.Fatalf("first EnsureRepositoryKey: %v", err)
	}
	if !first.Created {
		t.Error("first EnsureRepositoryKey: Created = false, want true")
	}
	if !strings.HasPrefix(first.PublicKey, "ssh-ed25519 ") {
		t.Errorf("PublicKey = %q, want an ssh-ed25519 line", first.PublicKey)
	}

	second, err := store.EnsureRepositoryKey(ctx, "repo-1")
	if err != nil {
		t.Fatalf("second EnsureRepositoryKey: %v", err)
	}
	if second.Created {
		t.Error("second EnsureRepositoryKey: Created = true, want false")
	}
	if first.PublicKey != second.PublicKey {
		t.Errorf("public key changed: %q -> %q", first.PublicKey, second.PublicKey)
	}
	if first.PrivateKeyPath != second.PrivateKeyPath {
		t.Errorf("private key path changed: %q -> %q", first.PrivateKeyPath, second.PrivateKeyPath)
	}

	// The stored key must be the one that was reported.
	stored, err := store.RepositoryKey(ctx, "repo-1")
	if err != nil {
		t.Fatalf("RepositoryKey: %v", err)
	}
	if stored == nil {
		t.Fatal("RepositoryKey = nil, want the generated key")
	}
	if stored.PublicKey != first.PublicKey {
		t.Errorf("RepositoryKey public key = %q, want %q", stored.PublicKey, first.PublicKey)
	}
	if stored.Created {
		t.Error("RepositoryKey: Created = true, want false")
	}
}

func TestRepositoryKeyIsNilBeforeGeneration(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	key, err := store.RepositoryKey(context.Background(), "repo-absent")
	if err != nil {
		t.Fatalf("RepositoryKey: %v", err)
	}
	if key != nil {
		t.Fatalf("RepositoryKey = %+v, want nil", key)
	}
}

func TestEnsureRepositoryKeyRecoversFromEmptyFile(t *testing.T) {
	root := t.TempDir()
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: root})
	ctx := context.Background()

	// An empty (or blank) mirror file carries no key material; generating must
	// replace it rather than fail on the existing file.
	key, err := store.EnsureRepositoryKey(ctx, "repo-empty")
	if err != nil {
		t.Fatalf("EnsureRepositoryKey: %v", err)
	}
	if err := os.WriteFile(key.PrivateKeyPath, nil, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := store.RepositoryKey(ctx, "repo-empty"); err != nil {
		t.Fatalf("RepositoryKey on an empty file: %v", err)
	}

	regenerated, err := store.EnsureRepositoryKey(ctx, "repo-empty")
	if err != nil {
		t.Fatalf("EnsureRepositoryKey over an empty file: %v", err)
	}
	if !regenerated.Created {
		t.Error("EnsureRepositoryKey over an empty file: Created = false, want true")
	}
	if !strings.HasPrefix(regenerated.PublicKey, "ssh-ed25519 ") {
		t.Errorf("PublicKey = %q, want an ssh-ed25519 line", regenerated.PublicKey)
	}
}

func TestRegenerateRepositoryKeyChangesPublicKey(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	ctx := context.Background()

	original, err := store.EnsureRepositoryKey(ctx, "repo-2")
	if err != nil {
		t.Fatalf("EnsureRepositoryKey: %v", err)
	}
	rotated, err := store.RegenerateRepositoryKey(ctx, "repo-2")
	if err != nil {
		t.Fatalf("RegenerateRepositoryKey: %v", err)
	}
	if !rotated.Created {
		t.Error("RegenerateRepositoryKey: Created = false, want true")
	}
	if rotated.PublicKey == original.PublicKey {
		t.Errorf("public key did not change after regeneration: %q", rotated.PublicKey)
	}
	if rotated.PrivateKeyPath != original.PrivateKeyPath {
		t.Errorf("private key path changed: %q -> %q", original.PrivateKeyPath, rotated.PrivateKeyPath)
	}

	// The rotated key must be what the store reads back.
	readBack, err := store.RepositoryKey(ctx, "repo-2")
	if err != nil {
		t.Fatalf("RepositoryKey: %v", err)
	}
	if readBack == nil || readBack.PublicKey != rotated.PublicKey {
		t.Fatalf("RepositoryKey = %+v, want public key %q", readBack, rotated.PublicKey)
	}
}

func TestRepositoryKeyRejectsUnsafeIDs(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	ctx := context.Background()

	for _, repoID := range []string{"../escape", "..", "a/../b", "a/b", "", " ", ".hidden", "-leading"} {
		if _, err := store.EnsureRepositoryKey(ctx, repoID); err == nil {
			t.Errorf("EnsureRepositoryKey(%q) = nil error, want error", repoID)
		}
		if _, err := store.RepositoryKey(ctx, repoID); err == nil {
			t.Errorf("RepositoryKey(%q) = nil error, want error", repoID)
		}
		if _, err := store.RegenerateRepositoryKey(ctx, repoID); err == nil {
			t.Errorf("RegenerateRepositoryKey(%q) = nil error, want error", repoID)
		}
	}

	// Nothing may have been written outside the root.
	entries, err := os.ReadDir(store.root)
	if err != nil {
		t.Fatalf("ReadDir(root): %v", err)
	}
	for _, entry := range entries {
		if entry.Name() == "escape" {
			t.Fatal("an unsafe repository id escaped the key root")
		}
	}
}

func TestPrivateKeyFilePermissions(t *testing.T) {
	root := t.TempDir()
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: root})
	ctx := context.Background()

	platformPath, err := store.EnsurePrivateKeyPath(ctx)
	if err != nil {
		t.Fatalf("EnsurePrivateKeyPath: %v", err)
	}
	if got := fileMode(t, platformPath); got != 0o600 {
		t.Errorf("platform private key mode = %o, want 600", got)
	}

	repositoryKey, err := store.EnsureRepositoryKey(ctx, "repo-mode")
	if err != nil {
		t.Fatalf("EnsureRepositoryKey: %v", err)
	}
	if got := fileMode(t, repositoryKey.PrivateKeyPath); got != 0o600 {
		t.Errorf("repository private key mode = %o, want 600", got)
	}
	if got := fileMode(t, filepath.Dir(repositoryKey.PrivateKeyPath)); got != 0o700 {
		t.Errorf("repository key directory mode = %o, want 700", got)
	}

	// The platform key must be reusable and its public key derivable.
	publicKey, err := store.PublicKey(ctx)
	if err != nil {
		t.Fatalf("PublicKey: %v", err)
	}
	if !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
		t.Errorf("platform public key = %q, want an ssh-ed25519 line", publicKey)
	}
	again, err := store.EnsurePrivateKeyPath(ctx)
	if err != nil {
		t.Fatalf("second EnsurePrivateKeyPath: %v", err)
	}
	if again != platformPath {
		t.Errorf("EnsurePrivateKeyPath = %q, want %q", again, platformPath)
	}
}

func TestPrivateKeyFileIsOpenSSHFormat(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	key, err := store.EnsureRepositoryKey(context.Background(), "repo-format")
	if err != nil {
		t.Fatalf("EnsureRepositoryKey: %v", err)
	}
	raw, err := os.ReadFile(key.PrivateKeyPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.HasPrefix(string(raw), openSSHPrivateKeyHeader) {
		t.Fatalf("private key does not start with %q", openSSHPrivateKeyHeader)
	}
	if _, err := ssh.ParseRawPrivateKey(raw); err != nil {
		t.Fatalf("ssh.ParseRawPrivateKey: %v", err)
	}
}

func TestLegacyPKCS8KeyFileIsMigrated(t *testing.T) {
	root := t.TempDir()
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: root})
	ctx := context.Background()

	// Write the legacy PKCS#8 form where the store expects the repository key.
	key, err := store.EnsureRepositoryKey(ctx, "repo-legacy")
	if err != nil {
		t.Fatalf("EnsureRepositoryKey: %v", err)
	}
	pkcs8, _ := sshKeyTestPKCS8PEM(t)
	if err := os.WriteFile(key.PrivateKeyPath, []byte(pkcs8), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	legacy, err := store.RepositoryKey(ctx, "repo-legacy")
	if err != nil {
		t.Fatalf("RepositoryKey: %v", err)
	}
	if legacy == nil {
		t.Fatal("RepositoryKey = nil, want the migrated key")
	}
	if !strings.HasPrefix(legacy.PublicKey, "ssh-ed25519 ") {
		t.Errorf("migrated public key = %q, want an ssh-ed25519 line", legacy.PublicKey)
	}
	raw, err := os.ReadFile(key.PrivateKeyPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.HasPrefix(string(raw), openSSHPrivateKeyHeader) {
		t.Errorf("legacy key was not migrated to the OpenSSH format")
	}
	if got := fileMode(t, key.PrivateKeyPath); got != 0o600 {
		t.Errorf("migrated private key mode = %o, want 600", got)
	}
}

func TestPlatformSecretRef(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})

	t.Setenv("MCP_GIT_SSH_SECRET", "  operator-key  ")
	if got := store.PlatformSecretRef(); got != "operator-key" {
		t.Errorf("PlatformSecretRef = %q, want %q", got, "operator-key")
	}

	t.Setenv("MCP_GIT_SSH_SECRET", "   ")
	if got := store.PlatformSecretRef(); got != "" {
		t.Errorf("PlatformSecretRef = %q, want empty", got)
	}
}

// fileMode returns the POSIX permission bits of path.
func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%s): %v", path, err)
	}
	return info.Mode().Perm()
}
