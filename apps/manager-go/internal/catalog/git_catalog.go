package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/catalog/gitrepo"
	"github.com/mcp-platform/manager/internal/platform"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// PlatformSSHSecretEnv names the secret reference of the platform-wide SSH
// deploy key.
const PlatformSSHSecretEnv = "MCP_GIT_SSH_SECRET"

// PlatformSecretRef returns MCP_GIT_SSH_SECRET when the operator supplied one.
// It is the last credential consulted by an `ssh-key` repository.
func PlatformSecretRef() string {
	return strings.TrimSpace(os.Getenv(PlatformSSHSecretEnv))
}

// gitCredentials carries the transport auth of one credential mode and its
// cleanup.
//
// It used to carry environment overrides for the `git` binary (GIT_SSH_COMMAND,
// the GIT_CONFIG http.extraheader pair). go-git takes a typed transport.AuthMethod
// instead, so no secret material has to be written into a temporary file or into
// the child process's environment any more — the key is parsed in memory and the
// cleanup hook is kept only so the call sites do not change shape.
type gitCredentials struct {
	auth        transport.AuthMethod
	cleanupFunc func()
}

// cleanup releases any temporary credential material.
func (c gitCredentials) cleanup() {
	if c.cleanupFunc != nil {
		c.cleanupFunc()
	}
}

// credentialEnvironment builds the Git auth for one repository.
//
// `https-token` authenticates with HTTP basic auth, the token as the password.
//
// `ssh-key` deliberately ignores the repository's own `secretRef`: an ssh-key
// repository pulls with its own generated deploy key or with the platform key,
// so this mode honours no per-repository reference at all. The precedence
// is part of the repository credential contract:
//
//  1. the repository's own deploy key — a Git host scopes a deploy key to one
//     repository, so a shared key cannot serve several, and putting the platform
//     key first would shadow every per-repository key;
//  2. MCP_GIT_SSH_SECRET, the operator-supplied platform key;
//  3. the platform-managed auto-generated key.
func (s *Service) credentialEnvironment(ctx context.Context, spec contracts.RepositorySpec) (gitCredentials, error) {
	switch spec.Auth {
	case contracts.RepositoryAuthHTTPSToken:
		if strings.TrimSpace(spec.SecretRef) == "" {
			return gitCredentials{}, nil
		}
		token, err := platform.ReadSecret(spec.SecretRef)
		if err != nil {
			return gitCredentials{}, err
		}
		user := spec.Username
		if user == "" {
			user = "oauth2"
		}
		return gitCredentials{auth: &githttp.BasicAuth{Username: user, Password: token}}, nil
	case contracts.RepositoryAuthSSHKey:
		if s.sshKeys != nil {
			repoKeyPath, err := s.sshKeys.RepositoryKeyPath(ctx, spec.ID)
			if err != nil {
				return gitCredentials{}, err
			}
			if repoKeyPath != "" {
				return sshKeyCredentialsFromFile(repoKeyPath, spec.URL)
			}
		}
		if reference := PlatformSecretRef(); reference != "" {
			key, err := platform.ReadSecret(reference)
			if err != nil {
				return gitCredentials{}, err
			}
			return sshKeyCredentials([]byte(key), spec.URL)
		}
		if s.sshKeys != nil {
			platformKeyPath, err := s.sshKeys.PlatformPrivateKeyPath(ctx)
			if err != nil {
				return gitCredentials{}, err
			}
			if platformKeyPath != "" {
				return sshKeyCredentialsFromFile(platformKeyPath, spec.URL)
			}
		}
		return gitCredentials{}, nil
	default:
		return gitCredentials{}, nil
	}
}

