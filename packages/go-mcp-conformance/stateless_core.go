package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunStatelessCore ports the per-request metadata and discovery portion of
// server-stateless. The complete scenario also includes capability errors,
// removed methods, response streams, and subscriptions; therefore this
// function does not mark server-stateless as implemented in ServerCoverage.
func RunStatelessCore(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	checks := make([]Check, 0, 12)
	validMeta := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-client", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	for _, probe := range []struct {
		slug        string
		id          int
		meta        map[string]any
		missingMeta bool
	}{
		{slug: "missing-meta", id: 101, missingMeta: true},
		{slug: "missing-protocol-version", id: 102, meta: map[string]any{
			"io.modelcontextprotocol/clientInfo":         validMeta["io.modelcontextprotocol/clientInfo"],
			"io.modelcontextprotocol/clientCapabilities": validMeta["io.modelcontextprotocol/clientCapabilities"],
		}},
		{slug: "missing-client-capabilities", id: 104, meta: map[string]any{
			"io.modelcontextprotocol/protocolVersion": version,
			"io.modelcontextprotocol/clientInfo":      validMeta["io.modelcontextprotocol/clientInfo"],
		}},
	} {
		params := map[string]any{}
		if !probe.missingMeta {
			params["_meta"] = probe.meta
		}
		response, err := sendRawRPC(ctx, client, endpoint, version, "server/discover", params, probe.id)
		codeCheck := newCheck("sep-2575-request-meta-invalid-"+probe.slug, "RequestMetaInvalid", "Rejects request with invalid _meta with -32602 Invalid params", nil)
		statusCheck := newCheck("sep-2575-http-server-meta-invalid-400", "HttpServerMetaInvalid400", "Rejections of requests missing required _meta fields use HTTP 400 Bad Request.", nil)
		codeCheck.Details = map[string]any{"fieldIssue": probe.slug, "response": response.Body}
		statusCheck.Details = map[string]any{"fieldIssue": probe.slug, "response": response.Body}
		if err != nil {
			codeCheck.Status, codeCheck.ErrorMessage = "FAILURE", "_meta validation probe failed: "+err.Error()
			statusCheck.Status, statusCheck.ErrorMessage = "FAILURE", "_meta validation probe failed: "+err.Error()
		} else {
			if code := rpcErrorCode(response.Body); code != -32602 {
				codeCheck.Status, codeCheck.ErrorMessage = "FAILURE", fmt.Sprintf("Expected error code -32602, got %v", code)
			}
			if response.Status != http.StatusBadRequest {
				statusCheck.Status, statusCheck.ErrorMessage = "FAILURE", fmt.Sprintf("Expected HTTP 400 Bad Request, got status code %d", response.Status)
			}
		}
		checks = append(checks, codeCheck, statusCheck)
	}
	withoutInfo := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	response, err := sendRawRPC(ctx, client, endpoint, version, "server/discover", map[string]any{"_meta": withoutInfo}, 105)
	infoCheck := newCheck("sep-2575-request-meta-client-info-optional", "RequestMetaClientInfoOptional", "Serves requests whose _meta omits io.modelcontextprotocol/clientInfo", nil)
	infoCheck.Details = map[string]any{"response": response.Body}
	if err != nil {
		infoCheck.Status, infoCheck.ErrorMessage = "FAILURE", "clientInfo-less probe failed: "+err.Error()
	} else if response.Status != http.StatusOK || response.Body["error"] != nil {
		infoCheck.Status, infoCheck.ErrorMessage = "FAILURE", fmt.Sprintf("Expected HTTP 200 and a result, got HTTP %d and error %v", response.Status, response.Body["error"])
	}
	checks = append(checks, infoCheck)

	discover, discoverErr := sendRawRPC(ctx, client, endpoint, version, "server/discover", map[string]any{"_meta": validMeta}, 201)
	discoverResult := objectField(discover.Body, "result")
	capabilities := objectField(discoverResult, "capabilities")
	implements := newCheck("sep-2575-server-implements-discover", "ServerImplementsDiscover", "Servers MUST implement server/discover.", nil)
	implements.Details = map[string]any{"result": discoverResult}
	if discoverErr != nil {
		implements.Status, implements.ErrorMessage = "FAILURE", "Discovery failed: "+discoverErr.Error()
	} else if discoverResult["supportedVersions"] == nil || discoverResult["capabilities"] == nil {
		implements.Status, implements.ErrorMessage = "FAILURE", "Missing mandatory fields in discover response setup"
	}
	checks = append(checks, implements)
	identity := newCheck("sep-2575-server-identifies-in-result-meta", "ServerIdentifiesInResultMeta", "Servers SHOULD identify themselves via result _meta serverInfo", nil)
	identity.Details = map[string]any{"result": discoverResult}
	if discoverErr != nil {
		identity.Status = "SKIPPED"
		identity.Details = map[string]any{"note": "Prerequisite missing: " + discoverErr.Error()}
	} else {
		serverInfo := objectField(objectField(discoverResult, "_meta"), "io.modelcontextprotocol/serverInfo")
		if serverInfo["name"] == nil || serverInfo["version"] == nil {
			identity.Status = "WARNING"
			identity.ErrorMessage = "No serverInfo in the discover result _meta"
			if discoverResult["serverInfo"] != nil {
				identity.ErrorMessage = "serverInfo found only in the pre-#3002 result body, not in _meta"
			}
		} else {
			identity.Details = map[string]any{"serverInfo": serverInfo}
		}
	}
	checks = append(checks, identity)

	prompts, promptsErr := sendRawRPC(ctx, client, endpoint, version, "prompts/list", map[string]any{"_meta": validMeta}, 203)
	promptCheck := newCheck("sep-2575-server-declares-prompts-in-discover", "ServerDeclaresPromptsInDiscover", "Servers that support prompts MUST declare the prompts capability in DiscoverResult.", nil)
	promptCheck.Details = map[string]any{"discoverCapabilities": capabilities, "response": prompts.Body}
	if discoverErr != nil || promptsErr != nil {
		promptCheck.Status, promptCheck.ErrorMessage = "FAILURE", fmt.Sprintf("Prerequisite failed: discover=%v prompts=%v", discoverErr, promptsErr)
	} else if (objectField(prompts.Body, "result")["prompts"] != nil || rpcErrorCode(prompts.Body) != -32601) && capabilities["prompts"] == nil {
		promptCheck.Status, promptCheck.ErrorMessage = "FAILURE", "Server handles prompts but did not declare prompts capability in discover result"
	}
	checks = append(checks, promptCheck)

	tools, toolsErr := sendRawRPC(ctx, client, endpoint, version, "tools/list", map[string]any{"_meta": validMeta}, 202)
	toolsCheck := newCheck("sep-2575-discover-capabilities-match-handlers", "DiscoverCapabilitiesMatchHandlers", "capabilities matches what the server honors on real RPC calls", nil)
	toolsCheck.Details = map[string]any{"response": tools.Body}
	if discoverErr != nil || toolsErr != nil {
		toolsCheck.Status, toolsCheck.ErrorMessage = "FAILURE", fmt.Sprintf("Prerequisite failed: discover=%v tools=%v", discoverErr, toolsErr)
	} else if capabilities["tools"] != nil && objectField(tools.Body, "result")["tools"] == nil {
		toolsCheck.Status, toolsCheck.ErrorMessage = "FAILURE", "Advertised tools capability but tools/list call failed"
	} else if capabilities["tools"] == nil && rpcErrorCode(tools.Body) != -32601 {
		toolsCheck.Status, toolsCheck.ErrorMessage = "FAILURE", "Did not advertise tools capability but tools/list did not yield -32601"
	}
	checks = append(checks, toolsCheck)

	unsupportedMeta := map[string]any{}
	for key, value := range validMeta {
		unsupportedMeta[key] = value
	}
	unsupportedMeta["io.modelcontextprotocol/protocolVersion"] = "v999.0.0"
	unsupported, unsupportedErr := sendRawRPC(ctx, client, endpoint, "v999.0.0", "server/discover", map[string]any{"_meta": unsupportedMeta}, 301)
	versionCheck := newCheck("sep-2575-server-unsupported-version-error", "ServerUnsupportedVersionError", "UnsupportedProtocolVersionError lists supported versions and echoes requested version", nil)
	versionCheck.Details = map[string]any{"response": unsupported.Body}
	if unsupportedErr != nil {
		versionCheck.Status, versionCheck.ErrorMessage = "FAILURE", unsupportedErr.Error()
	} else {
		data := objectField(objectField(unsupported.Body, "error"), "data")
		supported, _ := data["supported"].([]any)
		advertised, _ := discoverResult["supportedVersions"].([]any)
		if len(supported) == 0 || !allStringsIn(supported, advertised) {
			versionCheck.Status, versionCheck.ErrorMessage = "FAILURE", "Returned supported versions do not match discovery"
		}
		if data["requested"] != "v999.0.0" {
			versionCheck.Status, versionCheck.ErrorMessage = "FAILURE", "error.data.requested must echo v999.0.0"
		}
	}
	checks = append(checks, versionCheck)
	versionHTTP := newCheck("sep-2575-http-server-unsupported-version-400", "HttpServerUnsupportedVersion400", "Unsupported protocol version returns HTTP 400", nil)
	versionHTTP.Details = map[string]any{"response": unsupported.Body}
	if unsupportedErr != nil || unsupported.Status != http.StatusBadRequest {
		versionHTTP.Status, versionHTTP.ErrorMessage = "FAILURE", fmt.Sprintf("Expected HTTP 400, got HTTP %d: %v", unsupported.Status, unsupportedErr)
	}
	checks = append(checks, versionHTTP)
	mismatch, mismatchErr := sendRawRPC(ctx, client, endpoint, version, "server/discover", map[string]any{"_meta": unsupportedMeta}, 302)
	mismatchCheck := newCheck("sep-2575-http-server-header-mismatch-400", "HttpServerHeaderMismatch400", "Header and _meta protocol versions must match", nil)
	mismatchCheck.Details = map[string]any{"response": mismatch.Body}
	if mismatchErr != nil || mismatch.Status != http.StatusBadRequest || rpcErrorCode(mismatch.Body) != -32020 {
		mismatchCheck.Status, mismatchCheck.ErrorMessage = "FAILURE", fmt.Sprintf("Expected HTTP 400 and -32020, got HTTP %d and %v: %v", mismatch.Status, rpcErrorCode(mismatch.Body), mismatchErr)
	}
	checks = append(checks, mismatchCheck)
	return checks
}

func objectField(parent map[string]any, key string) map[string]any {
	value, _ := parent[key].(map[string]any)
	return value
}

func rpcErrorCode(body map[string]any) int {
	value, _ := objectField(body, "error")["code"].(float64)
	return int(value)
}

func allStringsIn(values, allowed []any) bool {
	for _, value := range values {
		name, ok := value.(string)
		if !ok {
			return false
		}
		found := false
		for _, candidate := range allowed {
			if candidate == name {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return len(values) > 0
}
