// Package deploy coordinates persistent deployments through runtime.Driver.
package deploy

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	"github.com/mcp-platform/manager/internal/foundation/keylock"
	"github.com/mcp-platform/manager/internal/lifecycle"
	"github.com/mcp-platform/manager/internal/runtime"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// CatalogLookup is the slice of the repository catalog the deployment manager
// needs. Declared here (not imported) so this package does not depend on the
// catalog package; the concrete *catalog.Service satisfies it.
type CatalogLookup interface {
	// Sync clones or fetches the given repositories (all of them when the slice
	// is empty) so the scanned entries describe the current source.
	Sync(ctx context.Context, ids []string) error
	// FindMCP returns the scanned MCP entry for repoID/mcpID, or nil. It answers
	// from the last scan, so a caller that needs current source must Sync first.
	FindMCP(ctx context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error)
	// CheckoutDirectory returns the local checkout directory of a repository.
	CheckoutDirectory(repoID string) string
	// Get returns the repository view, or nil when unknown.
	Get(ctx context.Context, repoID string) (*contracts.CatalogEntryView, error)
}

// Document is the persisted deployment state.
type Document struct {
	Version     int                             `json:"version"`
	Deployments map[string]contracts.Deployment `json:"deployments"`
}

// DefaultDocument returns an empty deployment document.
func DefaultDocument() Document {
	return Document{Version: 1, Deployments: map[string]contracts.Deployment{}}
}

// NormalizeDocument repairs a decoded document: the version is
// always 1 and the deployment map is never nil.
func NormalizeDocument(value Document) Document {
	if value.Deployments == nil {
		value.Deployments = map[string]contracts.Deployment{}
	}
	for id, deployment := range value.Deployments {
		value.Deployments[id] = sanitizeDeploymentRevision(deployment)
	}
	value.Version = 1
	return value
}

// Request describes one deploy request.
type Request struct {
	RepoID         string
	McpID          string
	Tag            string
	Digest         string
	Manifest       *contracts.CatalogMcp
	DeployID       string // defaults to McpID
	ExpectedTarget *lifecycle.DeploymentOwner
	Resources      *contracts.McpDockerResources
	EnvOverrides   contracts.DeploymentEnvOverrides
	// VolumeSizes pins the PVC size of named mcp.yaml volumes for this deploy;
	// every other volume keeps its declared size or the platform default.
	VolumeSizes contracts.DeploymentVolumeSizes
	Resume      bool
}

// Options configures a Manager.
type Options struct {
	// Store persists the deployment document.
	Store statestore.Store[Document]
	// Driver is the runtime provider that executes the deployment.
	Driver runtime.Driver
	// Catalog resolves MCP manifests and image repositories.
	Catalog CatalogLookup
	// Network is the docker network deployments join (default "mcp-internal").
	Network string
	// DriverNamespace is the Kubernetes namespace recorded on deployments when
	// the Kubernetes driver is used.
	DriverNamespace string
	// LogDirectory holds the per-deployment operation logs. The TypeScript
	// manager derives it from the backing store path; the Go StateStore has no
	// path, so it defaults to <working directory>/data/deploy-logs.
	LogDirectory string
}

// Manager deploys/rolls back/removes containerized MCP instances and
// tracks their state. Mirrors the TypeScript Manager.
type Manager struct {
	store           statestore.Store[Document]
	changes         *changes.Index
	driver          runtime.Driver
	catalog         CatalogLookup
	network         string
	driverNamespace string
	logDirectory    string
	// ops serialises state-changing operations per deployment id, so two
	// concurrent deploys of one instance cannot interleave their persistence.
	ops *keylock.Lock
	// observationMu guards epochs across observations and state-changing work.
	// Runtime calls run outside this mutex; only current observations may commit.
	observationMu    sync.Mutex
	observationEpoch map[string]uint64
	activeOperations map[string]bool
	// podsRefreshedAt is the last opportunistic replica read; podsMu guards it.
	podsRefreshedAt time.Time
	podsMu          sync.Mutex
}

// defaultDeployNetwork is the docker network deployments join when none is
// configured. Mirrors the TS "mcp-internal" default.
const defaultDeployNetwork = "mcp-internal"

// defaultDeployLogDirectory is the operation-log directory used when none is
// configured. Mirrors the TS fallback when the store exposes no file path.
var defaultDeployLogDirectory = filepath.Join("data", "deploy-logs")

// defaultReadLogLines and defaultContainerLogLines mirror the TS defaults.
const (
	defaultReadLogLines      = 200
	defaultContainerLogLines = 300
)

// deploymentIDPattern mirrors the TS deployment-id validation.
var deploymentIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// New creates a deployment manager.
func New(options Options) *Manager {
	network := options.Network
	if network == "" {
		network = defaultDeployNetwork
	}
	logDirectory := options.LogDirectory
	if logDirectory == "" {
		logDirectory = defaultDeployLogDirectory
	}
	return &Manager{
		store:           options.Store,
		changes:         trackDeploymentChanges(options.Store),
		driver:          options.Driver,
		catalog:         options.Catalog,
		network:         network,
		driverNamespace: options.DriverNamespace,
		logDirectory:    logDirectory,
		ops:             keylock.New(),
	}
}

