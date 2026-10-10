package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"go.yaml.in/yaml/v3"
)

const skillsExtensionID = "io.modelcontextprotocol/skills"

func skillsServerRequest(ctx context.Context, endpoint, method string, params map[string]any, id int, client *http.Client) (rawRPCResult, error) {
	params["_meta"] = map[string]any{"io.modelcontextprotocol/clientCapabilities": map[string]any{"extensions": map[string]any{skillsExtensionID: map[string]any{}}}}
	return sendStatelessRPC(ctx, client, endpoint, "2026-07-28", method, params, id)
}

func skillsServerDiscovery(ctx context.Context, endpoint string, client *http.Client) (map[string]any, bool, error) {
	response, err := skillsServerRequest(ctx, endpoint, "server/discover", map[string]any{}, 4401, client)
	if err != nil {
		return nil, false, err
	}
	if code := rpcErrorCode(response.Body); code != 0 {
		return nil, false, fmt.Errorf("server/discover returned %d", code)
	}
	caps := objectField(objectField(response.Body, "result"), "capabilities")
	value, declared := objectField(caps, "extensions")[skillsExtensionID]
	settings, _ := value.(map[string]any)
	return settings, declared, nil
}

func skillsServerList(ctx context.Context, endpoint, method, field string, client *http.Client) ([]map[string]any, error) {
	items := []map[string]any{}
	cursor := ""
	seen := map[string]bool{}
	for page := 0; page < 50; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		response, err := skillsServerRequest(ctx, endpoint, method, params, 4410+page, client)
		if err != nil {
			return nil, err
		}
		if code := rpcErrorCode(response.Body); code != 0 {
			return nil, fmt.Errorf("%s returned %d", method, code)
		}
		result := objectField(response.Body, "result")
		raw, ok := result[field].([]any)
		if !ok {
			return nil, fmt.Errorf("%s result lacks %s[]", method, field)
		}
		for _, value := range raw {
			if item, ok := value.(map[string]any); ok {
				items = append(items, item)
			}
		}
		cursor, _ = result["nextCursor"].(string)
		if cursor == "" {
			return items, nil
		}
		if seen[cursor] {
			return nil, fmt.Errorf("%s repeated pagination cursor", method)
		}
		seen[cursor] = true
	}
	return nil, fmt.Errorf("%s exceeded 50 pages", method)
}

func skillManifestName(uri string) string {
	scheme := strings.Index(uri, "://")
	if scheme < 0 || !strings.HasSuffix(uri, "/SKILL.md") {
		return ""
	}
	parts := strings.Split(strings.TrimSuffix(uri[scheme+3:], "/SKILL.md"), "/")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return ""
	}
	return parts[len(parts)-1]
}

func skillReadManifest(ctx context.Context, endpoint, uri string, client *http.Client) (map[string]any, error) {
	response, err := skillsServerRequest(ctx, endpoint, "resources/read", map[string]any{"uri": uri}, 4450, client)
	if err != nil {
		return nil, err
	}
	if code := rpcErrorCode(response.Body); code != 0 {
		return nil, fmt.Errorf("resources/read returned %d", code)
	}
	contents, _ := objectField(response.Body, "result")["contents"].([]any)
	for _, raw := range contents {
		if item, ok := raw.(map[string]any); ok && item["text"] != nil {
			return item, nil
		}
	}
	return nil, fmt.Errorf("resources/read returned no text content")
}

func skillFrontmatter(text string) map[string]any {
	text = strings.TrimPrefix(text, "\ufeff")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) < 3 || lines[0] != "---" {
		return nil
	}
	end := -1
	for index, line := range lines[1:] {
		if strings.TrimRight(line, " \t") == "---" {
			end = index + 1
			break
		}
	}
	if end < 0 {
		return nil
	}
	var front map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &front); err != nil {
		return nil
	}
	encoded, err := json.Marshal(front)
	if err != nil {
		return nil
	}
	var normalized map[string]any
	if json.Unmarshal(encoded, &normalized) != nil {
		return nil
	}
	return normalized
}

func skillsStatus(id string, valid bool, failureStatus, message string) Check {
	check := newCheck(id, id, id, nil)
	if !valid {
		check.Status, check.ErrorMessage = failureStatus, message
	}
	return check
}

func skillsSkip(ids []string, reason string) []Check {
	checks := make([]Check, 0, len(ids))
	for _, id := range ids {
		checks = append(checks, skillsStatus(id, false, "SKIPPED", reason))
	}
	return checks
}
