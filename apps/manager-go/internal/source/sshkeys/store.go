// Package sshkeys owns platform and repository SSH deploy keys.
package sshkeys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/semaphore"
)

// Platform-managed SSH deploy keys, generated and persisted inside the control
// plane data directory (<root>/ssh/).
//
// Two kinds of key pair live here, mirroring the TypeScript implementation's
// ssh_deploy_key rows:
//
//   - the platform-wide fallback key (<root>/id_ed25519), used by any "ssh-key"
//     repository that has no key of its own;
//   - one key per repository (<root>/repos/<repositoryId>/id_ed25519). Git hosts
//     such as Gitea scope a deploy key to a single repository, so a shared key
//     cannot serve several repositories and each repository needs its own pair.
//
// Because the keys live under the data directory — a persistent volume in
// containerized/Kubernetes deployments and a plain directory locally — they
// survive container/image updates: the same private key is reused across
// restarts, so the public key operators paste onto a Git host keeps working.
const (
	// sshKeyFileName is the file name of every private key mirror.
	sshKeyFileName = "id_ed25519"
	// sshKeyRepositorySubdirectory holds the per-repository key pairs.
	sshKeyRepositorySubdirectory = "repos"
	// sshKeyPlatformSecretEnv overrides the auto-generated platform key.
	sshKeyPlatformSecretEnv = "MCP_GIT_SSH_SECRET"
	// sshKeyDeployTable holds one row per key pair: `deploy` for the
	// platform-wide fallback and `repo:<repositoryId>` for a repository's own.
	sshKeyDeployTable = "mcp_platform.ssh_deploy_key"
	// sshKeyDeployRow is the row id of the platform-wide fallback key.
	sshKeyDeployRow = "deploy"
	// sshKeyRepositoryRowPrefix prefixes a repository-scoped row id.
	sshKeyRepositoryRowPrefix = "repo:"
)

// sshKeyIDPattern matches repository ids that are safe to interpolate into a
// path. It mirrors the TypeScript guard; the extra ".." check rejects the
// dot-only segments the character class alone would allow.
var sshKeyIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// RepositorySSHKey is the management view of a repository's deploy key.
// The private key never leaves the server: PrivateKeyPath is the path git
// reads, PublicKey is the authorized_keys line the operator pastes into the
// Git host.
type RepositorySSHKey struct {
	RepoID         string `json:"repoId"`
	PrivateKeyPath string `json:"privateKeyPath"`
	PublicKey      string `json:"publicKey"`
	Created        bool   `json:"created"`
}

// Options configures the store.
type Options struct {
	// Root is the directory that holds generated keys.
	Root string
	// Pool, when set, makes PostgreSQL the authoritative store: the private keys
	// live in `mcp_platform.ssh_deploy_key` and the files are only a mirror for
	// ssh/git. That keeps a repository's deploy key alive across a lost or
	// ephemeral data volume, which is exactly when a Git host's pasted key would
	// otherwise stop authenticating.
	Pool *pgxpool.Pool
	// Table is the schema-qualified key table. Empty uses the platform default.
	Table string
}

// Store generates and persists the platform and per-repository Ed25519
// deploy keys. It is safe for concurrent use.
type Store struct {
	root  string
	pool  *pgxpool.Pool
	table string

	// gate serializes key generation and mirror bookkeeping. Waiting honors
	// request cancellation, including when a database operation holds the gate.
	gate *semaphore.Weighted

	// mirrorErrors records failed mirror writes by path. The database stays
	// authoritative, but a caller about to hand the path to git must refuse a
	// missing or stale file rather than let ssh report an opaque auth failure.
	mirrorErrors map[string]error
}

// New creates a key store rooted at options.Root.
func New(options Options) *Store {
	table := strings.TrimSpace(options.Table)
	if table == "" {
		table = sshKeyDeployTable
	}
	return &Store{root: options.Root, pool: options.Pool, table: table, gate: semaphore.NewWeighted(1)}
}

// PlatformSecretRef returns the value of MCP_GIT_SSH_SECRET when set: an
// operator-supplied key overrides the auto-generated platform key. It returns
// the empty string when the variable is unset or blank.
func (s *Store) PlatformSecretRef() string {
	return strings.TrimSpace(os.Getenv(sshKeyPlatformSecretEnv))
}

// platformPrivateKeyPath is the absolute path of the platform fallback key.
func (s *Store) platformPrivateKeyPath() (string, error) {
	root, err := s.rootDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, sshKeyFileName), nil
}

// repositoryKeyLocation validates repoID and returns its normalised form along
// with the absolute path of its private key. Validation happens before the path
// is built, so the key can never be written outside the root directory.
func (s *Store) repositoryKeyLocation(repoID string) (string, string, error) {
	root, err := s.rootDirectory()
	if err != nil {
		return "", "", err
	}
	id, err := sshKeySafeID(repoID)
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(root, sshKeyRepositorySubdirectory, id, sshKeyFileName)
	return id, path, nil
}

// rootDirectory returns the configured key root, refusing an unset one so keys
// are never written relative to the process working directory.
func (s *Store) rootDirectory() (string, error) {
	if strings.TrimSpace(s.root) == "" {
		return "", errors.New("SSH key store root directory is not configured")
	}
	return s.root, nil
}

// sshKeySafeID guards the key directory against ids that would escape it or make
// an unusable file name. The management API validates repository ids as well;
// this is the filesystem-level defence for a value interpolated into a path.
func sshKeySafeID(repoID string) (string, error) {
	id := strings.TrimSpace(repoID)
	if !sshKeyIDPattern.MatchString(id) || strings.Contains(id, "..") {
		return "", fmt.Errorf("invalid repository id for an SSH key: %q", repoID)
	}
	return id, nil
}
