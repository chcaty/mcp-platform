package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

var skillsDirectoryIDs = []string{
	"sep-2640-capability-directory-read-flag", "sep-2640-directory-read-method-registered",
	"sep-2640-directory-read-result-resources-shape", "sep-2640-directory-read-subdir-mimetype",
	"sep-2640-directory-read-invalid-params", "sep-2640-directory-read-pagination",
}

// RunSkillsDirectory ports SEP-2640 resources/directory/read validation.
func RunSkillsDirectory(ctx context.Context, endpoint string, client *http.Client) []Check {
	settings, declared, err := skillsServerDiscovery(ctx, endpoint, client)
	if err != nil {
		return []Check{failure("sep-2640-skills-directory-setup", "SkillsDirectorySetup", "Discover directoryRead", err.Error())}
	}
	if !declared || settings["directoryRead"] != true {
		return skillsSkip(skillsDirectoryIDs, "Skills directoryRead is not declared")
	}
	checks := []Check{skillsStatus(skillsDirectoryIDs[0], true, "FAILURE", "")}
	var directoryURI, fileURI string
	entries, _ := skillsServerList(ctx, endpoint, "skills/list", "skills", client)
	for _, entry := range entries {
		uri, _ := entry["uri"].(string)
		if skillManifestName(uri) != "" {
			directoryURI = strings.TrimSuffix(uri, "/SKILL.md")
			fileURI = uri
			break
		}
	}
	if directoryURI == "" {
		resources, _ := skillsServerList(ctx, endpoint, "resources/list", "resources", client)
		for _, resource := range resources {
			uri, _ := resource["uri"].(string)
			if skillManifestName(uri) != "" {
				directoryURI = strings.TrimSuffix(uri, "/SKILL.md")
				fileURI = uri
				break
			}
			if directoryURI == "" && resource["mimeType"] == "inode/directory" {
				directoryURI = uri
			}
			if fileURI == "" && resource["mimeType"] != "inode/directory" {
				fileURI = uri
			}
		}
	}
	if directoryURI == "" {
		for _, id := range skillsDirectoryIDs[1:] {
			checks = append(checks, skillsStatus(id, false, "FAILURE", "no directory discoverable via skills/list or resources/list"))
		}
		return checks
	}
	first, firstErr := skillsServerRequest(ctx, endpoint, "resources/directory/read", map[string]any{"uri": directoryURI}, 4501, client)
	firstResult := objectField(first.Body, "result")
	methodOK := firstErr == nil && rpcErrorCode(first.Body) == 0 && firstResult != nil
	checks = append(checks, skillsStatus(skillsDirectoryIDs[1], methodOK, "FAILURE", fmt.Sprintf("directory read failed: transport=%v code=%d", firstErr, rpcErrorCode(first.Body))))
	children, shapeOK := firstResult["resources"].([]any)
	if shapeOK {
		for _, child := range children {
			item, ok := child.(map[string]any)
			if !ok {
				shapeOK = false
				break
			}
			if _, ok := item["uri"].(string); !ok {
				shapeOK = false
				break
			}
		}
	}
	checks = append(checks, skillsStatus(skillsDirectoryIDs[2], shapeOK, "FAILURE", "directory result lacks valid resources[]"))
	subdir := false
	for _, child := range children {
		if item, ok := child.(map[string]any); ok && item["mimeType"] == "inode/directory" {
			subdir = true
			break
		}
	}
	checks = append(checks, skillsStatus(skillsDirectoryIDs[3], subdir, "FAILURE", "directory has no subdirectory child to verify inode/directory"))
	if fileURI == "" {
		for _, child := range children {
			if item, ok := child.(map[string]any); ok && item["mimeType"] != "inode/directory" {
				fileURI, _ = item["uri"].(string)
				break
			}
		}
	}
	if fileURI == "" {
		checks = append(checks, skillsStatus(skillsDirectoryIDs[4], false, "FAILURE", "no non-directory file available for -32602 probe"))
	} else {
		invalid, invalidErr := skillsServerRequest(ctx, endpoint, "resources/directory/read", map[string]any{"uri": fileURI}, 4502, client)
		checks = append(checks, skillsStatus(skillsDirectoryIDs[4], invalidErr == nil && rpcErrorCode(invalid.Body) == -32602, "FAILURE", fmt.Sprintf("non-directory URI: transport=%v code=%d", invalidErr, rpcErrorCode(invalid.Body))))
	}
	cursor, _ := firstResult["nextCursor"].(string)
	paginationOK := methodOK && cursor == ""
	if cursor != "" {
		second, secondErr := skillsServerRequest(ctx, endpoint, "resources/directory/read", map[string]any{"uri": directoryURI, "cursor": cursor}, 4503, client)
		_, hasResources := objectField(second.Body, "result")["resources"].([]any)
		paginationOK = secondErr == nil && rpcErrorCode(second.Body) == 0 && hasResources
	}
	checks = append(checks, skillsStatus(skillsDirectoryIDs[5], paginationOK, "FAILURE", "directory nextCursor did not round-trip"))
	return checks
}
