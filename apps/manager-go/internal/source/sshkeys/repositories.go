package sshkeys

import (
	"context"
	"fmt"
)

// RepositoryKeyPath returns the path of a repository's own deploy key, or an
// empty string when it has none.
//
// It never generates a key: a dedicated key is created explicitly through the
// management API, and generating one here would rotate the key a Git host has
// already been configured with. It satisfies catalog.SSHKeyProvider.
func (s *Store) RepositoryKeyPath(ctx context.Context, repoID string) (string, error) {
	key, err := s.RepositoryKey(ctx, repoID)
	if err != nil || key == nil {
		return "", err
	}
	if err := s.gate.Acquire(ctx, 1); err != nil {
		return "", err
	}
	defer s.gate.Release(1)
	if cause := s.mirrorFileError(key.PrivateKeyPath); cause != nil {
		return "", fmt.Errorf(
			"repository SSH private key could not be materialized as a file for git at %s: %w",
			key.PrivateKeyPath, cause,
		)
	}
	return key.PrivateKeyPath, nil
}

// RepositoryKey returns the existing per-repository key, or nil when the
// repository has none yet. It never generates a key: dedicated keys are created
// explicitly through the management API.
func (s *Store) RepositoryKey(ctx context.Context, repoID string) (*RepositorySSHKey, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, path, err := s.repositoryKeyLocation(repoID)
	if err != nil {
		return nil, err
	}

	if err := s.gate.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer s.gate.Release(1)

	privateKey := ""
	if s.pool != nil {
		stored, err := s.readDatabaseKey(ctx, sshKeyRepositoryRowPrefix+id)
		if err != nil {
			return nil, err
		}
		// A key restored from PostgreSQL may have no file mirror yet (fresh
		// volume); materialise it before handing the path out.
		if stored != "" {
			s.materializeKeyFile(path, stored)
			privateKey = stored
		}
	}
	if privateKey == "" {
		filePEM, err := sshKeyReadPrivateKeyFile(path)
		if err != nil {
			return nil, err
		}
		privateKey = filePEM
	}
	if privateKey == "" {
		return nil, nil
	}
	publicKey, err := PublicKeyLine(privateKey)
	if err != nil {
		return nil, err
	}
	return &RepositorySSHKey{
		RepoID:         id,
		PrivateKeyPath: path,
		PublicKey:      publicKey,
		Created:        false,
	}, nil
}

// EnsureRepositoryKey returns the per-repository key, generating it when absent.
// It is idempotent: an existing pair is always reused, because a public key
// already pasted into a Git host must keep matching the private key the platform
// pulls with.
func (s *Store) EnsureRepositoryKey(ctx context.Context, repoID string) (*RepositorySSHKey, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, path, err := s.repositoryKeyLocation(repoID)
	if err != nil {
		return nil, err
	}

	if err := s.gate.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer s.gate.Release(1)

	privateKey, created, err := s.ensureKeyFile(ctx, path, sshKeyRepositoryRowPrefix+id)
	if err != nil {
		return nil, err
	}
	publicKey, err := PublicKeyLine(privateKey)
	if err != nil {
		return nil, err
	}
	return &RepositorySSHKey{
		RepoID:         id,
		PrivateKeyPath: path,
		PublicKey:      publicKey,
		Created:        created,
	}, nil
}

// RegenerateRepositoryKey replaces the per-repository key with a fresh one. The
// new public key must be pasted into the Git host again: the previous one stops
// authenticating the moment this returns.
func (s *Store) RegenerateRepositoryKey(ctx context.Context, repoID string) (*RepositorySSHKey, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, path, err := s.repositoryKeyLocation(repoID)
	if err != nil {
		return nil, err
	}

	if err := s.gate.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer s.gate.Release(1)

	privateKey, err := sshKeyGeneratePEM()
	if err != nil {
		return nil, err
	}
	// Rotation is the one operation allowed to replace an existing key.
	if s.pool != nil {
		if err := s.overwriteDatabaseKey(ctx, sshKeyRepositoryRowPrefix+id, privateKey); err != nil {
			return nil, err
		}
	}
	if err := sshKeyWriteFile(path, privateKey, false); err != nil {
		return nil, err
	}
	publicKey, err := PublicKeyLine(privateKey)
	if err != nil {
		return nil, err
	}
	return &RepositorySSHKey{
		RepoID:         id,
		PrivateKeyPath: path,
		PublicKey:      publicKey,
		Created:        true,
	}, nil
}
