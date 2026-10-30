// Package catalog manages registered MCP source repositories, synchronized
// checkouts, manifest scanning, and local source discovery.
package catalog

import (
	"context"
	"os"
	"regexp"
	"strings"

	"github.com/mcp-platform/manager/internal/catalog/gitrepo"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/platform"
)

// imageNamespaceEnv names the registry namespace prefixed to derived images.
const imageNamespaceEnv = "IMAGE_NAMESPACE"

// defaultImageNamespace is used when IMAGE_NAMESPACE is unset.
const defaultImageNamespace = "127.0.0.1:5000/mcp"

// RepositoryIDPattern is the default repository id pattern. Repository ids
// double as directory names (checkouts, per-repository SSH keys).
var RepositoryIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// Options configures a catalog Service.
type Options struct {
	// Root is the directory that holds checkouts (e.g. <data>/repositories).
	Root string
	// Store persists the catalog document.
	Store database.StateStore[CatalogDocument]
	// RepositoryIDPattern validates repository ids.
	RepositoryIDPattern *regexp.Regexp
	// SSHKeys resolves the private key files git should pull with. Declared as an
	// interface here so the catalog does not depend on the control-plane key
	// store; nil disables per-repository and platform-managed keys, leaving only
	// MCP_GIT_SSH_SECRET.
	SSHKeys SSHKeyProvider
	// Git overrides the Git implementation. Production callers normally leave
	// it nil and use gitrepo.Native, which drives go-git in process; a test can
	// substitute a fake so a sync needs no remote.
	Git gitrepo.Opener
	// Declared locks repository definitions to an operator-owned file.
	Declared bool
}

// SSHKeyProvider resolves the SSH private keys the catalog pulls with.
type SSHKeyProvider interface {
	// RepositoryKeyPath returns the path of a repository's own deploy key, or an
	// empty string when it has none. It must never generate one: a dedicated key
	// is created explicitly through the management API.
	RepositoryKeyPath(ctx context.Context, repoID string) (string, error)
	// PlatformPrivateKeyPath returns the path of the platform-managed fallback
	// key, generating it when absent.
	PlatformPrivateKeyPath(ctx context.Context) (string, error)
}

// Service is the durable multi-source catalog.
type Service struct {
	root           string
	store          database.StateStore[CatalogDocument]
	idPattern      *regexp.Regexp
	imageNamespace string
	sshKeys        SSHKeyProvider
	git            gitrepo.Opener
	declared       bool
	// locks serializes each repository's configuration, checkout and state
	// publication as one operation.
	locks *platform.KeyedLock
}

// New creates a catalog service.
func New(options Options) *Service {
	pattern := options.RepositoryIDPattern
	if pattern == nil {
		pattern = RepositoryIDPattern
	}
	namespace := strings.TrimSpace(os.Getenv(imageNamespaceEnv))
	if namespace == "" {
		namespace = defaultImageNamespace
	}
	git := options.Git
	if git == nil {
		git = gitrepo.Native{}
	}
	return &Service{
		root:           options.Root,
		sshKeys:        options.SSHKeys,
		store:          options.Store,
		idPattern:      pattern,
		imageNamespace: namespace,
		locks:          platform.NewKeyedLock(),
		git:            git,
		declared:       options.Declared,
	}
}

// Declared reports whether repository definitions are file-managed.
func (s *Service) Declared() bool { return s.declared }

// ImageNamespace returns the registry namespace built images are pushed to,
// e.g. `192.168.5.15:30500/mcp`. It is resolved from IMAGE_NAMESPACE when the
// service is constructed, so this is the same value the build path prefixes to
// derived image names.
func (s *Service) ImageNamespace() string {
	if s == nil {
		return ""
	}
	return s.imageNamespace
}

// Load reads the persisted catalog.
func (s *Service) Load(ctx context.Context) error {
	_, err := s.document(ctx)
	return err
}
