package control

import (
	"context"
	"os"
	"sync"
	"testing"
)

func TestConcurrentRepositoryKeyCreationKeepsOneIdentity(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewSSHKeyStore(SSHKeyStoreOptions{Root: root})
	const callers = 32
	type result struct {
		key *RepositorySSHKey
		err error
	}
	results := make(chan result, callers)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range callers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			key, err := store.EnsureRepositoryKey(context.Background(), "repo-concurrent")
			results <- result{key: key, err: err}
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	created := 0
	var identity *RepositorySSHKey
	for result := range results {
		if result.err != nil || result.key == nil {
			t.Fatalf("EnsureRepositoryKey failed: %v", result.err)
		}
		if result.key.Created {
			created++
		}
		if identity == nil {
			identity = result.key
		}
		if result.key.PublicKey != identity.PublicKey || result.key.PrivateKeyPath != identity.PrivateKeyPath {
			t.Fatal("concurrent callers received different deploy key identities")
		}
	}
	if created != 1 {
		t.Fatalf("%d callers generated a key, want exactly one", created)
	}
	privateKey, err := os.ReadFile(identity.PrivateKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := SSHPublicKeyLine(string(privateKey))
	if err != nil || publicKey != identity.PublicKey {
		t.Fatal("persisted private key does not match the reported public key")
	}
	reopened := NewSSHKeyStore(SSHKeyStoreOptions{Root: root})
	key, err := reopened.EnsureRepositoryKey(context.Background(), "repo-concurrent")
	if err != nil || key == nil || key.Created || key.PublicKey != identity.PublicKey {
		t.Fatalf("reopening the store did not retain the deploy key identity: %v", err)
	}
}
