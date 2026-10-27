package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// importLegacyState carries forward documents written by launchers that used
// apps/manager-go as PLATFORM_ROOT. The caller must own the destination state.
// Custom paths and PostgreSQL remain explicit operator choices.
func importLegacyState(ctx context.Context, config *Config) error {
	if config.DataBackend == DataBackendPostgres || config.PlatformRoot == "" {
		return nil
	}
	legacyRoot := filepath.Join(config.PlatformRoot, "apps", "manager-go")
	var documents []string
	if filepath.Clean(config.DataDir) == filepath.Join(config.PlatformRoot, "data") {
		for _, name := range []string{"platform-accounts.json", "services.json", "tool-publications.json", "local-runtime-configs.json"} {
			documents = append(documents, filepath.Join("data", name))
		}
	}
	if filepath.Clean(config.PlatformConfigPath) == filepath.Join(config.PlatformRoot, "config", "platform.json") {
		documents = append(documents, filepath.Join("config", "platform.json"))
	}
	for _, relative := range documents {
		destination := filepath.Join(config.PlatformRoot, relative)
		if err := importLegacyFile(ctx, filepath.Join(legacyRoot, relative), destination); err != nil {
			return fmt.Errorf("import legacy state %s: %w", destination, err)
		}
	}
	return nil
}

func importLegacyFile(ctx context.Context, source, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.Lstat(destination); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	input, err := os.Open(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("legacy state source must be a regular file")
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	staged, err := os.CreateTemp(filepath.Dir(destination), ".legacy-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	if _, err := io.Copy(staged, input); err != nil {
		return err
	}
	if err := staged.Sync(); err != nil {
		return err
	}
	if err := staged.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Linking the completed private file publishes it atomically without
	// replacing an existing path. The legacy source remains available.
	if err := os.Link(staged.Name(), destination); errors.Is(err, os.ErrExist) {
		return nil
	} else if err != nil {
		return err
	}
	slog.Info("imported legacy Manager state", "path", destination)
	return nil
}
