package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
