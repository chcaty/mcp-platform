package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
)

var jsonSchema2020ClientCheckIDs = []string{
	"json-schema-2020-12-client-tool-found",
	"json-schema-2020-12-client-echo-completed",
	"json-schema-2020-12-client-$schema-preserved",
	"json-schema-2020-12-client-$defs-preserved",
	"json-schema-2020-12-client-additionalProperties-preserved",
	"sep-2106-client-composition-keywords-preserved",
	"sep-2106-client-conditional-keywords-preserved",
	"sep-2106-client-anchor-keyword-preserved",
}

func jsonSchema2020Fixture() map[string]any {
	return map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object",
		"$defs":      map[string]any{"address": map[string]any{"$anchor": "addressDef", "type": "object", "properties": map[string]any{"street": map[string]any{"type": "string"}, "city": map[string]any{"type": "string"}}}},
		"properties": map[string]any{"name": map[string]any{"type": "string"}, "address": map[string]any{"$ref": "#/$defs/address"}, "contactMethod": map[string]any{"type": "string", "enum": []string{"phone", "email"}}, "phone": map[string]any{"type": "string"}, "email": map[string]any{"type": "string"}},
		"allOf":      []any{map[string]any{"anyOf": []any{map[string]any{"required": []string{"phone"}}, map[string]any{"required": []string{"email"}}}}},
		"if":         map[string]any{"properties": map[string]any{"contactMethod": map[string]any{"const": "phone"}}, "required": []string{"contactMethod"}},
		"then":       map[string]any{"required": []string{"phone"}}, "else": map[string]any{"required": []string{"email"}}, "additionalProperties": false,
	}
}

// RunClientJSONSchema2020 tests a client's round trip of the official rich schema fixture.
func RunClientJSONSchema2020(ctx context.Context, process ClientProcess, version string) []Check {
	return runClientJSONSchema2020(ctx, version, func(ctx context.Context, endpoint string) error {
		return runClientProcess(ctx, process, "json-schema-2020-12-preservation", version, endpoint)
	})
}

func runClientJSONSchema2020(ctx context.Context, version string, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	listed := false
	var echoed map[string]any
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/mcp" || request.Method != http.MethodPost {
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
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		result := map[string]any{"resultType": "complete"}
		mu.Lock()
		switch rpc.Method {
		case "server/discover":
			result["supportedVersions"] = []string{version}
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]string{"name": "json-schema-fixture", "version": "1.0.0"}
			result["ttlMs"], result["cacheScope"] = 0, "private"
		case "initialize":
			result["protocolVersion"] = version
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]string{"name": "json-schema-fixture", "version": "1.0.0"}
		case "tools/list":
			listed = true
			result["tools"] = []map[string]any{
				{"name": "json_schema_2020_12_tool", "description": "Tool with JSON Schema 2020-12 features", "inputSchema": jsonSchema2020Fixture()},
				{"name": "json_schema_echo", "description": "Echoes an arbitrary JSON Schema object", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"schema": map[string]any{"type": "object"}}, "required": []string{"schema"}}},
			}
			result["ttlMs"], result["cacheScope"] = 0, "private"
		case "tools/call":
			if rpc.Params["name"] == "json_schema_echo" {
				echoed = objectField(objectField(rpc.Params, "arguments"), "schema")
			}
			result["content"] = []map[string]string{{"type": "text", "text": "echoed"}}
		}
		mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	checks := make([]Check, 0, len(jsonSchema2020ClientCheckIDs))
	add := func(id, name, description string, valid bool, message string, skip bool) {
		check := newCheck(id, name, description, nil)
		if !valid {
			check.Status, check.ErrorMessage = "FAILURE", message
			if skip || (version != "2026-07-28" && (id == jsonSchema2020ClientCheckIDs[5] || id == jsonSchema2020ClientCheckIDs[6] || id == jsonSchema2020ClientCheckIDs[7])) {
				check.Status = "SKIPPED"
			}
		}
		if driveErr != nil {
			check.Details = map[string]any{"processError": driveErr.Error()}
		}
		checks = append(checks, check)
	}
	add(jsonSchema2020ClientCheckIDs[0], "JsonSchema2020_12ClientToolFound", "Client listed tools", listed, "client did not call tools/list", false)
	add(jsonSchema2020ClientCheckIDs[1], "JsonSchema2020_12ClientEchoCompleted", "Client echoed inputSchema", echoed != nil, "client did not call json_schema_echo", false)
	skip := echoed == nil
	add(jsonSchema2020ClientCheckIDs[2], "JsonSchema2020_12Client$SchemaPreserved", "$schema preserved", echoed["$schema"] == "https://json-schema.org/draft/2020-12/schema", "$schema missing or changed", skip)
	address := objectField(objectField(echoed, "$defs"), "address")
	add(jsonSchema2020ClientCheckIDs[3], "JsonSchema2020_12Client$DefsPreserved", "$defs.address preserved", len(address) != 0, "$defs.address missing", skip)
	add(jsonSchema2020ClientCheckIDs[4], "JsonSchema2020_12ClientAdditionalPropertiesPreserved", "additionalProperties false preserved", echoed["additionalProperties"] == false, "additionalProperties false missing", skip)
	allOf, _ := echoed["allOf"].([]any)
	composition := false
	for _, item := range allOf {
		if entry, ok := item.(map[string]any); ok {
			_, composition = entry["anyOf"].([]any)
			if composition {
				break
			}
		}
	}
	add(jsonSchema2020ClientCheckIDs[5], "JsonSchema2020_12ClientCompositionKeywordsPreserved", "allOf/anyOf preserved", composition, "composition missing", skip)
	_, hasIf := echoed["if"]
	_, hasThen := echoed["then"]
	_, hasElse := echoed["else"]
	add(jsonSchema2020ClientCheckIDs[6], "JsonSchema2020_12ClientConditionalKeywordsPreserved", "if/then/else preserved", hasIf && hasThen && hasElse, "conditional keywords missing", skip)
	_, hasAnchor := address["$anchor"]
	add(jsonSchema2020ClientCheckIDs[7], "JsonSchema2020_12ClientAnchorKeywordPreserved", "$anchor preserved", hasAnchor, "$anchor missing", skip)
	return checks
}
