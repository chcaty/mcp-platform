package sshkeys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPlatformKeyPathRejectsStaleExistingMirror(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	path, err := store.EnsurePrivateKeyPath(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// A failed database mirror overwrite leaves this valid older key in place.
	store.mirrorErrors = map[string]error{path: os.ErrPermission}
	if got, err := store.EnsurePrivateKeyPath(context.Background()); err == nil || got != "" {
		t.Fatalf("stale mirror path = %q, error = %v", got, err)
	}
	if _, err := store.PublicKey(context.Background()); err != nil {
		t.Fatalf("public key availability should survive a mirror failure: %v", err)
	}
}

func TestMirrorErrorsRemainScopedToKeyAndRecoverOnSuccessfulWrite(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	key := sshKeyTestOpenSSHPEM(t)
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	store.materializeKeyFile(blocked, key)
	if store.mirrorFileError(blocked) == nil {
		t.Fatal("failed materialization was not recorded")
	}
	working := filepath.Join(t.TempDir(), "working")
	store.materializeKeyFile(working, key)
	if store.mirrorFileError(working) != nil || store.mirrorFileError(blocked) == nil {
		t.Fatal("writing another key concealed the failed mirror")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	store.materializeKeyFile(blocked, key)
	if err := store.mirrorFileError(blocked); err != nil {
		t.Fatalf("successful retry did not clear its own error: %v", err)
	}
}

func TestRepositoryKeyPathsReadMirrorFailuresUnderLock(t *testing.T) {
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: t.TempDir()})
	key, err := store.EnsureRepositoryKey(context.Background(), "repo")
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		for range 50 {
			store.mu.Lock()
			store.mirrorErrors = map[string]error{key.PrivateKeyPath: errors.New("mirror unavailable")}
			store.mu.Unlock()
		}
	}()
	go func() {
		defer workers.Done()
		for range 50 {
			_, _ = store.RepositoryKeyPath(context.Background(), "repo")
		}
	}()
	workers.Wait()
}