// sshKeyCredentialsFromFile builds SSH auth from a private key file the key
// store manages.
//
// The file is read, not copied: it is written with 0600 permissions by the key
// store, and go-git only needs the bytes.
func sshKeyCredentialsFromFile(path, remoteURL string) (gitCredentials, error) {
	info, err := os.Stat(path)
	if err != nil {
		return gitCredentials{}, fmt.Errorf("SSH private key %s is not readable: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return gitCredentials{}, fmt.Errorf("SSH private key %s is not a regular file", path)
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return gitCredentials{}, fmt.Errorf("SSH private key %s is not readable: %w", path, err)
	}
	return sshKeyCredentials(key, remoteURL)
}

// sshKeyCredentials builds SSH auth from PEM key material.
func sshKeyCredentials(key []byte, remoteURL string) (gitCredentials, error) {
	auth, err := gitssh.NewPublicKeys(sshUsername(remoteURL), key, "")
	if err != nil {
		var missing *gossh.PassphraseMissingError
		if errors.As(err, &missing) {
			return gitCredentials{}, errors.New("SSH private key is passphrase-protected; the key store does not manage passphrases")
		}
		return gitCredentials{}, fmt.Errorf("parse SSH private key: %w", err)
	}
	auth.HostKeyCallback = acceptNewHostKey()
	return gitCredentials{auth: auth}, nil
}

// sshUsername returns the SSH user to authenticate as.
//
// The old implementation left this to the ssh binary, which read the user out
// of the remote URL (`git@host:path`). go-git only consults the URL user when no
// auth method is supplied, so it has to be given explicitly here.
func sshUsername(remoteURL string) string {
	endpoint, err := transport.NewEndpoint(strings.TrimSpace(remoteURL))
	if err == nil && endpoint.User != "" {
		return endpoint.User
	}
	return gitssh.DefaultUsername
}

// acceptNewHostKey verifies a host against known_hosts when one is available and
// accepts a host it has never seen, which is what the previous
// `-o StrictHostKeyChecking=accept-new` asked ssh for.
//
// A *changed* key for a known host is still rejected: that is the difference
// between accept-new and no verification at all, and it is the only protection
// against a silently replaced Git host.
//
// A newly accepted key is appended to the Manager's own known_hosts file, which
// is what turns this into trust-on-first-use rather than "accept whatever is
// presented": ssh's accept-new writes the key it just saw into known_hosts, and
// without that write every connection accepts a fresh key and a later
// substitution is undetectable. The append is best-effort — a read-only
// filesystem must never fail the sync — and a failure is logged.
func acceptNewHostKey() gossh.HostKeyCallback {
	verify := knownHostsVerifier(knownHostsFiles())
	return func(hostname string, remote net.Addr, key gossh.PublicKey) error {
		if verify == nil {
			// Nothing to pin against: accept the key and record it, so the next
			// connection has something to verify against.
			rememberHostKey(hostname, key)
			return nil
		}
		err := verify(hostname, remote, key)
		if err == nil {
			return nil
		}
		var keyError *knownhosts.KeyError
		if errors.As(err, &keyError) && len(keyError.Want) == 0 {
			// The host is simply unknown: accept it, and remember the key.
			rememberHostKey(hostname, key)
			return nil
		}
		return err
	}
}

// knownHostsVerifier builds a verifier over the known_hosts files that can be
// read, or nil when there are none.
//
// A file that cannot be parsed is dropped (and reported) instead of disabling
// verification for the files that are fine: one unreadable file must not turn
// every host into a first contact.
func knownHostsVerifier(files []string) gossh.HostKeyCallback {
	usable := make([]string, 0, len(files))
	for _, path := range files {
		if _, err := knownhosts.New(path); err != nil {
			slog.Warn("ignoring unreadable known_hosts file", "path", path, "error", err)
			continue
		}
		usable = append(usable, path)
	}
	if len(usable) == 0 {
		return nil
	}
	verify, err := knownhosts.New(usable...)
	if err != nil {
		slog.Warn("ignoring unreadable known_hosts; host keys will not be verified", "files", usable, "error", err)
		return nil
	}
	return verify
}

// knownHostsFiles lists every known_hosts candidate that exists, the way ssh
// reads the user's file and the system-wide one.
func knownHostsFiles() []string {
	files := []string{}
	for _, path := range knownHostsCandidates() {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			files = append(files, path)
		}
	}
	return files
}

