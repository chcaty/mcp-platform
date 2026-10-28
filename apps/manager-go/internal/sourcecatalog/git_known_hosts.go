package sourcecatalog

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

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
