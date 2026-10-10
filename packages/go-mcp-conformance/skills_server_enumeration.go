package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
)

var skillsEnumerationIDs = []string{
	"sep-2640-capability-declaration-inline", "sep-2640-capability-requires-resources", "sep-2640-capability-commits-to-methods", "sep-2640-capability-empty-object",
	"sep-2640-skills-list-implemented", "sep-2640-skills-list-pagination", "sep-2640-skills-list-entry-atomic", "sep-2640-skills-list-cache-attributes",
	"sep-2640-entry-uri-required", "sep-2640-entry-frontmatter-required", "sep-2640-entry-uri-matches-frontmatter-name", "sep-2640-skill-uri-scheme", "sep-2640-entry-resources-required", "sep-2640-resources-complete", "sep-2640-resources-uri-within-skill", "sep-2640-resources-digest-format", "sep-2640-resources-size-required", "sep-2640-limit-resources-per-skill", "sep-2640-limit-total-size", "sep-2640-metadata-reserved-prefix", "sep-2640-name-naming-rules", "sep-2640-authority-reg-name", "sep-2640-names-should-be-unique",
	"sep-2640-skills-get-implemented", "sep-2640-skills-get-entry-shape", "sep-2640-skills-get-cache-attributes", "sep-2640-skills-get-no-cursor", "sep-2640-skills-get-unknown-uri-invalid-params",
	"sep-2640-skillmd-required", "sep-2640-skillmd-frontmatter", "sep-2640-entry-frontmatter-identical",
}

var skillDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var skillNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)
var skillAuthorityPattern = regexp.MustCompile(`^(?:[A-Za-z0-9\-._~!$&'()*+,;=]|%[0-9A-Fa-f]{2})*$`)

