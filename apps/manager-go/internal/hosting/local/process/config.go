package process

import (
	"context"
	"maps"
	"time"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// ConfigDocument is the persisted local runtime configuration.
type ConfigDocument struct {
	Version  int                    `json:"version"`
	Services map[string]ConfigEntry `json:"services"`
}

// ConfigEntry is one locally supervised service's runtime config.
type ConfigEntry struct {
	EnvOverrides contracts.DeploymentEnvOverrides `json:"envOverrides,omitempty"`
	UpdatedAt    string                           `json:"updatedAt"`
}

// DefaultConfig returns an empty local runtime configuration.
func DefaultConfig() ConfigDocument {
	return ConfigDocument{Version: 1, Services: map[string]ConfigEntry{}}
}

// NormalizeConfig falls back to the default document when the
// decoded value is not a version-1 document with a service map.
func NormalizeConfig(value ConfigDocument) ConfigDocument {
	if value.Version != 1 || value.Services == nil {
		return DefaultConfig()
	}
	return value
}

// ConfigStore persists per-service local runtime configuration.
type ConfigStore struct {
	store statestore.Store[ConfigDocument]
}

// NewConfigStore creates a store over the given state document.
func NewConfigStore(store statestore.Store[ConfigDocument]) *ConfigStore {
	return &ConfigStore{store: store}
}

// Load reads the persisted document once. It must run before Get or Set.
func (s *ConfigStore) Load(ctx context.Context) error {
	return statestore.EnsureLoaded(ctx, s.store)
}

// Subscribe observes committed configuration updates. Observers must only
// enqueue work: document storage invokes them on its serialized commit path.
func (s *ConfigStore) Subscribe(observer func()) (func(), bool) {
	if observer == nil {
		return func() {}, false
	}
	return statestore.ObserveChanges(s.store, func(statestore.Change[ConfigDocument]) { observer() })
}

// Get returns the env overrides of one service, or nil when none are stored.
func (s *ConfigStore) Get(serviceID string) *contracts.DeploymentEnvOverrides {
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
func (s *ConfigStore) Set(ctx context.Context, serviceID string, overrides contracts.DeploymentEnvOverrides) error {
	_, err := s.store.Mutate(ctx, func(document *ConfigDocument) error {
		if len(overrides) == 0 {
			delete(document.Services, serviceID)
			return nil
		}
		if document.Services == nil {
			document.Services = map[string]ConfigEntry{}
		}
		document.Services[serviceID] = ConfigEntry{
			EnvOverrides: maps.Clone(overrides),
			UpdatedAt:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		}
		return nil
	})
	return err
}
