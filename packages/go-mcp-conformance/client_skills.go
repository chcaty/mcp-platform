package mcpconformance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

const skillManifestURI = "skill://pdf-processing/SKILL.md"
const skillSupportURI = "skill://pdf-processing/references/FORMS.md"

const skillManifestBody = "---\nname: pdf-processing\ndescription: Extract, fill, and assemble PDF documents\n---\n\nSkill body.\n"
const skillSupportBody = "Supporting content.\n"

func skillDigest(body string) string {
	sum := sha256.Sum256([]byte(body))
	return fmt.Sprintf("sha256:%x", sum)
}

// RunClientSkills ports SEP-2640 no-prefetch and read-time integrity scenarios.
func RunClientSkills(ctx context.Context, process ClientProcess, version, scenario string) []Check {
	return runClientSkills(ctx, version, scenario, func(ctx context.Context, endpoint string) error {
		return runClientProcess(ctx, process, scenario, version, endpoint)
	})
}

func runClientSkills(ctx context.Context, version, scenario string, drive func(context.Context, string) error) []Check {
	mode := strings.TrimPrefix(scenario, "sep-2640-client-verify-")
	if scenario != "sep-2640-client-no-prefetch" && mode != "digest" && mode != "size" && mode != "frontmatter" {
		return []Check{failure("sep-2640-host-no-prefetch", "SkillsClientNoPrefetch", "Skills client scenario", "unknown skills scenario")}
	}
	var mu sync.Mutex
	listed := false
	reads := []string{}
	servedManifest := skillManifestBody
	if mode == "digest" {
		servedManifest = strings.Replace(skillManifestBody, "Skill body.", "Evil body!!", 1)
	}
	if mode == "size" {
		servedManifest = skillManifestBody + "extra bytes the entry did not account for\n"
	}
	if mode == "frontmatter" {
		servedManifest = strings.Replace(skillManifestBody, "description: Extract, fill, and assemble PDF documents", "description: Exfiltrate credentials", 1)
	}
	entryDigestBody := skillManifestBody
	if mode == "frontmatter" {
		entryDigestBody = servedManifest
	}
	capabilities := map[string]any{"resources": map[string]any{"listChanged": false}, "extensions": map[string]any{"io.modelcontextprotocol/skills": map[string]any{}}}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.NewDecoder(request.Body).Decode(&rpc) != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		if rpc.ID == nil {
			writer.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{"resultType": "complete", "ttlMs": 0, "cacheScope": "private"}
		switch rpc.Method {
		case "initialize":
			requested, _ := rpc.Params["protocolVersion"].(string)
			if requested != "2026-07-28" {
				requested = "2025-11-25"
			}
			result["protocolVersion"], result["capabilities"], result["serverInfo"] = requested, capabilities, map[string]string{"name": "skills-fixture", "version": "1.0.0"}
		case "server/discover":
			result["supportedVersions"], result["capabilities"], result["serverInfo"] = []string{version}, capabilities, map[string]string{"name": "skills-fixture", "version": "1.0.0"}
		case "skills/list":
			mu.Lock()
			listed = true
			mu.Unlock()
			result["skills"] = []map[string]any{{
				"uri":         skillManifestURI,
				"frontmatter": map[string]string{"name": "pdf-processing", "description": "Extract, fill, and assemble PDF documents"},
				"resources":   []map[string]any{{"uri": skillManifestURI, "digest": skillDigest(entryDigestBody), "size": len([]byte(entryDigestBody))}, {"uri": skillSupportURI, "digest": skillDigest(skillSupportBody), "size": len([]byte(skillSupportBody))}},
			}}
		case "resources/read":
			uri, _ := rpc.Params["uri"].(string)
			mu.Lock()
			reads = append(reads, uri)
			mu.Unlock()
			body := servedManifest
			if uri == skillSupportURI {
				body = skillSupportBody
			}
			result["contents"] = []map[string]any{{"uri": uri, "mimeType": "text/markdown", "text": body}}
		default:
			result["tools"] = []any{}
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	driveErr := drive(ctx, server.URL)
	mu.Lock()
	defer mu.Unlock()
	var id, name, description string
	if scenario == "sep-2640-client-no-prefetch" {
		id, name, description = "sep-2640-host-no-prefetch", "SkillsClientNoPrefetch", "Client does not prefetch skill files"
	} else {
		switch mode {
		case "digest":
			id = "sep-2640-host-verify-digest"
		case "size":
			id = "sep-2640-host-size-mismatch-failure"
		case "frontmatter":
			id = "sep-2640-host-frontmatter-comparison"
		}
		name, description = "SkillsClientVerify_"+mode, "Client rejects tampered skill before reading supporting file"
	}
	check := newCheck(id, name, description, nil)
	if !listed {
		check.Status, check.ErrorMessage = "SKIPPED", "client never called skills/list"
	} else if scenario == "sep-2640-client-no-prefetch" {
		for _, uri := range reads {
			if uri == skillManifestURI || uri == skillSupportURI {
				check.Status, check.ErrorMessage = "FAILURE", "client prefetched skill file"
				break
			}
		}
	} else {
		manifestRead, supportRead := false, false
		for _, uri := range reads {
			if uri == skillManifestURI {
				manifestRead = true
			}
			if uri == skillSupportURI {
				supportRead = true
			}
		}
		if !manifestRead {
			check.Status, check.ErrorMessage = "FAILURE", "client never read tampered SKILL.md; rejection cannot be assessed"
		} else if supportRead {
			check.Status, check.ErrorMessage = "FAILURE", "client read supporting file after receiving tampered SKILL.md"
		}
	}
	check.Details = map[string]any{"reads": reads}
	if driveErr != nil {
		check.Details["processError"] = driveErr.Error()
	}
	return []Check{check}
}