// RunSkillsEnumeration ports the SEP-2640 skills/list and skills/get checks.
func RunSkillsEnumeration(ctx context.Context, endpoint string, client *http.Client) []Check {
	settings, declared, err := skillsServerDiscovery(ctx, endpoint, client)
	if err != nil {
		return []Check{failure("sep-2640-skills-enumeration-setup", "SkillsEnumerationSetup", "Discover Skills extension", err.Error())}
	}
	if !declared {
		return skillsSkip(skillsEnumerationIDs, "server did not declare Skills extension")
	}
	checks := []Check{}
	add := func(id string, valid bool, message string) {
		checks = append(checks, skillsStatus(id, valid, "FAILURE", message))
	}
	add("sep-2640-capability-empty-object", settings != nil, "Skills extension declaration is not a settings object")
	inline := settings != nil
	for _, key := range []string{"config", "specVersion", "stability", "id"} {
		if _, present := settings[key]; present {
			inline = false
		}
	}
	if settings == nil {
		checks = append(checks, skillsStatus("sep-2640-capability-declaration-inline", false, "SKIPPED", "declared value is not a settings object"))
	} else {
		add("sep-2640-capability-declaration-inline", inline, "Skills settings use a nonstandard envelope")
	}
	discovered, discoverErr := skillsServerRequest(ctx, endpoint, "server/discover", map[string]any{}, 4601, client)
	caps := objectField(objectField(discovered.Body, "result"), "capabilities")
	add("sep-2640-capability-requires-resources", discoverErr == nil && objectField(caps, "resources") != nil, "Skills server did not declare base resources capability")
	first, firstErr := skillsServerRequest(ctx, endpoint, "skills/list", map[string]any{}, 4602, client)
	firstResult := objectField(first.Body, "result")
	firstEntries, firstArray := firstResult["skills"].([]any)
	listOK := firstErr == nil && rpcErrorCode(first.Body) == 0 && firstArray
	add("sep-2640-skills-list-implemented", listOK, fmt.Sprintf("skills/list failed: transport=%v code=%d", firstErr, rpcErrorCode(first.Body)))
	if !listOK {
		checks = append(checks, skillsStatus("sep-2640-capability-commits-to-methods", false, "FAILURE", "declared Skills extension does not implement skills/list"))
		for _, id := range skillsEnumerationIDs[5:] {
			checks = append(checks, skillsStatus(id, false, "SKIPPED", "skills/list prerequisite failed"))
		}
		return checks
	}
	allEntries := []map[string]any{}
	pageEntries := [][]any{firstEntries}
	for _, item := range firstEntries {
		if entry, ok := item.(map[string]any); ok {
			allEntries = append(allEntries, entry)
		}
	}
	cursor, _ := firstResult["nextCursor"].(string)
	paginationOK := true
	seenCursor := map[string]bool{}
	for page := 0; cursor != "" && page < 49; page++ {
		if seenCursor[cursor] {
			paginationOK = false
			break
		}
		seenCursor[cursor] = true
		response, pageErr := skillsServerRequest(ctx, endpoint, "skills/list", map[string]any{"cursor": cursor}, 4603+page, client)
		result := objectField(response.Body, "result")
		items, ok := result["skills"].([]any)
		if pageErr != nil || rpcErrorCode(response.Body) != 0 || !ok {
			paginationOK = false
			break
		}
		pageEntries = append(pageEntries, items)
		for _, item := range items {
			if entry, ok := item.(map[string]any); ok {
				allEntries = append(allEntries, entry)
			}
		}
		cursor, _ = result["nextCursor"].(string)
	}
	if cursor != "" {
		paginationOK = false
	}
	add("sep-2640-skills-list-pagination", paginationOK, "nextCursor failed or repeated")
	atomic := true
	uriPages := map[string]int{}
	for pageIndex, page := range pageEntries {
		for _, raw := range page {
			entry, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if uri, ok := entry["uri"].(string); ok {
				if earlier, seen := uriPages[uri]; seen && earlier != pageIndex {
					atomic = false
				}
				uriPages[uri] = pageIndex
			}
		}
	}
	add("sep-2640-skills-list-entry-atomic", atomic, "skill URI appeared across pages")
	_, hasTTL := firstResult["ttlMs"]
	_, hasScope := firstResult["cacheScope"]
	cacheOK := hasTTL && hasScope
	add("sep-2640-skills-list-cache-attributes", cacheOK, "skills/list lacks valid caching attributes")
	entryIDs := skillsEnumerationIDs[8:23]
	if len(allEntries) == 0 {
		checks = append(checks, skillsSkip(entryIDs, "skills/list returned empty catalog")...)
	} else {
		valid := map[string]bool{}
		status := map[string]string{}
		sawResourceArray := false
		messages := map[string]string{}
		for _, id := range entryIDs {
			valid[id] = true
		}
		fail := func(id, message string) {
			valid[id] = false
			if messages[id] == "" {
				messages[id] = message
			}
		}
		names := map[string]bool{}
		for _, entry := range allEntries {
			uri, uriOK := entry["uri"].(string)
			if !uriOK || uri == "" {
				fail("sep-2640-entry-uri-required", "entry URI missing")
			}
			front := objectField(entry, "frontmatter")
			name, nameOK := front["name"].(string)
			if !nameOK || name == "" {
				fail("sep-2640-entry-frontmatter-required", "frontmatter.name missing")
			}
			if _, ok := front["description"].(string); !ok {
				fail("sep-2640-entry-frontmatter-required", "frontmatter.description missing")
			}
			if skillManifestName(uri) != name {
				fail("sep-2640-entry-uri-matches-frontmatter-name", "URI segment differs from frontmatter.name")
			}
			parsed, parseErr := url.Parse(uri)
			if parseErr != nil || parsed.Scheme != "skill" {
				fail("sep-2640-skill-uri-scheme", "entry URI does not use skill scheme")
				status["sep-2640-skill-uri-scheme"] = "WARNING"
			}
			if !skillNamePattern.MatchString(name) || strings.Contains(name, "--") {
				fail("sep-2640-name-naming-rules", "skill name violates naming rules")
			}
			if parsed != nil && !skillAuthorityPattern.MatchString(parsed.Host) {
				fail("sep-2640-authority-reg-name", "skill URI authority violates reg-name syntax")
			}
			if names[name] {
				fail("sep-2640-names-should-be-unique", "duplicate skill name")
			}
			names[name] = true
			for key := range objectField(front, "metadata") {
				if strings.HasPrefix(key, "io.modelcontextprotocol/") {
					fail("sep-2640-metadata-reserved-prefix", "frontmatter metadata uses reserved prefix")
				}
			}
			resourceList, listIsArray := entry["resources"].([]any)
			if !listIsArray && entry["resources"] != "dynamic" {
				fail("sep-2640-entry-resources-required", "resources must be array or dynamic")
			}
			if !listIsArray {
				continue
			}
			sawResourceArray = true
			if len(resourceList) > 512 {
				fail("sep-2640-limit-resources-per-skill", "more than 512 resources")
			}
			seenManifest := false
			seenResources := map[string]bool{}
			var total float64
			for _, raw := range resourceList {
				resource, ok := raw.(map[string]any)
				if !ok {
					fail("sep-2640-entry-resources-required", "resource entry is not object")
					continue
				}
				resURI, ok := resource["uri"].(string)
				if !ok || resURI == "" {
					fail("sep-2640-resources-complete", "resource URI missing")
				}
				if resURI == uri {
					seenManifest = true
				}
				if seenResources[resURI] {
					fail("sep-2640-resources-complete", "duplicate resource URI")
				}
				seenResources[resURI] = true
				root := strings.TrimSuffix(uri, "/SKILL.md")
				if root != uri && resURI != uri && !strings.HasPrefix(resURI, root+"/") {
					fail("sep-2640-resources-uri-within-skill", "resource lies outside skill root")
				}
				digest, _ := resource["digest"].(string)
				if !skillDigestPattern.MatchString(digest) {
					fail("sep-2640-resources-digest-format", "resource digest malformed")
				}
				size, ok := resource["size"].(float64)
				if !ok || size < 0 || size != float64(int64(size)) {
					fail("sep-2640-resources-size-required", "resource size invalid")
				} else {
					total += size
				}
			}
			if !seenManifest {
				fail("sep-2640-resources-complete", "SKILL.md missing from resource list")
			}
			if total > 16*1024*1024 {
				fail("sep-2640-limit-total-size", "resource total exceeds 16 MiB")
			}
		}
		for _, id := range entryIDs {
			if !sawResourceArray && (id == "sep-2640-resources-complete" || id == "sep-2640-resources-uri-within-skill" || id == "sep-2640-resources-digest-format" || id == "sep-2640-resources-size-required" || id == "sep-2640-limit-resources-per-skill" || id == "sep-2640-limit-total-size") {
				checks = append(checks, skillsStatus(id, false, "SKIPPED", "all entries have dynamic resources"))
				continue
			}
			if valid[id] {
				add(id, true, "")
			} else {
				failureStatus := status[id]
				if failureStatus == "" {
					failureStatus = "FAILURE"
				}
				checks = append(checks, skillsStatus(id, false, failureStatus, messages[id]))
			}
		}
	}
	getIDs := skillsEnumerationIDs[23:28]
	if len(allEntries) == 0 {
		checks = append(checks, skillsSkip(getIDs, "no skill to retrieve")...)
		checks = append(checks, skillsStatus("sep-2640-capability-commits-to-methods", true, "FAILURE", ""))
		checks = append(checks, skillsSkip(skillsEnumerationIDs[28:], "no skill to read back")...)
		return checks
	}
	uri := ""
	var selectedEntry map[string]any
	for _, entry := range allEntries {
		if candidate, ok := entry["uri"].(string); ok && candidate != "" {
			uri = candidate
			selectedEntry = entry
			break
		}
	}
	if uri == "" {
		checks = append(checks, skillsSkip(getIDs, "no listed entry carries a URI")...)
	} else {
		got, getErr := skillsServerRequest(ctx, endpoint, "skills/get", map[string]any{"uri": uri}, 4670, client)
		result := objectField(got.Body, "result")
		getOK := getErr == nil && rpcErrorCode(got.Body) == 0 && result != nil
		add("sep-2640-skills-get-implemented", getOK, fmt.Sprintf("skills/get failed: %v code=%d", getErr, rpcErrorCode(got.Body)))
		if !getOK {
			checks = append(checks, skillsSkip(getIDs[1:], "skills/get prerequisite failed")...)
			checks = append(checks, skillsStatus("sep-2640-capability-commits-to-methods", false, "FAILURE", "declared Skills extension does not implement skills/get"))
		} else {
			skill := objectField(result, "skill")
			_, frontOK := skill["frontmatter"].(map[string]any)
			_, arrayOK := skill["resources"].([]any)
			add("sep-2640-skills-get-entry-shape", skill["uri"] == uri && frontOK && (arrayOK || skill["resources"] == "dynamic"), "skills/get returned malformed skill")
			_, getTTL := result["ttlMs"]
			_, getScope := result["cacheScope"]
			add("sep-2640-skills-get-cache-attributes", getTTL && getScope, "skills/get lacks cache attributes")
			_, hasCursor := result["nextCursor"]
			add("sep-2640-skills-get-no-cursor", !hasCursor, "skills/get returned nextCursor")
			unknown, unknownErr := skillsServerRequest(ctx, endpoint, "skills/get", map[string]any{"uri": "skill://mcp-conformance-nonexistent-skill-9f3a2b/SKILL.md"}, 4671, client)
			add("sep-2640-skills-get-unknown-uri-invalid-params", unknownErr == nil && rpcErrorCode(unknown.Body) == -32602, fmt.Sprintf("unknown URI code=%d error=%v", rpcErrorCode(unknown.Body), unknownErr))
			checks = append(checks, skillsStatus("sep-2640-capability-commits-to-methods", true, "FAILURE", ""))
		}
	}
	readIDs := skillsEnumerationIDs[28:]
	if uri == "" {
		checks = append(checks, skillsSkip(readIDs, "no skill to read back")...)
		return checks
	}
	content, readErr := skillReadManifest(ctx, endpoint, uri, client)
	add("sep-2640-skillmd-required", readErr == nil, fmt.Sprintf("SKILL.md read failed: %v", readErr))
	text, _ := content["text"].(string)
	front := skillFrontmatter(text)
	frontName, nameOK := front["name"].(string)
	frontDescription, descriptionOK := front["description"].(string)
	add("sep-2640-skillmd-frontmatter", nameOK && frontName != "" && descriptionOK && frontDescription != "", "SKILL.md lacks valid frontmatter")
	listedFront := objectField(selectedEntry, "frontmatter")
	add("sep-2640-entry-frontmatter-identical", front != nil && reflect.DeepEqual(front, listedFront), "listed frontmatter differs from SKILL.md")
	return checks
}