// JoinMCPURL joins a container base URL (no path) with an endpoint path,
// keeping exactly one slash between host/port and path:
// "http://10.0.0.2:8001" + "/mcp1" -> "http://10.0.0.2:8001/mcp1".
// Mirrors joinMcpUrl in the removed apps/manager/src/runtime/routes.ts.
func JoinMCPURL(base, path string) string {
	baseWithoutSlash := strings.TrimSuffix(base, "/")
	if strings.HasPrefix(path, "/") {
		return baseWithoutSlash + path
	}
	return baseWithoutSlash + "/" + path
}

// deploymentServerCandidate is one gateway server a deployment registers.
type deploymentServerCandidate struct {
	id          string
	displayName string
	path        string
}

// deploymentServerCandidates returns the gateway servers a deployment resolves
// to: one per declared endpoint for a multi-endpoint manifest, otherwise a
// single server under the deployment id. Mirrors deploymentServerCandidates.
func deploymentServerCandidates(deployment *contracts.Deployment) []deploymentServerCandidate {
	if deployment != nil && len(deployment.Endpoints) > 0 {
		candidates := make([]deploymentServerCandidate, 0, len(deployment.Endpoints))
		for _, endpoint := range deployment.Endpoints {
			candidates = append(candidates, deploymentServerCandidate{
				id:          endpoint.ID,
				displayName: endpoint.DisplayName,
				path:        endpoint.Path,
			})
		}
		return candidates
	}
	if deployment == nil {
		return []deploymentServerCandidate{{}}
	}
	return []deploymentServerCandidate{{id: deployment.ID, displayName: deployment.McpID}}
}

// deploymentServerURL renders the gateway-facing URL of one candidate from the
// deployment's internal container URL.
func deploymentServerURL(internalURL string, candidate deploymentServerCandidate) string {
	if candidate.path == "" {
		return internalURL
	}
	return JoinMCPURL(internalURL, candidate.path)
}

// List returns every deployment, most recently updated first.
func (m *Manager) List(ctx context.Context) ([]contracts.Deployment, error) {
	deployments, err := statestore.ReadProjection(ctx, m.store, func(document Document) []contracts.Deployment {
		deployments := make([]contracts.Deployment, 0, len(document.Deployments))
		for _, deployment := range document.Deployments {
			deployments = append(deployments, sanitizeDeploymentRevision(deployment))
		}
		return deployments
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(deployments, func(left, right int) bool { return newerDeployment(deployments[left], deployments[right]) })
	return deployments, nil
}

// Get returns one deployment, or nil when it is unknown.
func (m *Manager) Get(ctx context.Context, id string) (*contracts.Deployment, error) {
	return statestore.ReadProjection(ctx, m.store, func(document Document) *contracts.Deployment {
		deployment, ok := document.Deployments[id]
		if !ok {
			return nil
		}
		deployment = sanitizeDeploymentRevision(deployment)
		return &deployment
	})
}

// FindByServerID resolves a gateway server id to its deployment, taking
// multi-endpoint deployments into account (an endpoint id is not the
// deployment id). Returns nil when no deployment owns the id.
func (m *Manager) FindByServerID(ctx context.Context, serverID string) (*contracts.Deployment, error) {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return nil, err
	}
	document := m.store.Get()
	for _, id := range sortedDeploymentIDs(document) {
		deployment := document.Deployments[id]
		if deployment.ID == serverID {
			result := sanitizeDeploymentRevision(deployment)
			return &result, nil
		}
		for _, candidate := range deploymentServerCandidates(&deployment) {
			if candidate.id == serverID {
				result := sanitizeDeploymentRevision(deployment)
				return &result, nil
			}
		}
	}
	return nil, nil
}

func (m *Manager) getOrThrow(ctx context.Context, id string) (*contracts.Deployment, error) {
	deployment, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return nil, fmt.Errorf("deployment %s disappeared", id)
	}
	return deployment, nil
}

// runExclusive serialises an operation against one deployment id.
func (m *Manager) runExclusive(ctx context.Context, key string, operation func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	guarded := func() error {
		m.observationMu.Lock()
		m.invalidateObservations(key)
		m.activeOperations[key] = true
		m.observationMu.Unlock()
		defer func() {
			m.observationMu.Lock()
			m.invalidateObservations(key)
			delete(m.activeOperations, key)
			m.observationMu.Unlock()
		}()
		return operation()
	}
	if m.ops == nil {
		return guarded()
	}
	return m.ops.RunContext(ctx, key, guarded)
}

// sortedDeploymentIDs returns the document's deployment ids in a stable order.
func sortedDeploymentIDs(document Document) []string {
	ids := make([]string, 0, len(document.Deployments))
	for id := range document.Deployments {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// deploymentSortKey is the timestamp the service list is ordered by.
func deploymentSortKey(deployment contracts.Deployment) string {
	if deployment.UpdatedAt != "" {
		return deployment.UpdatedAt
	}
	return deployment.DeployedAt
}

// deploymentTimestamp renders the current time the way the TypeScript manager
// does (Date#toISOString): UTC, millisecond precision, "Z" suffix.
func deploymentTimestamp() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}