// knownHostsWritePath is the file a newly accepted key is appended to: the
// Manager's own state file when a state directory can be resolved, otherwise the
// user's ssh default. System-wide trust files are read-only inputs, never a
// fallback write target. It returns "" when neither writable location resolves.
//
// The write target is also one of the read candidates, so a key recorded here is
// verified on the next connection — a key appended to a file nothing reads would
// pin nothing.
func knownHostsWritePath() string {
	if path := managerKnownHostsFile(); path != "" {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".ssh", "known_hosts")
	}
	return ""
}

// knownHostsCandidates lists the known_hosts files the Manager consults, in
// priority order: its own state file, the ssh default, and the system-wide file.
func knownHostsCandidates() []string {
	candidates := []string{}
	if path := managerKnownHostsFile(); path != "" {
		candidates = append(candidates, path)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".ssh", "known_hosts"))
	}
	return append(candidates, "/etc/ssh/ssh_known_hosts")
}

// managerKnownHostsFile returns the Manager's own known_hosts file, or "" when no
// state directory can be resolved.
//
// The file lives in the Manager's SSH state directory — the directory that
// already holds the deploy keys: MCP_SSH_KEY_DIR (compose mounts it as the
// `git-ssh-key` volume and Helm can point it at a PVC), else <MCP_DATA_DIR>/ssh
// (the image defaults MCP_DATA_DIR to /app/state), else <PLATFORM_ROOT>/data/ssh.
// It does not have to exist: the first accepted key creates it.
func managerKnownHostsFile() string {
	directory := managerSSHStateDirectory()
	if directory == "" {
		return ""
	}
	return filepath.Join(directory, "known_hosts")
}

// managerSSHStateDirectory resolves MCP_SSH_KEY_DIR the way
// bootstrap.resolveDataDir resolves MCP_DATA_DIR: the environment first, then the
// platform root. It returns "" when neither is configured, in which case the ssh
// default location is used.
func managerSSHStateDirectory() string {
	if directory := strings.TrimSpace(os.Getenv("MCP_SSH_KEY_DIR")); directory != "" {
		return filepath.Clean(directory)
	}
	dataDir := strings.TrimSpace(os.Getenv("MCP_DATA_DIR"))
	if dataDir == "" {
		root := strings.TrimSpace(os.Getenv("PLATFORM_ROOT"))
		if root == "" {
			return ""
		}
		dataDir = filepath.Join(root, "data")
	}
	return filepath.Join(filepath.Clean(dataDir), "ssh")
}

// rememberHostKey appends a newly accepted host key to knownHostsWritePath(), the
// write `ssh -o StrictHostKeyChecking=accept-new` performs.
//
// It is best-effort by contract: a read-only or full filesystem must not fail the
// sync, so a failure is logged and the connection stays accepted. The directory
// and file get the permissions ssh gives them (0700/0600).
func rememberHostKey(hostname string, key gossh.PublicKey) {
	path := knownHostsWritePath()
	if path == "" {
		return
	}
	if err := appendKnownHost(path, hostname, key); err != nil {
		slog.Warn("could not record an accepted host key; trust-on-first-use will not persist",
			"path", path, "host", hostname, "error", err)
		return
	}
	slog.Info("recorded a newly accepted SSH host key", "path", path, "host", knownhosts.Normalize(hostname))
}

