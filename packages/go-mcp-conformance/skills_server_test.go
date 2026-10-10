package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestSkillFrontmatterYAML(t *testing.T) {
	got := skillFrontmatter("\ufeff---\r\nname: pdf-processing\r\ndescription: 'Extract: PDF'\r\nmetadata:\r\n  category: documents\r\n  weight: 2\r\n---\r\nbody")
	want := map[string]any{"name": "pdf-processing", "description": "Extract: PDF", "metadata": map[string]any{"category": "documents", "weight": float64(2)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("frontmatter = %#v, want %#v", got, want)
	}
	if skillFrontmatter("name: missing-fence") != nil {
		t.Fatal("accepted a manifest without YAML fence")
	}
}

func TestSkillsEnumerationEmptyCatalog(t *testing.T) {
	getCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete", "ttlMs": 0, "cacheScope": "private"}
		switch rpc.Method {
		case "server/discover":
			result["capabilities"] = map[string]any{"resources": map[string]any{}, "extensions": map[string]any{skillsExtensionID: map[string]any{}}}
		case "skills/list":
			result["skills"] = []any{}
		case "skills/get":
			getCalled = true
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunSkillsEnumeration(context.Background(), server.URL, nil)
	if getCalled {
		t.Fatal("skills/get was called for an empty permitted catalog")
	}
	if len(checks) != len(skillsEnumerationIDs) {
		t.Fatalf("checks = %d, want %d", len(checks), len(skillsEnumerationIDs))
	}
	statuses := map[string]string{}
	for _, check := range checks {
		statuses[check.ID] = check.Status
	}
	if statuses["sep-2640-capability-commits-to-methods"] != "SUCCESS" || statuses["sep-2640-skills-get-unknown-uri-invalid-params"] != "SKIPPED" || statuses["sep-2640-entry-uri-required"] != "SKIPPED" {
		t.Fatalf("empty catalog statuses = %v", statuses)
	}
}

func TestSkillsServerScenarios(t *testing.T) {
	if len(skillsEnumerationIDs) != 31 {
		t.Fatalf("enumeration check IDs = %d, want 31", len(skillsEnumerationIDs))
	}
	manifest := "---\nname: pdf-processing\ndescription: Extract, fill, and assemble PDF documents\n---\n\nSkill body.\n"
	entry := map[string]any{"uri": skillManifestURI, "frontmatter": map[string]any{"name": "pdf-processing", "description": "Extract, fill, and assemble PDF documents"}, "resources": []map[string]any{{"uri": skillManifestURI, "digest": skillDigest(manifest), "size": len(manifest)}}}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete", "ttlMs": 0, "cacheScope": "private"}
		code := 0
		switch rpc.Method {
		case "server/discover":
			result["capabilities"] = map[string]any{"resources": map[string]any{}, "extensions": map[string]any{skillsExtensionID: map[string]any{"directoryRead": true}}}
		case "skills/list":
			result["skills"] = []map[string]any{entry}
		case "skills/get":
			if rpc.Params["uri"] == skillManifestURI {
				result["skill"] = entry
			} else {
				code = -32602
			}
		case "resources/list":
			result["resources"] = []map[string]any{{"uri": skillManifestURI, "name": "pdf-processing", "description": "Extract, fill, and assemble PDF documents", "mimeType": "text/markdown"}, {"uri": "skill://pdf-processing/references", "mimeType": "inode/directory"}}
		case "resources/read":
			result["contents"] = []map[string]any{{"uri": skillManifestURI, "mimeType": "text/markdown", "text": manifest}}
		case "resources/directory/read":
			if rpc.Params["uri"] == "skill://pdf-processing" {
				result["resources"] = []map[string]any{{"uri": skillManifestURI, "mimeType": "text/markdown"}, {"uri": "skill://pdf-processing/references", "mimeType": "inode/directory"}}
			} else {
				code = -32602
			}
		}
		body := map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result}
		if code != 0 {
			delete(body, "result")
			body["error"] = map[string]any{"code": code, "message": "invalid params"}
		}
		writeJSON(writer, http.StatusOK, body)
	}))
	defer server.Close()
	for _, group := range [][]Check{RunSkillsEnumeration(context.Background(), server.URL, nil), RunSkillsDirectory(context.Background(), server.URL, nil), RunSkillsManifest(context.Background(), server.URL, nil)} {
		for _, check := range group {
			if check.Status != "SUCCESS" {
				t.Errorf("check = %+v", check)
			}
		}
	}
}
