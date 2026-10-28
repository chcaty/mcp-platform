package sourcecatalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/secretref"
	gossh "golang.org/x/crypto/ssh"
)

// PlatformSSHSecretEnv names the secret reference of the platform-wide SSH
// deploy key.
const PlatformSSHSecretEnv = "MCP_GIT_SSH_SECRET"

// PlatformSecretRef returns MCP_GIT_SSH_SECRET when the operator supplied one.
// It is the last credential consulted by an `ssh-key` repository.
func PlatformSecretRef() string {
	return strings.TrimSpace(os.Getenv(PlatformSSHSecretEnv))
}

// gitCredentials carries the transport auth of one credential mode. go-git
// uses it directly, so no secret material is written to a temporary file.
type gitCredentials struct {
	auth transport.AuthMethod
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
		token, err := secretref.Read(spec.SecretRef)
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
			key, err := secretref.Read(reference)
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
