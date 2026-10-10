package control

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"
)

// sshKeyGeneratePEM creates a fresh Ed25519 pair and returns its unencrypted
// OpenSSH private key PEM.
func sshKeyGeneratePEM() (string, error) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate Ed25519 SSH key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "")
	if err != nil {
		return "", fmt.Errorf("marshal OpenSSH private key: %w", err)
	}
	return string(pem.EncodeToMemory(block)), nil
}

// sshKeyReadPrivateKeyFile reads the private key PEM stored at path, returning
// the empty string when there is no usable file. A key persisted in the legacy
// PKCS#8 PEM format (which OpenSSH clients cannot load) is migrated in place to
// the native OpenSSH format; the derived public key does not change.
func sshKeyReadPrivateKeyFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		if sshKeyMissing(err) {
			return "", nil
		}
		return "", fmt.Errorf("stat SSH private key %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if sshKeyMissing(err) {
			return "", nil
		}
		return "", fmt.Errorf("read SSH private key %s: %w", path, err)
	}
	privateKey := string(raw)
	if strings.TrimSpace(privateKey) == "" {
		return "", nil
	}

	if !strings.HasPrefix(strings.TrimSpace(privateKey), openSSHPrivateKeyHeader) {
		migrated, err := sshKeyMigrateToOpenSSH(privateKey)
		if err != nil {
			return "", fmt.Errorf("migrate SSH private key %s: %w", path, err)
		}
		if err := sshKeyWriteFile(path, migrated, false); err != nil {
			return "", err
		}
		return migrated, nil
	}

	// OpenSSH refuses to load a private key that group/other can read; keep an
	// existing file hardened even when this process did not create it.
	if err := os.Chmod(path, 0o600); err != nil {
		return "", fmt.Errorf("restrict permissions on SSH private key %s: %w", path, err)
	}
	return privateKey, nil
}

// sshKeyMigrateToOpenSSH re-wraps an unencrypted PKCS#8 (or PKCS#1) PEM private
// key into the OpenSSH container format.
func sshKeyMigrateToOpenSSH(privateKeyPEM string) (string, error) {
	raw, err := ssh.ParseRawPrivateKey([]byte(privateKeyPEM))
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(raw, "")
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(block)), nil
}

// sshKeyWriteFile writes a private key PEM to path with mode 0600, creating the
// parent directories with mode 0700. When exclusive is true an existing file is
// never overwritten.
func sshKeyWriteFile(path, privateKeyPEM string, exclusive bool) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create SSH key directory %s: %w", directory, err)
	}

	flags := os.O_WRONLY | os.O_CREATE
	if exclusive {
		flags |= os.O_EXCL
	} else {
		flags |= os.O_TRUNC
	}
	file, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(privateKeyPEM); err != nil {
		file.Close()
		return fmt.Errorf("write SSH private key %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("write SSH private key %s: %w", path, err)
	}
	// The umask may have narrowed the creation mode, and a pre-existing file
	// keeps its own permissions: OpenSSH refuses a key others can read.
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("restrict permissions on SSH private key %s: %w", path, err)
	}
	return nil
}

// sshKeyFileExists reports whether path names an existing regular file.
func sshKeyFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// sshKeyMissing reports whether err means "there is no key file here": ENOENT
// for an absent file, ENOTDIR for a path component that is not a directory
// (e.g. a misconfigured data directory).
func sshKeyMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
