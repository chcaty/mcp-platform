package bootstrap

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/mcp-platform/manager/internal/ownership"
)

func acquireOwnership(ctx context.Context, config *Config) (*ownership.Guard, error) {
	if config.DataDir == "" {
		return nil, errors.New("bootstrap: MCP_DATA_DIR must not be empty")
	}
	files := []string{filepath.Join(config.DataDir, ".manager.lock")}
	if config.DataBackend != DataBackendPostgres {
		// These paths can live outside DataDir. Distinct data directories must
		// not allow two cached configurations or snapshots to overwrite each other.
		for _, path := range []string{config.PlatformConfigPath, config.GatewaySnapshotPath} {
			if path != "" {
				files = append(files, path+".manager.lock")
			}
		}
	}
	options := ownership.Options{Files: files}
	if config.DataBackend == DataBackendPostgres {
		options.DatabaseURL = config.DatabaseURL
	}
	return ownership.Acquire(ctx, options)
}

// Context is canceled when this Manager loses ownership of its state.
func (s *State) Context() context.Context { return s.owner.Context() }
