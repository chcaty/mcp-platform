package sshkeys

import (
	"context"
	"fmt"
)

// EnsurePrivateKeyPath makes sure the platform key exists and returns the
// path of the private key file.
func (s *Store) EnsurePrivateKeyPath(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := s.platformPrivateKeyPath()
	if err != nil {
		return "", err
	}

	if err := s.gate.Acquire(ctx, 1); err != nil {
		return "", err
	}
	defer s.gate.Release(1)

	if _, _, err := s.ensureKeyFile(ctx, path, sshKeyDeployRow); err != nil {
		return "", err
	}
	// A read-only data directory leaves the key unavailable as a file; fail
	// loudly instead of letting ssh report an opaque "identity file not
	// accessible" authentication error.
	if err := s.mirrorFileError(path); err != nil {
		return "", fmt.Errorf(
			"platform SSH private key could not be materialized as a file for git at %s: %w",
			path, err,
		)
	}
	return path, nil
}

// PublicKey returns the platform public key line.
func (s *Store) PublicKey(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := s.platformPrivateKeyPath()
	if err != nil {
		return "", err
	}

	if err := s.gate.Acquire(ctx, 1); err != nil {
		return "", err
	}
	defer s.gate.Release(1)

	privateKey, _, err := s.ensureKeyFile(ctx, path, sshKeyDeployRow)
	if err != nil {
		return "", err
	}
	return PublicKeyLine(privateKey)
}

// PlatformPrivateKeyPath returns the path of the platform-managed fallback key,
// generating it when absent. It satisfies catalog.SSHKeyProvider.
func (s *Store) PlatformPrivateKeyPath(ctx context.Context) (string, error) {
	return s.EnsurePrivateKeyPath(ctx)
}
