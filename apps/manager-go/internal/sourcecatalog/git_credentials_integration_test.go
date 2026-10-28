package sourcecatalog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/mcp-platform/contracts"
	gossh "golang.org/x/crypto/ssh"
)

// testSSHKey is a generated OpenSSH private key written to disk, together with
// the fingerprint a caller can check the parsed result against.
type testSSHKey struct {
	path        string
	pem         string
	fingerprint string
}

// writeTestSSHKey writes a real, parseable OpenSSH private key.
//
// It has to be real now: the credential path parses key material in process with
// golang.org/x/crypto/ssh, where it used to hand a file path to the ssh binary
// and never look at the bytes.
func writeTestSSHKey(t *testing.T, directory string) testSSHKey {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate test key: %v", err)
	}
	block, err := gossh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatalf("marshal test key: %v", err)
	}
	encoded := pem.EncodeToMemory(block)
	path := filepath.Join(directory, "id_ed25519")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatalf("write test key: %v", err)
	}
	signer, err := gossh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("signer from test key: %v", err)
	}
	return testSSHKey{path: path, pem: string(encoded), fingerprint: gossh.FingerprintSHA256(signer.PublicKey())}
}

// sshAuthFingerprint returns the fingerprint of the key an SSH auth method signs
// with, so a test can prove *which* key was selected.
func sshAuthFingerprint(t *testing.T, auth transport.AuthMethod) string {
	t.Helper()
	publicKeys, ok := auth.(*gitssh.PublicKeys)
	if !ok {
		t.Fatalf("auth = %T, want *ssh.PublicKeys", auth)
	}
	return gossh.FingerprintSHA256(publicKeys.Signer.PublicKey())
}

// TestCredentialEnvironment pins how each credential mode authenticates now that
// no git (and no ssh) process is involved: an https token becomes HTTP basic
// auth, and an ssh key becomes an in-process signer.
func TestCredentialEnvironment(t *testing.T) {
	service := newCredentialTestService(t)
	credentials, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID:        "demo",
		Auth:      contracts.RepositoryAuthHTTPSToken,
		Username:  "ci",
		SecretRef: "env:CATALOG_TEST_TOKEN",
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(https-token): %v", err)
	}
	basic, ok := credentials.auth.(*githttp.BasicAuth)
	if !ok {
		t.Fatalf("auth = %T, want *http.BasicAuth", credentials.auth)
	}
	// The token is the password, exactly as the http.extraheader the old
	// implementation injected carried it.
	if basic.Username != "ci" || basic.Password != "s3cret" {
		t.Fatalf("basic auth = %q/%q, want ci/s3cret", basic.Username, basic.Password)
	}

	// A repository without a secret authenticates anonymously rather than
	// failing: a public repository is a normal configuration.
	anonymous, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID: "demo", Auth: contracts.RepositoryAuthHTTPSToken,
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(anonymous): %v", err)
	}
	if anonymous.auth != nil {
		t.Fatalf("auth = %#v, want none", anonymous.auth)
	}

	// The default https user matches the old `oauth2` fallback, which is what a
	// token-protected registry expects when no username is configured.
	def, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID: "demo", Auth: contracts.RepositoryAuthHTTPSToken, SecretRef: "env:CATALOG_TEST_TOKEN",
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(default user): %v", err)
	}
	if basic, ok := def.auth.(*githttp.BasicAuth); !ok || basic.Username != "oauth2" {
		t.Fatalf("auth = %#v, want the oauth2 default user", def.auth)
	}

	key := writeTestSSHKey(t, t.TempDir())
	t.Setenv(PlatformSSHSecretEnv, "env:CATALOG_TEST_KEY")
	t.Setenv("CATALOG_TEST_KEY", key.pem)
	// The repository's own secretRef is deliberately ignored for ssh-key.
	credentials, err = service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID:        "demo",
		Auth:      contracts.RepositoryAuthSSHKey,
		URL:       "git@example.com:org/repo.git",
		SecretRef: "env:CATALOG_TEST_IGNORED_SECRET",
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(ssh-key): %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != key.fingerprint {
		t.Fatalf("signed with %s, want the platform secret %s", got, key.fingerprint)
	}
	// The user comes from the remote URL, which is where the ssh binary used to
	// read it from.
	publicKeys := credentials.auth.(*gitssh.PublicKeys)
	if publicKeys.User != "git" {
		t.Fatalf("ssh user = %q, want git", publicKeys.User)
	}
	// A host key policy is mandatory: go-git's default (known_hosts only) would
	// reject every host in a fresh container, where the old accept-new did not.
	if publicKeys.HostKeyCallback == nil {
		t.Fatal("SSH auth must carry a host key policy")
	}

	// An unparseable key is reported here rather than as an opaque
	// authentication failure inside the transport.
	t.Setenv("CATALOG_TEST_KEY", "not a key")
	if _, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID: "demo", Auth: contracts.RepositoryAuthSSHKey, URL: "git@example.com:org/repo.git",
	}); err == nil {
		t.Fatal("an unparseable key must be reported")
	}
}

