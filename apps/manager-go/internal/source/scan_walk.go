package source

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/mcp-platform/contracts"
	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

// checkoutScanner carries the state of one checkout walk.
type checkoutScanner struct {
	options               ScanOptions
	rootReal              string
	computeSourceRevision bool
	issues                []ScanIssue
	seenIDs               map[string]bool
}

// visitResult is the outcome of visiting one directory.
type visitResult struct {
	entries []contracts.CatalogMcp
	// manifestBelow reports whether a manifest boundary exists in this subtree.
	manifestBelow bool
}

// absolute resolves a checkout-relative, slash-separated subdirectory.
func (s *checkoutScanner) absolute(subdir string) string {
	return filepath.Join(s.options.Root, filepath.FromSlash(subdir))
}

// readManifest returns the text of the first manifest found in subdir.
func (s *checkoutScanner) readManifest(subdir string) (text, name string, found bool, invalid string, err error) {
	for _, candidate := range manifestFileNames {
		content, present, invalid, err := scanOptionalText(filepath.Join(s.absolute(subdir), candidate), s.rootReal)
		if err != nil {
			return "", candidate, false, "", err
		}
		if invalid != "" {
			return "", candidate, false, invalid, nil
		}
		if present {
			return content, candidate, true, "", nil
		}
	}
	return "", "", false, "", nil
}

// visit discovers the MCPs at or below subdir.
func (s *checkoutScanner) visit(subdir string) (visitResult, error) {
	manifestText, manifestName, found, manifestInvalid, err := s.readManifest(subdir)
	if err != nil {
		return visitResult{}, err
	}
	if manifestInvalid != "" {
		s.issues = append(s.issues, ScanIssue{Path: subdir, Message: manifestName + " " + manifestInvalid})
		return visitResult{entries: []contracts.CatalogMcp{}, manifestBelow: true}, nil
	}
	if found {
		parsed := mcpmanifest.Parse(manifestText)
		if len(parsed.Issues) > 0 || parsed.Manifest == nil {
			for _, item := range parsed.Issues {
				s.issues = append(s.issues, ScanIssue{Path: subdir, Message: mcpmanifest.FormatIssue(manifestName, item)})
			}
			return visitResult{entries: []contracts.CatalogMcp{}, manifestBelow: true}, nil
		}
		manifest := parsed.Manifest
		dockerfile := defaultDockerfile
		dockerContext := defaultBuildContext
		if manifest.Build != nil {
			if manifest.Build.Dockerfile != "" {
				dockerfile = manifest.Build.Dockerfile
			}
			if manifest.Build.Context != "" {
				dockerContext = manifest.Build.Context
			}
		}
		// Docker resolves -f relative to the build context; mirror that here.
		dockerfileAt := path.Join(dockerContext, dockerfile)
		contextPath := filepath.Join(s.absolute(subdir), filepath.FromSlash(dockerContext))
		actualContext, invalid, err := scanResolvedPath(contextPath, s.rootReal)
		if err != nil {
			return visitResult{}, err
		}
		if invalid != "" || actualContext == "" {
			if invalid == "" {
				invalid = "is missing"
			}
			s.issues = append(s.issues, ScanIssue{Path: subdir, Message: fmt.Sprintf("%s build context %q %s", manifestName, dockerContext, invalid)})
			return visitResult{entries: []contracts.CatalogMcp{}, manifestBelow: true}, nil
		}
		info, err := os.Stat(actualContext)
		if err != nil {
			return visitResult{}, err
		}
		if !info.IsDir() {
			s.issues = append(s.issues, ScanIssue{Path: subdir, Message: fmt.Sprintf("%s build context %q is not a directory", manifestName, dockerContext)})
			return visitResult{entries: []contracts.CatalogMcp{}, manifestBelow: true}, nil
		}
		_, present, invalid, err := scanOptionalText(filepath.Join(s.absolute(subdir), filepath.FromSlash(dockerfileAt)), actualContext)
		if err != nil {
			return visitResult{}, err
		}
		if invalid != "" {
			s.issues = append(s.issues, ScanIssue{Path: subdir, Message: fmt.Sprintf("%s Dockerfile %q %s", manifestName, dockerfileAt, invalid)})
			return visitResult{entries: []contracts.CatalogMcp{}, manifestBelow: true}, nil
		}
		if !present {
			s.issues = append(s.issues, ScanIssue{
				Path:    subdir,
				Message: fmt.Sprintf("%s declares an MCP but %q is missing", manifestName, dockerfileAt),
			})
			return visitResult{entries: []contracts.CatalogMcp{}, manifestBelow: true}, nil
		}
		entry, err := s.toEntry(subdir, manifest, manifestName)
		if err != nil {
			return visitResult{}, err
		}
		entries := []contracts.CatalogMcp{}
		if entry != nil {
			entries = append(entries, *entry)
		}
		return visitResult{entries: entries, manifestBelow: true}, nil
	}

	// No manifest here: recurse to learn whether a manifest exists below.
	children, err := os.ReadDir(s.absolute(subdir))
	if err != nil {
		return visitResult{}, err
	}
	directories := make([]string, 0, len(children))
	for _, child := range children {
		if !child.IsDir() || isHidden(child.Name()) {
			continue
		}
		directories = append(directories, joinSubdir(subdir, child.Name()))
	}
	entries := []contracts.CatalogMcp{}
	manifestBelow := false
	for _, child := range directories {
		result, err := s.visit(child)
		if err != nil {
			return visitResult{}, err
		}
		entries = append(entries, result.entries...)
		manifestBelow = manifestBelow || result.manifestBelow
	}

	_, dockerfilePresent, dockerfileInvalid, err := scanOptionalText(filepath.Join(s.absolute(subdir), defaultDockerfile), s.rootReal)
	if err != nil {
		return visitResult{}, err
	}
	if dockerfileInvalid != "" {
		s.issues = append(s.issues, ScanIssue{Path: subdir, Message: "Dockerfile " + dockerfileInvalid})
		return visitResult{entries: entries, manifestBelow: manifestBelow}, nil
	}
	if dockerfilePresent {
		if !manifestBelow {
			// Nearest Dockerfile boundary without any manifest below -> an MCP.
			entry, err := s.toEntry(subdir, nil, "")
			if err != nil {
				return visitResult{}, err
			}
			entries := []contracts.CatalogMcp{}
			if entry != nil {
				entries = append(entries, *entry)
			}
			return visitResult{entries: entries, manifestBelow: false}, nil
		}
		// A grouping directory that also carries a Dockerfile while manifest
		// MCPs live below: surface the choice instead of silently skipping.
		s.issues = append(s.issues, ScanIssue{
			Path:    subdir,
			Message: "Dockerfile ignored because mcp.yaml MCPs exist below this directory",
		})
	}
	return visitResult{entries: entries, manifestBelow: manifestBelow}, nil
}

// joinSubdir appends a child directory to a slash-separated subdirectory.
func joinSubdir(subdir, name string) string {
	if subdir == "" {
		return name
	}
	return subdir + "/" + name
}

// isHidden reports whether a directory name is hidden.
func isHidden(name string) bool { return strings.HasPrefix(name, ".") }
