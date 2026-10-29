package source

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mcp-platform/contracts"
	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

// toEntry builds one catalog MCP from a manifest (nil for a Dockerfile-only
// directory). It returns nil when the directory cannot become an MCP; the
// reason is recorded as an issue.
func (s *checkoutScanner) toEntry(subdir string, manifest *contracts.McpYaml, manifestName string) (*contracts.CatalogMcp, error) {
	// The default MCP id comes from the containing directory name. At the
	// checkout root there is no directory name, so a repository that IS a
	// single MCP falls back to the repository id.
	directoryName := ""
	if subdir != "" {
		segments := strings.FieldsFunc(subdir, func(r rune) bool { return r == '/' || r == '\\' })
		if len(segments) > 0 {
			directoryName = segments[len(segments)-1]
		}
	}
	fallbackName := directoryName
	if fallbackName == "" {
		fallbackName = s.options.RepoID
	}
	id := fallbackName
	if manifest != nil && manifest.ID != "" {
		id = manifest.ID
	}
	if id == "" || !mcpIDPattern.MatchString(id) {
		display := id
		if display == "" {
			display = "(empty)"
		}
		s.blockingIssue(subdir, fmt.Sprintf("directory cannot become an MCP: id %q does not match %s", display, IDPattern), manifestName != "")
		return nil, nil
	}
	if s.seenIDs[id] {
		s.conflictingID(subdir, id, fmt.Sprintf("duplicate MCP id %q", id))
		return nil, nil
	}

	displayName := id
	build := mcpmanifest.DefaultBuild()
	runtime := mcpmanifest.DefaultRuntime()
	var development *contracts.McpDevelopmentSpec
	var metadata *contracts.MCPMetadata
	var declaredEndpoints []contracts.McpEndpointSpec
	imageRepository := s.options.DefaultImageNamespace + "/" + id
	var imageTags []string

	if manifest != nil {
		metadata = contracts.CloneMCPMetadata(manifest.Metadata)
		if manifest.DisplayName != "" {
			displayName = manifest.DisplayName
		}
		development = manifest.Development
		if manifest.Build != nil {
			if manifest.Build.Context != "" {
				build.Context = manifest.Build.Context
			}
			if manifest.Build.Dockerfile != "" {
				build.Dockerfile = manifest.Build.Dockerfile
			}
			build.BuildArgs = manifest.Build.BuildArgs
		}
		if manifest.Runtime != nil {
			if manifest.Runtime.Port != 0 {
				runtime.Port = manifest.Runtime.Port
			}
			if manifest.Runtime.HealthPath != "" {
				runtime.HealthPath = manifest.Runtime.HealthPath
			}
			if manifest.Runtime.McpPath != "" {
				runtime.McpPath = manifest.Runtime.McpPath
			}
			runtime.Env = manifest.Runtime.Env
			runtime.Docker = manifest.Runtime.Docker
			runtime.Replicas = manifest.Runtime.Replicas
			runtime.Autoscaling = manifest.Runtime.Autoscaling
			declaredEndpoints = manifest.Runtime.Endpoints
		}
		if manifest.Image != nil {
			if manifest.Image.Name != "" {
				imageRepository = manifest.Image.Name
			}
			imageTags = manifest.Image.Tags
		}
	}

	// Multi-endpoint MCPs expose the container base URL; endpoint paths are
	// registered individually, so no single default mcpPath is applied.
	runtimeEndpoints := declaredEndpoints
	if len(runtimeEndpoints) == 0 {
		runtimeEndpoints = nil
	}
	if runtimeEndpoints != nil {
		runtime.McpPath = ""
		runtime.Endpoints = runtimeEndpoints
	}

	manifestPath := ""
	if manifest != nil {
		if subdir == "" {
			manifestPath = manifestName
		} else {
			manifestPath = subdir + "/" + manifestName
		}
	}

	entry := &contracts.CatalogMcp{
		RepoID:            s.options.RepoID,
		Commit:            s.options.Commit,
		Subdir:            subdir,
		ID:                id,
		DisplayName:       displayName,
		Metadata:          metadata,
		Development:       development,
		ManifestPath:      manifestPath,
		DockerfilePresent: true,
		Build:             build,
		Runtime:           runtime,
		ImageRepository:   imageRepository,
		ImageTags:         imageTags,
	}

	if s.computeSourceRevision {
		revision, err := buildContextRevision(
			filepath.Join(s.absolute(subdir), filepath.FromSlash(buildContextOrDot(entry.Build.Context))),
			sourceRevisionConfig{
				Build:           entry.Build,
				Runtime:         entry.Runtime,
				ImageRepository: entry.ImageRepository,
				ImageTags:       entry.ImageTags,
			},
		)
		if err != nil {
			return nil, err
		}
		entry.SourceRevision = revision
	}

	// Resolve declared endpoints into gateway servers. Endpoint server ids share
	// the MCP id namespace, so duplicates/conflicts are scan issues.
	if runtimeEndpoints != nil {
		if message := s.validateEndpoints(subdir, id, runtimeEndpoints); message != "" {
			s.blockingIssue(subdir, message, true)
			return nil, nil
		}
		entry.Endpoints = ResolveEndpoints(id, displayName, entry.Runtime)
	}

	s.seenIDs[id] = true
	s.idDirectories[id] = subdir
	for _, endpoint := range entry.Endpoints {
		s.seenIDs[endpoint.ID] = true
		s.idDirectories[endpoint.ID] = subdir
	}
	return entry, nil
}

// buildContextOrDot keeps the Docker build context default explicit.
func buildContextOrDot(context string) string {
	if context == "" {
		return defaultBuildContext
	}
	return context
}