// appendKnownHost writes one known_hosts line, creating the file (and its
// directory) when needed.
func appendKnownHost(path, hostname string, key gossh.PublicKey) error {
	if directory := filepath.Dir(path); directory != "" && directory != "." {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	// knownhosts.Line renders the shape ssh writes, and normalizes the address
	// (dropping the default port, bracketing a non-default one), so the line
	// verifies on the next connection.
	if _, err := file.WriteString(knownhosts.Line([]string{hostname}, key) + "\n"); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

var fullCommitPattern = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// resolveCommit resolves a short ref, a fully-qualified ref or a 40-character
// SHA to the commit it names.
//
// Neither qualified name exists verbatim after the fetch: branches land in
// refs/remotes/origin/* and tags in refs/tags/*, so the ref is qualified again
// here. An explicit ref must resolve exactly; it never falls back to the
// default branch, which would build and pin an unexpected commit.
func resolveCommit(repository gitrepo.Repository, ref string) (string, error) {
	candidates := []string{}
	if fullCommitPattern.MatchString(ref) {
		candidates = append(candidates, ref)
	}
	short := strings.TrimPrefix(ref, "refs/heads/")
	short = strings.TrimPrefix(short, "refs/tags/")
	asBranch := "refs/remotes/origin/" + short
	asTag := "refs/tags/" + short
	if strings.HasPrefix(ref, "refs/tags/") {
		candidates = append(candidates, asTag, asBranch)
	} else {
		candidates = append(candidates, asBranch, asTag)
	}
	for _, candidate := range candidates {
		hash, err := repository.Resolve(candidate)
		if err != nil {
			continue
		}
		return hash.String(), nil
	}
	return "", fmt.Errorf("ref %q could not be resolved in the repository", ref)
}

// cloneCheckout selects filtered transfer when the opener supports it.
func (s *Service) cloneCheckout(ctx context.Context, url, directory, ref string, selection []string, auth transport.AuthMethod) (gitrepo.Repository, error) {
	if selected, ok := s.git.(interface {
		CloneSelected(context.Context, string, string, string, []string, transport.AuthMethod) (gitrepo.Repository, error)
	}); ok {
		return selected.CloneSelected(ctx, url, directory, ref, selection, auth)
	}
	return s.git.Clone(ctx, url, directory, ref, auth)
}

// HydrateBuildContext makes the pinned commit's build directory available even
// when the catalog originally selected another directory or only root files.
func (s *Service) HydrateBuildContext(ctx context.Context, spec contracts.RepositorySpec, commit plumbing.Hash, selection []string) error {
	directory := s.CheckoutDirectory(spec.ID)
	return s.locks.RunContext(ctx, directory, func() error {
		repository, err := s.git.Open(directory)
		if err != nil {
			return err
		}
		partial, ok := repository.(interface {
			HydrateSelected(context.Context, plumbing.Hash, []string, transport.AuthMethod) error
		})
		if !ok {
			return nil
		}
		if state, ok := repository.(interface{ IsPartial() bool }); ok && !state.IsPartial() {
			return nil
		}
		credentials, err := s.credentialEnvironment(ctx, spec)
		if err != nil {
			return err
		}
		defer credentials.cleanup()
		return partial.HydrateSelected(ctx, commit, selection, credentials.auth)
	})
}

// syncCheckout performs the clone/fetch/materialize/scan sequence for one
// repository. The caller must hold the checkout's keyed lock.
func (s *Service) syncCheckout(ctx context.Context, spec contracts.RepositorySpec) CatalogEntry {
	directory := s.CheckoutDirectory(spec.ID)
	syncedAt := time.Now().UTC().Format(time.RFC3339Nano)
	fail := func(message string) CatalogEntry {
		return failedEntry(spec, directory, message)
	}
	selection, err := parseSelectedMCPs(spec.MCPSelection)
	if err != nil {
		return fail(err.Error())
	}

	credentials, err := s.credentialEnvironment(ctx, spec)
	if err != nil {
		return fail(err.Error())
	}
	defer credentials.cleanup()

	if err := os.MkdirAll(filepath.Dir(directory), 0o755); err != nil {
		return fail(err.Error())
	}
	var repository gitrepo.Repository
	if !s.git.IsRepository(directory) {
		if err := os.RemoveAll(directory); err != nil {
			return fail(err.Error())
		}
		repository, err = s.cloneCheckout(ctx, spec.URL, directory, spec.Ref, selection.IDs(), credentials.auth)
		if err != nil {
			return fail(fmt.Sprintf("git clone failed: %s", err))
		}
	} else {
		repository, err = s.git.Open(directory)
		if err != nil {
			return fail(fmt.Sprintf("git open failed: %s", err))
		}
		remoteURL, err := repository.RemoteURL()
		if err != nil {
			return fail(fmt.Sprintf("git origin failed: %s", err))
		}
		if !gitrepo.SameRemoteURL(remoteURL, spec.URL) {
			if err := os.RemoveAll(directory); err != nil {
				return fail(err.Error())
			}
			repository, err = s.cloneCheckout(ctx, spec.URL, directory, spec.Ref, selection.IDs(), credentials.auth)
			if err != nil {
				return fail(fmt.Sprintf("git clone failed: %s", err))
			}
		}
	}
	if err := repository.Fetch(ctx, spec.Ref, credentials.auth); err != nil {
		return fail(fmt.Sprintf("git fetch failed: %s", err))
	}
	commit, err := resolveCommit(repository, spec.Ref)
	if err != nil {
		return fail(err.Error())
	}
	if partial, ok := repository.(interface {
		HydrateSelected(context.Context, plumbing.Hash, []string, transport.AuthMethod) error
	}); ok {
		if err := partial.HydrateSelected(ctx, plumbing.NewHash(commit), selection.IDs(), credentials.auth); err != nil {
			return fail(fmt.Sprintf("git blob fetch failed: %s", err))
		}
	}
	// Materialize is where the old `sparse-checkout init --cone` /
	// `set --skip-checks` / `checkout --force --detach` / `clean -fdx` sequence
	// collapsed into one operation. Its cone semantics are the catalogue's:
	// root files always, plus the selected top-level directories.
	if err := repository.Materialize(plumbing.NewHash(commit), selection.IDs()); err != nil {
		return fail(fmt.Sprintf("git checkout failed: %s", err))
	}

	scan, err := Scan(ScanOptions{
		RepoID:                spec.ID,
		Commit:                commit,
		Root:                  directory,
		DefaultImageNamespace: s.imageNamespace,
	})
	if err != nil {
		return fail(err.Error())
	}
	for _, issue := range scan.Issues {
		slog.Warn("catalog scan issue", "repoId", spec.ID, "path", issue.Path, "message", issue.Message)
	}
	issues := make([]contracts.RepositoryScanIssue, 0, len(scan.Issues))
	for _, issue := range scan.Issues {
		issues = append(issues, contracts.RepositoryScanIssue{Subdir: issue.Path, Message: issue.Message})
	}
	mcps := make(map[string]contracts.CatalogMcp, len(scan.Mcps))
	for _, mcp := range scan.Mcps {
		if selection.IncludesSubdir(mcp.Subdir) {
			mcps[mcp.ID] = mcp
		}
	}
	if selection.Enabled() {
		// Validation is against the repository's directories, never against a
		// manifest: the selection names top-level directories, a selected
		// directory may legitimately hold no mcp.yaml at all, and the `id` a
		// manifest declares has no bearing on what gets pulled.
		for _, name := range selection.IDs() {
			if info, err := os.Stat(filepath.Join(directory, name)); err == nil && info.IsDir() {
				continue
			}
			issues = append(issues, contracts.RepositoryScanIssue{
				Subdir:  name,
				Message: "selected directory was not found in the repository; mcpSelection.mcpIds must name a top-level directory",
			})
		}
	}
	return CatalogEntry{
		Spec: spec,
		Checkout: &contracts.RepositoryCheckout{
			Directory: directory,
			Commit:    commit,
			SyncedAt:  syncedAt,
			Issues:    issues,
		},
		Mcps: mcps,
	}
}

// failedEntry records a sync failure in the catalog entry.
func failedEntry(spec contracts.RepositorySpec, directory, message string) CatalogEntry {
	return CatalogEntry{
		Spec: spec,
		Checkout: &contracts.RepositoryCheckout{
			Directory: directory,
			SyncedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		},
		Mcps:  map[string]contracts.CatalogMcp{},
		Error: message,
	}
}
