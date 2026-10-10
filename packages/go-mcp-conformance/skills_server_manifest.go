package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var skillNamespacedMetaKey = regexp.MustCompile(`(?i)^[a-z0-9-]+(\.[a-z0-9-]+)+/`)

var skillsManifestIDs = []string{
	"sep-2640-skillmd-mimetype", "sep-2640-skillmd-metadata-name",
	"sep-2640-skillmd-metadata-description", "sep-2640-final-segment-equals-name", "sep-2640-meta-prefix",
}

// RunSkillsManifest ports the SEP-2640 SKILL.md resource metadata scenario.
func RunSkillsManifest(ctx context.Context, endpoint string, client *http.Client) []Check {
	_, declared, err := skillsServerDiscovery(ctx, endpoint, client)
	if err != nil {
		return []Check{failure("sep-2640-skills-manifest-setup", "SkillsManifestSetup", "Discover Skills extension", err.Error())}
	}
	if !declared {
		return skillsSkip(skillsManifestIDs, "server did not declare Skills extension")
	}
	resources, resourceErr := skillsServerList(ctx, endpoint, "resources/list", "resources", client)
	var resource map[string]any
	for _, candidate := range resources {
		if uri, ok := candidate["uri"].(string); ok && skillManifestName(uri) != "" {
			resource = candidate
			break
		}
	}
	uri, _ := resource["uri"].(string)
	if uri == "" {
		entries, listErr := skillsServerList(ctx, endpoint, "skills/list", "skills", client)
		if listErr != nil {
			return []Check{failure("sep-2640-skills-manifest-setup", "SkillsManifestSetup", "List Skills", fmt.Sprintf("resources/list: %v; skills/list: %v", resourceErr, listErr))}
		}
		for _, entry := range entries {
			if candidate, ok := entry["uri"].(string); ok && skillManifestName(candidate) != "" {
				uri = candidate
				break
			}
		}
	}
	if uri == "" {
		checks := []Check{}
		for i, id := range skillsManifestIDs {
			status := "WARNING"
			if i == 3 {
				status = "FAILURE"
			}
			checks = append(checks, skillsStatus(id, false, status, "no SKILL.md resource discovered"))
		}
		return checks
	}
	content, readErr := skillReadManifest(ctx, endpoint, uri, client)
	text, _ := content["text"].(string)
	front := skillFrontmatter(text)
	mime, _ := content["mimeType"].(string)
	if mime == "" {
		mime, _ = resource["mimeType"].(string)
	}
	checks := make([]Check, 0, 5)
	checks = append(checks, skillsStatus(skillsManifestIDs[0], mime == "text/markdown", "WARNING", fmt.Sprintf("expected text/markdown, got %q; read error: %v", mime, readErr)))
	name, _ := resource["name"].(string)
	checks = append(checks, skillsStatus(skillsManifestIDs[1], name != "" && name == front["name"], "WARNING", "resource name differs from frontmatter name"))
	description, _ := resource["description"].(string)
	checks = append(checks, skillsStatus(skillsManifestIDs[2], description != "" && description == front["description"], "WARNING", "resource description differs from frontmatter description"))
	checks = append(checks, skillsStatus(skillsManifestIDs[3], front["name"] != "" && skillManifestName(uri) == front["name"], "FAILURE", "URI final skill segment differs from frontmatter name"))
	meta := objectField(content, "_meta")
	if len(meta) == 0 {
		meta = objectField(resource, "_meta")
	}
	metaValid := true
	for key := range meta {
		if strings.HasPrefix(key, "io.modelcontextprotocol.skills/") || skillNamespacedMetaKey.MatchString(key) {
			continue
		}
		metaValid = false
		break
	}
	checks = append(checks, skillsStatus(skillsManifestIDs[4], metaValid, "WARNING", "un-namespaced _meta key lacks Skills prefix"))
	return checks
}
