package runtime

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// LocalRuntimeConfigDocument is the persisted local runtime configuration.
type LocalRuntimeConfigDocument struct {
	Version  int                                `json:"version"`
	Services map[string]LocalRuntimeConfigEntry `json:"services"`
}

// LocalRuntimeConfigEntry is one locally supervised service's runtime config.
type LocalRuntimeConfigEntry struct {
	EnvOverrides contracts.DeploymentEnvOverrides `json:"envOverrides,omitempty"`
	UpdatedAt    string                           `json:"updatedAt"`
}

// CreateDefaultLocalRuntimeConfig returns an empty local runtime configuration.
func CreateDefaultLocalRuntimeConfig() LocalRuntimeConfigDocument {
	return LocalRuntimeConfigDocument{Version: 1, Services: map[string]LocalRuntimeConfigEntry{}}
}

// NormalizeLocalRuntimeConfig falls back to the default document when the
// decoded value is not a version-1 document with a service map.
func NormalizeLocalRuntimeConfig(value LocalRuntimeConfigDocument) LocalRuntimeConfigDocument {
	if value.Version != 1 || value.Services == nil {
		return CreateDefaultLocalRuntimeConfig()
	}
	return value
}

// LocalRuntimeConfigStore persists per-service local runtime configuration.
type LocalRuntimeConfigStore struct {
	store database.StateStore[LocalRuntimeConfigDocument]
}

// NewLocalRuntimeConfigStore creates a store over the given state document.
func NewLocalRuntimeConfigStore(store database.StateStore[LocalRuntimeConfigDocument]) *LocalRuntimeConfigStore {
	return &LocalRuntimeConfigStore{store: store}
}

// Load reads the persisted document once. It must run before Get or Set.
func (s *LocalRuntimeConfigStore) Load(ctx context.Context) error {
	return database.EnsureLoaded(ctx, s.store)
}

// Get returns the env overrides of one service, or nil when none are stored.
func (s *LocalRuntimeConfigStore) Get(serviceID string) *contracts.DeploymentEnvOverrides {
	document := s.store.Get()
	entry, ok := document.Services[serviceID]
	if !ok || entry.EnvOverrides == nil {
		return nil
	}
	overrides := entry.EnvOverrides
	return &overrides
}

// Set stores the env overrides of one service. An empty override map removes
// the service entry, mirroring the TypeScript implementation.
func (s *LocalRuntimeConfigStore) Set(ctx context.Context, serviceID string, overrides contracts.DeploymentEnvOverrides) error {
	_, err := s.store.Mutate(ctx, func(document *LocalRuntimeConfigDocument) error {
		if len(overrides) == 0 {
			delete(document.Services, serviceID)
			return nil
		}
		if document.Services == nil {
			document.Services = map[string]LocalRuntimeConfigEntry{}
		}
		document.Services[serviceID] = LocalRuntimeConfigEntry{
			EnvOverrides: cloneDeploymentEnvOverrides(overrides),
			UpdatedAt:    deploymentTimestamp(),
		}
		return nil
	})
	return err
}
