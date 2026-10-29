package local

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	mcpsource "github.com/mcp-platform/manager/internal/source"
)

type discoveryPlan struct {
	sources    map[string]mcpsource.LocalService
	errors     map[string]error
	retryError error
}

// discover preserves the last accepted service only where scanning failed.
// Missing directories and valid manifests without development still withdraw
// their services, while unrelated valid sources continue to be reconciled.
func (h *Host) discover(ctx context.Context) (discoveryPlan, error) {
	result, err := mcpsource.DiscoverLocalResultWithOptions(ctx, h.directory, h.watch)
	if err != nil {
		return discoveryPlan{}, err
	}
	plan := discoveryPlan{
		sources: make(map[string]mcpsource.LocalService, len(result.Services)),
		errors:  make(map[string]error),
	}
	for _, source := range result.Services {
		plan.sources[source.ID] = source
	}
	if len(result.Failures) == 0 {
		return plan, nil
	}
	root, err := os.OpenRoot(h.directory)
	if err != nil {
		return discoveryPlan{}, err
	}
	defer root.Close()
	absoluteRoot, err := filepath.Abs(h.directory)
	if err != nil {
		return discoveryPlan{}, err
	}
	previousSources := h.Sources()
	ids := make([]string, 0, len(previousSources))
	for id := range previousSources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	preserved := make(map[string]bool)
	failures := slices.Clone(result.Failures)
	for index := 0; index < len(failures); index++ {
		failure := failures[index]
		for _, id := range ids {
			previous := previousSources[id]
			if !failureAffects(previous.Directory, failure) {
				continue
			}
			if preserved[id] {
				plan.errors[id] = errors.Join(plan.errors[id], failure.Err)
				continue
			}
			present, err := retainableSource(root, absoluteRoot, previous.Directory)
			if err != nil {
				return discoveryPlan{}, fmt.Errorf("checking previous local source %s: %w", id, err)
			}
			if !present {
				continue
			}
			if candidate, exists := plan.sources[id]; exists && candidate.Directory != previous.Directory {
				// Reject the conflicting change as a whole. If its directory had
				// another running id before the edit, preserve that child too.
				conflict := fmt.Errorf("MCP id %q belongs to failed source %s; cannot apply source %s", id, previous.Directory, candidate.Directory)
				failures = append(failures, mcpsource.LocalFailure{Directory: candidate.Directory, Err: conflict, CoversDescendants: true})
			}
			plan.sources[id] = previous
			plan.errors[id] = failure.Err
			preserved[id] = true
		}
	}
	var retryErrors []error
	for _, failure := range failures {
		retryErrors = append(retryErrors, fmt.Errorf("local source %s: %w", failure.Directory, failure.Err))
	}
	plan.retryError = errors.Join(retryErrors...)
	return plan, nil
}

func failureAffects(directory string, failure mcpsource.LocalFailure) bool {
	relative, err := filepath.Rel(failure.Directory, directory)
	if err != nil {
		return false
	}
	return relative == "." || (failure.CoversDescendants && filepath.IsLocal(relative))
}

// A failed ancestor can conceal a real deletion below it. Check the previous
// boundary without following replacement symlinks before keeping its process.
func retainableSource(root *os.Root, directory, previous string) (bool, error) {
	relative, err := filepath.Rel(directory, previous)
	if err != nil || !filepath.IsLocal(relative) {
		return false, err
	}
	parts := strings.Split(filepath.ToSlash(relative), "/")
	for index := range parts {
		info, err := root.Lstat(filepath.Join(parts[:index+1]...))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return false, nil
		}
	}
	service, err := root.OpenRoot(relative)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer service.Close()
	// Same priority as source discovery; a symlink at the preferred manifest
	// boundary must not make the fallback file retain an unsafe source.
	for _, name := range []string{"mcp.yaml", "mcp.json"} {
		info, err := service.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		return info.Mode().IsRegular(), nil
	}
	return false, nil
}