// credentialTestService builds a catalog service with no store, for the
// credential-environment tests only.
func newCredentialTestService(t *testing.T) *Service {
	t.Helper()
	t.Setenv("CATALOG_TEST_TOKEN", "s3cret")
	return New(Options{Root: t.TempDir()})
}

// sshKeyProviderStub resolves the key paths a catalogue pull may use.
type sshKeyProviderStub struct {
	repositoryKeyPath string
	platformKeyPath   string
	err               error
}

func (s sshKeyProviderStub) RepositoryKeyPath(context.Context, string) (string, error) {
	return s.repositoryKeyPath, s.err
}

func (s sshKeyProviderStub) PlatformPrivateKeyPath(context.Context) (string, error) {
	return s.platformKeyPath, s.err
}

// TestCredentialEnvironmentPrefersTheRepositoryKey pins the precedence the Go
// implementation was missing entirely: it only ever used MCP_GIT_SSH_SECRET, so
// a per-repository deploy key generated by the Console and pasted into Gitea
// never took effect, and the platform-managed fallback key was never used when
// no secret was configured.
func TestCredentialEnvironmentPrefersTheRepositoryKey(t *testing.T) {
	repositoryKey := writeTestSSHKey(t, t.TempDir())
	platformKey := writeTestSSHKey(t, t.TempDir())
	operatorKey := writeTestSSHKey(t, t.TempDir())
	t.Setenv(PlatformSSHSecretEnv, "env:CATALOG_TEST_KEY")
	t.Setenv("CATALOG_TEST_KEY", operatorKey.pem)

	spec := contracts.RepositorySpec{ID: "demo", Auth: contracts.RepositoryAuthSSHKey, URL: "git@example.com:org/repo.git"}

	// The repository's own deploy key wins, even though both an operator secret
	// and a platform key exist.
	service := New(Options{Root: t.TempDir(), SSHKeys: sshKeyProviderStub{repositoryKeyPath: repositoryKey.path}})
	credentials, err := service.credentialEnvironment(context.Background(), spec)
	if err != nil {
		t.Fatalf("credentialEnvironment: %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != repositoryKey.fingerprint {
		t.Fatalf("signed with %s, want the repository key %s", got, repositoryKey.fingerprint)
	}
	// The managed file is read directly, so loading credentials must leave it alone.
	if _, err := os.Stat(repositoryKey.path); err != nil {
		t.Fatalf("the managed key file must remain in place: %v", err)
	}

	// The operator secret wins over the platform-managed key.
	service = New(Options{Root: t.TempDir(), SSHKeys: sshKeyProviderStub{platformKeyPath: platformKey.path}})
	credentials, err = service.credentialEnvironment(context.Background(), spec)
	if err != nil {
		t.Fatalf("credentialEnvironment: %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != operatorKey.fingerprint {
		t.Fatalf("signed with %s, want the operator secret %s", got, operatorKey.fingerprint)
	}

	// Without an operator secret the platform-managed key is the fallback.
	t.Setenv(PlatformSSHSecretEnv, "")
	credentials, err = service.credentialEnvironment(context.Background(), spec)
	if err != nil {
		t.Fatalf("credentialEnvironment: %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != platformKey.fingerprint {
		t.Fatalf("signed with %s, want the platform-managed key %s", got, platformKey.fingerprint)
	}

	// A missing managed file is an error rather than an unauthenticated pull:
	// the transport would otherwise report an opaque authentication failure.
	service = New(Options{Root: t.TempDir(), SSHKeys: sshKeyProviderStub{platformKeyPath: filepath.Join(t.TempDir(), "absent")}})
	if _, err := service.credentialEnvironment(context.Background(), spec); err == nil {
		t.Fatal("a missing managed key must be reported")
	}
}
