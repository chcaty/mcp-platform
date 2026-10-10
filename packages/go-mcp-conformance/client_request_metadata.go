package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
)

var metadataCheckIDs = []string{
	"sep-2575-http-client-sends-version-header",
	"sep-2575-client-populates-meta",
	"sep-2575-client-sends-client-info",
	"sep-2575-http-version-header-matches-meta",
	"sep-2575-client-declares-roots-capability",
	"sep-2575-client-declares-sampling-capability",
	"sep-2575-client-declares-elicitation-capability",
	"sep-2575-client-retry-supported-version",
}

// RunClientRequestMetadata ports the eight SEP-2575 client checks. The fixture
// rejects the first POST with -32022 and observes whether the client retries.
func RunClientRequestMetadata(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("sep-2575-client-populates-meta", "ClientPopulatesMeta", "Client sends required request metadata", "client executable is required")}
	}
	return runClientRequestMetadata(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "request-metadata", "2026-07-28", url)
	})
}

func runClientRequestMetadata(ctx context.Context, drive func(context.Context, string) error) []Check {
	const version = "2026-07-28"
	var mu sync.Mutex
	checks := map[string]Check{}
	requestsObserved := 0
	rejectedFirst := false
	severity := map[string]int{"SKIPPED": 0, "INFO": 1, "SUCCESS": 1, "WARNING": 2, "FAILURE": 3}
	add := func(check Check) {
		if old, ok := checks[check.ID]; !ok || severity[check.Status] >= severity[old.Status] {
			checks[check.ID] = check
		}
	}
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			writer.Header().Set("Allow", "POST")
			writer.WriteHeader(http.StatusMethodNotAllowed)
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
		mu.Lock()
		defer mu.Unlock()
		requestsObserved++
		meta := objectField(rpc.Params, "_meta")
		headerVersion := request.Header.Get("Mcp-Protocol-Version")
		metaVersion, _ := meta["io.modelcontextprotocol/protocolVersion"].(string)
		capabilities := objectField(meta, "io.modelcontextprotocol/clientCapabilities")
		record := func(id, name, description, status string, details map[string]any) {
			check := newCheck(id, name, description, nil)
			check.Status, check.Details = status, details
			add(check)
		}
		headerStatus := "SUCCESS"
		if headerVersion == "" {
			headerStatus = "FAILURE"
		}
		record(metadataCheckIDs[0], "ClientSendsVersionHeader", "Client sends MCP-Protocol-Version header on every POST", headerStatus, map[string]any{"method": rpc.Method, "headerVersion": headerVersion})
		metaStatus := "SUCCESS"
		if metaVersion == "" || meta["io.modelcontextprotocol/clientCapabilities"] == nil {
			metaStatus = "FAILURE"
		}
		record(metadataCheckIDs[1], "ClientPopulatesMeta", "Client populates required _meta fields on every request", metaStatus, map[string]any{"method": rpc.Method, "meta": meta})
		infoStatus := "SUCCESS"
		if meta["io.modelcontextprotocol/clientInfo"] == nil {
			infoStatus = "WARNING"
		}
		record(metadataCheckIDs[2], "ClientSendsClientInfo", "Client SHOULD include clientInfo in every request", infoStatus, map[string]any{"method": rpc.Method, "meta": meta})
		matchStatus := "SKIPPED"
		if headerVersion != "" && metaVersion != "" {
			matchStatus = "SUCCESS"
			if headerVersion != metaVersion {
				matchStatus = "FAILURE"
			}
		}
		record(metadataCheckIDs[3], "ClientVersionHeaderMatchesMeta", "MCP-Protocol-Version header matches _meta.protocolVersion", matchStatus, map[string]any{"headerVersion": headerVersion, "metaVersion": metaVersion})
		for index, capability := range []string{"roots", "sampling", "elicitation"} {
			status := "SKIPPED"
			if value, present := capabilities[capability]; present {
				status = "SUCCESS"
				if _, ok := value.(map[string]any); !ok {
					status = "FAILURE"
				}
			}
			record(metadataCheckIDs[4+index], "ClientDeclares"+capability+"Capability", "Client declares valid "+capability+" capability if present", status, map[string]any{"capabilityValue": capabilities[capability]})
		}
		writer.Header().Set("Content-Type", "application/json")
		if !rejectedFirst {
			rejectedFirst = true
			record(metadataCheckIDs[7], "ClientRetrySupportedVersion", "Client retries with a supported version when first choice is rejected", "WARNING", map[string]any{"headerVersion": headerVersion})
			writer.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{"code": -32022, "message": "Unsupported protocol version", "data": map[string]any{"supported": []string{version}, "requested": headerVersion}}})
			return
		}
		retryStatus := "WARNING"
		if headerVersion == version && metaVersion == version {
			retryStatus = "SUCCESS"
		}
		retryCheck := newCheck(metadataCheckIDs[7], "ClientRetrySupportedVersion", "Client retries with a supported version when first choice is rejected", nil)
		retryCheck.Status = retryStatus
		retryCheck.Details = map[string]any{"headerVersion": headerVersion, "retryHeaderVersion": headerVersion, "retryMetaVersion": metaVersion}
		checks[metadataCheckIDs[7]] = retryCheck
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "server/discover":
			result["supportedVersions"] = []string{version}
			result["capabilities"] = map[string]any{}
			result["serverInfo"] = map[string]string{"name": "test", "version": "1.0"}
		case "tools/list":
			result["tools"] = []any{}
			result["ttlMs"] = 0
			result["cacheScope"] = "private"
		case "tools/call":
			result["content"] = []any{}
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL)
	mu.Lock()
	defer mu.Unlock()
	result := make([]Check, 0, len(metadataCheckIDs))
	for _, id := range metadataCheckIDs {
		if check, ok := checks[id]; ok {
			result = append(result, check)
			continue
		}
		check := newCheck(id, "NotObserved", "Declared check was never emitted", nil)
		check.Status = "FAILURE"
		check.ErrorMessage = "No request exercised this check"
		if requestsObserved == 0 {
			check.ErrorMessage = "Client never sent a request to the scenario server"
		}
		check.Details = map[string]any{"observed": false, "requestsObserved": requestsObserved}
		result = append(result, check)
	}
	if driveErr != nil && len(result) > 0 {
		result[0].Details["processError"] = fmt.Sprint(driveErr)
	}
	return result
}
