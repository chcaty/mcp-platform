package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// RunAuthorizationServerMetadata ports the official authorization-server-role
// metadata endpoint check. The caller supplies the issuer URL, including path.
func RunAuthorizationServerMetadata(ctx context.Context, issuer string, client *http.Client) []Check {
	if client == nil {
		client = http.DefaultClient
	}
	base, err := url.Parse(issuer)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return []Check{failure("authorization-server-metadata", "AuthorizationServerMetadata", "Valid AS metadata", "issuer must be an absolute URL")}
	}
	path := strings.TrimSuffix(base.EscapedPath(), "/")
	origin := base.Scheme + "://" + base.Host
	locations := []string{origin + "/.well-known/oauth-authorization-server" + path, origin + "/.well-known/openid-configuration" + path, origin + path + "/.well-known/openid-configuration"}
	var response *http.Response
	for _, location := range locations {
		request, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
		if reqErr != nil {
			continue
		}
		candidate, getErr := client.Do(request)
		if getErr != nil {
			continue
		}
		if candidate.StatusCode == http.StatusOK {
			response = candidate
			break
		}
		_ = candidate.Body.Close()
	}
	if response == nil {
		return []Check{failure("authorization-server-metadata", "AuthorizationServerMetadata", "Valid AS metadata", "all well-known metadata endpoints failed")}
	}
	defer response.Body.Close()
	check := newCheck("authorization-server-metadata", "AuthorizationServerMetadata", "Valid authorization server metadata", nil)
	check.SpecReferences = []SpecReference{{ID: "MCP-Authorization-metadata-discovery", URL: "https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization#authorization-server-metadata-discovery"}}
	if !strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "application/json") {
		check.Status, check.ErrorMessage = "FAILURE", "Content-Type is not application/json"
		return []Check{check}
	}
	var body map[string]any
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil || body == nil {
		check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("metadata body is not a JSON object: %v", err)
		return []Check{check}
	}
	problems := []string{}
	for _, key := range []string{"authorization_endpoint", "token_endpoint"} {
		if value, ok := body[key].(string); !ok || value == "" {
			problems = append(problems, key+" missing")
		}
	}
	responseTypes, _ := body["response_types_supported"].([]any)
	if !anyString(responseTypes, "code") {
		problems = append(problems, "response_types_supported lacks code")
	}
	challengeMethods, _ := body["code_challenge_methods_supported"].([]any)
	if !anyString(challengeMethods, "S256") {
		problems = append(problems, "code_challenge_methods_supported lacks S256")
	}
	if body["issuer"] != issuer {
		problems = append(problems, fmt.Sprintf("issuer %v does not match %s", body["issuer"], issuer))
	}
	if len(problems) > 0 {
		check.Status, check.ErrorMessage = "FAILURE", strings.Join(problems, "; ")
	}
	check.Details = map[string]any{"contentType": response.Header.Get("Content-Type"), "body": body}
	cimd := newCheck("authorization-server-metadata-cimd", "AuthorizationServerMetadataCIMD", "AS advertises Client ID Metadata Documents", nil)
	cimd.SpecReferences = []SpecReference{{ID: "MCP-Client-ID-Metadata-Documents", URL: "https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization#client-id-metadata-documents"}}
	if body["client_id_metadata_document_supported"] != true {
		cimd.Status, cimd.ErrorMessage = "WARNING", "client_id_metadata_document_supported is not true"
	}
	cimd.Source = &CheckSource{IntroducedIn: "2025-11-25"}
	return []Check{check, cimd}
}

func anyString(values []any, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
