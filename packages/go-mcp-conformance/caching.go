package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

type rawRPCResult struct {
	Status int
	Body   map[string]any
}

// sendStatelessRPC preserves extension fields that the typed Go SDK may not
// know yet. The official draft conformance runner likewise inspects raw JSON.
func sendStatelessRPC(ctx context.Context, client *http.Client, endpoint, version, method string, params map[string]any, id int) (rawRPCResult, error) {
	prepared := make(map[string]any, len(params)+1)
	for key, value := range params {
		prepared[key] = value
	}
	meta := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-client", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	if overrides, ok := prepared["_meta"].(map[string]any); ok {
		for key, value := range overrides {
			meta[key] = value
		}
	}
	prepared["_meta"] = meta
	return sendRawRPC(ctx, client, endpoint, version, method, prepared, id)
}

func sendRawRPC(ctx context.Context, client *http.Client, endpoint, headerVersion, method string, params map[string]any, id int) (rawRPCResult, error) {
	return sendRawRPCWithHeaders(ctx, client, endpoint, headerVersion, method, params, id, nil)
}

func sendRawRPCWithHeaders(ctx context.Context, client *http.Client, endpoint, headerVersion, method string, params map[string]any, id int, overrides map[string]string) (rawRPCResult, error) {
	if client == nil {
		client = http.DefaultClient
	}
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return rawRPCResult{}, err
	}
	request, err := http.NewRequestWithContext(probeCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return rawRPCResult{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Protocol-Version", headerVersion)
	request.Header.Set("Mcp-Method", method)
	nameField := ""
	switch method {
	case "tools/call", "prompts/get":
		nameField = "name"
	case "resources/read":
		nameField = "uri"
	case "tasks/get", "tasks/update", "tasks/cancel":
		nameField = "taskId"
	}
	if name, ok := params[nameField].(string); nameField != "" && ok && name != "" {
		request.Header.Set("Mcp-Name", name)
	}
	for key, value := range overrides {
		if strings.HasPrefix(key, "-") {
			request.Header.Del(strings.TrimPrefix(key, "-"))
			continue
		}
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return rawRPCResult{}, err
	}
	defer response.Body.Close()
	result := rawRPCResult{Status: response.StatusCode}
	result.Body, err = readMatchingRPC(probeCtx, response, id)
	return result, err
}

// RunCaching ports the seven SEP-2549 checks from the official draft runner.
func RunCaching(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	checks := make([]Check, 0, 7)
	type fields struct {
		endpoint string
		ttl      any
		scope    any
		hasTTL   bool
		hasScope bool
	}
	var observed []fields
	query := func(id, name, method string, params map[string]any, rpcID int) map[string]any {
		check := newCheck(id, name, method+" response includes ttlMs and cacheScope caching hints", nil)
		response, err := sendStatelessRPC(ctx, client, endpoint, version, method, params, rpcID)
		if err != nil {
			check.Status = "FAILURE"
			check.ErrorMessage = method + " request failed: " + err.Error()
			checks = append(checks, check)
			return nil
		}
		if rpcError, ok := response.Body["error"].(map[string]any); ok {
			check.Status = "FAILURE"
			check.ErrorMessage = fmt.Sprintf("%s returned JSON-RPC error %v: %v", method, rpcError["code"], rpcError["message"])
			check.Details = map[string]any{"error": rpcError}
			checks = append(checks, check)
			return nil
		}
		result, ok := response.Body["result"].(map[string]any)
		if !ok {
			check.Status = "FAILURE"
			check.ErrorMessage = method + " response has no result object"
			checks = append(checks, check)
			return nil
		}
		ttl, hasTTL := result["ttlMs"]
		scope, hasScope := result["cacheScope"]
		observed = append(observed, fields{method, ttl, scope, hasTTL, hasScope})
		check.Details = map[string]any{"ttlMs": ttl, "cacheScope": scope, "hasTtlMs": hasTTL, "hasCacheScope": hasScope}
		if !hasTTL || !hasScope {
			check.Status = "FAILURE"
			var missing []string
			if !hasTTL {
				missing = append(missing, method+" response missing ttlMs")
			}
			if !hasScope {
				missing = append(missing, method+" response missing cacheScope")
			}
			check.ErrorMessage = strings.Join(missing, "; ")
		}
		checks = append(checks, check)
		return result
	}
	query("sep-2549-tools-list-caching-hints", "ToolsListCachingHints", "tools/list", nil, 1)
	query("sep-2549-prompts-list-caching-hints", "PromptsListCachingHints", "prompts/list", nil, 2)
	resources := query("sep-2549-resources-list-caching-hints", "ResourcesListCachingHints", "resources/list", nil, 3)
	query("sep-2549-resources-templates-list-caching-hints", "ResourcesTemplatesListCachingHints", "resources/templates/list", nil, 4)
	uri := ""
	if items, ok := resources["resources"].([]any); ok && len(items) > 0 {
		if first, ok := items[0].(map[string]any); ok {
			uri, _ = first["uri"].(string)
		}
	}
	if uri != "" {
		query("sep-2549-resources-read-caching-hints", "ResourcesReadCachingHints", "resources/read", map[string]any{"uri": uri}, 5)
	} else {
		check := newCheck("sep-2549-resources-read-caching-hints", "ResourcesReadCachingHints", "resources/read response includes ttlMs and cacheScope caching hints", nil)
		check.Status = "SKIPPED"
		check.ErrorMessage = "resources/read was not exercised: resources/list failed or returned no resources."
		checks = append(checks, check)
	}
	ttlCheck := newCheck("sep-2549-ttl-non-negative", "TtlNonNegative", "All ttlMs values are non-negative integers", nil)
	scopeCheck := newCheck("sep-2549-cache-scope-valid", "CacheScopeValid", "All cacheScope values are \"public\" or \"private\"", nil)
	var ttlErrors, scopeErrors []string
	var ttlEndpoints, scopeEndpoints []map[string]any
	hasAnyTTL, hasAnyScope := false, false
	for _, item := range observed {
		ttlEndpoints = append(ttlEndpoints, map[string]any{"endpoint": item.endpoint, "ttlMs": item.ttl})
		scopeEndpoints = append(scopeEndpoints, map[string]any{"endpoint": item.endpoint, "cacheScope": item.scope})
		if item.hasTTL {
			hasAnyTTL = true
			value, ok := item.ttl.(float64)
			if !ok || value < 0 || math.Trunc(value) != value {
				ttlErrors = append(ttlErrors, item.endpoint+": ttlMs must be a non-negative integer")
			}
		}
		if item.hasScope {
			hasAnyScope = true
			if item.scope != "public" && item.scope != "private" {
				scopeErrors = append(scopeErrors, item.endpoint+": cacheScope must be public or private")
			}
		}
	}
	if !hasAnyTTL {
		ttlErrors = append(ttlErrors, "no endpoints returned ttlMs")
	}
	if !hasAnyScope {
		scopeErrors = append(scopeErrors, "no endpoints returned cacheScope")
	}
	ttlCheck.Details = map[string]any{"endpoints": ttlEndpoints}
	scopeCheck.Details = map[string]any{"endpoints": scopeEndpoints}
	if len(ttlErrors) > 0 {
		ttlCheck.Status, ttlCheck.ErrorMessage = "FAILURE", strings.Join(ttlErrors, "; ")
	}
	if len(scopeErrors) > 0 {
		scopeCheck.Status, scopeCheck.ErrorMessage = "FAILURE", strings.Join(scopeErrors, "; ")
	}
	return append(checks, ttlCheck, scopeCheck)
}
