package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/mcpclient"
)

// ResolvePublicationBindings resolves a publication's draft against the live
// registry, producing the immutable bindings of a revision. The descriptor is
// the source tool descriptor renamed to the exposed name, while
// DescriptorSHA256 always hashes the untouched source descriptor, which is what
// the Gateway compares against the downstream tool to detect drift.
func ResolvePublicationBindings(publication contracts.ToolPublication, lookup ServerLookup) ([]contracts.ToolPublicationBinding, error) {
	if len(publication.Draft) == 0 {
		return nil, errors.New("A publication must select at least one tool")
	}
	if _, err := validatePublicationDraft(publication.Draft); err != nil {
		return nil, err
	}
	appResourceOwners := map[string]string{}
	bindings := make([]contracts.ToolPublicationBinding, 0, len(publication.Draft))
	for _, draft := range publication.Draft {
		var snapshot *ServerSnapshot
		if lookup != nil {
			snapshot, _ = lookup(draft.SourceServerID)
		}
		if snapshot == nil || snapshot.Status != ServerConnected {
			return nil, fmt.Errorf("Source MCP server is not connected: %s", draft.SourceServerID)
		}
		sourceTool := findSnapshotTool(snapshot.Tools, draft.SourceToolName)
		if sourceTool == nil {
			return nil, fmt.Errorf("Unknown source tool: %s/%s", draft.SourceServerID, draft.SourceToolName)
		}
		sourceDescriptor, err := toolDescriptorMap(*sourceTool)
		if err != nil {
			return nil, err
		}
		if publicationAppOnlyTool(sourceDescriptor) {
			return nil, fmt.Errorf("App-only source tool cannot be published: %s/%s", draft.SourceServerID, draft.SourceToolName)
		}
		for _, uri := range publicationAppResourceURIs(sourceDescriptor) {
			routeKey := publicationAppResourceRouteKey(uri)
			if owner, ok := appResourceOwners[routeKey]; ok && owner != draft.SourceServerID {
				return nil, fmt.Errorf("MCP App resource URI conflict: %s is exposed by both %s and %s", uri, owner, draft.SourceServerID)
			}
			appResourceOwners[routeKey] = draft.SourceServerID
		}
		descriptor := make(map[string]any, len(sourceDescriptor)+3)
		for key, value := range sourceDescriptor {
			descriptor[key] = value
		}
		descriptor["name"] = draft.ExposedName
		if draft.Title != "" {
			descriptor["title"] = draft.Title
		}
		if draft.Description != "" {
			descriptor["description"] = draft.Description
		}
		bindings = append(bindings, contracts.ToolPublicationBinding{
			ExposedName:      draft.ExposedName,
			SourceServerID:   draft.SourceServerID,
			SourceToolName:   draft.SourceToolName,
			Title:            draft.Title,
			Description:      draft.Description,
			DescriptorSHA256: toolDescriptorSHA256(sourceDescriptor),
			Descriptor:       descriptor,
		})
	}
	return bindings, nil
}

// findSnapshotTool returns the tool with the given name, or nil.
func findSnapshotTool(tools []mcpclient.Tool, name string) *mcpclient.Tool {
	for index := range tools {
		if tools[index].Name == name {
			return &tools[index]
		}
	}
	return nil
}

// toolDescriptorMap renders a tool as the JSON object the Console and the
// Gateway exchange. It is the Go equivalent of structuredClone(sourceTool).
func toolDescriptorMap(tool mcpclient.Tool) (map[string]any, error) {
	raw, err := json.Marshal(tool)
	if err != nil {
		return nil, err
	}
	descriptor := map[string]any{}
	if err := json.Unmarshal(raw, &descriptor); err != nil {
		return nil, err
	}
	return descriptor, nil
}

// toolDescriptorSHA256 hashes a tool descriptor exactly like
// toolDescriptorSha256 in the removed packages/contracts/src/tool-publications.ts.
func toolDescriptorSHA256(descriptor any) string {
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(descriptor)))
	return hex.EncodeToString(sum[:])
}

// publicationAppResourceURIs collects the distinct MCP App resource URIs a
// descriptor advertises. Mirrors appResourceUris in tool-publications.ts.
func publicationAppResourceURIs(descriptor map[string]any) []string {
	meta, ok := descriptor["_meta"].(map[string]any)
	if !ok {
		return nil
	}
	uris := make([]string, 0, 3)
	seen := map[string]bool{}
	add := func(value any) {
		uri, ok := value.(string)
		if !ok || uri == "" || seen[uri] {
			return
		}
		seen[uri] = true
		uris = append(uris, uri)
	}
	if ui, ok := meta["ui"].(map[string]any); ok {
		add(ui["resourceUri"])
	}
	add(meta["ui/resourceUri"])
	add(meta["openai/outputTemplate"])
	return uris
}

// publicationAppOnlyTool reports whether a descriptor is an App-only tool that
// must not be published as a model-visible tool. Mirrors isAppOnlyToolDescriptor.
func publicationAppOnlyTool(descriptor map[string]any) bool {
	meta, ok := descriptor["_meta"].(map[string]any)
	if !ok {
		return false
	}
	if ui, ok := meta["ui"].(map[string]any); ok {
		if visibility, ok := ui["visibility"].([]any); ok {
			hasApp := false
			hasModel := false
			for _, value := range visibility {
				scope, ok := value.(string)
				if !ok {
					continue
				}
				if scope == "app" {
					hasApp = true
				}
				if scope == "model" {
					hasModel = true
				}
			}
			return hasApp && !hasModel
		}
	}
	return meta["openai/visibility"] == "private"
}

// publicationAppResourceRouteKey strips the query and fragment of a ui:// URI so
// two builds of the same App resource share one route key.
func publicationAppResourceRouteKey(uri string) string {
	if !strings.HasPrefix(uri, "ui://") {
		return uri
	}
	if index := strings.IndexAny(uri, "?#"); index >= 0 {
		return uri[:index]
	}
	return uri
}
