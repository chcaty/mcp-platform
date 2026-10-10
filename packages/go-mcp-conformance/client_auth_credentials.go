package mcpconformance

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

func verifyClientAssertion(assertion, audience string, key *ecdsa.PublicKey) error {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return fmt.Errorf("client assertion is not a compact JWT")
	}
	var header, claims map[string]any
	for index, target := range []*map[string]any{&header, &claims} {
		decoded, err := base64.RawURLEncoding.DecodeString(parts[index])
		if err != nil || json.Unmarshal(decoded, target) != nil {
			return fmt.Errorf("client assertion has invalid JWT segment %d", index)
		}
	}
	if header["alg"] != "ES256" || claims["iss"] != "conformance-test-client" || claims["sub"] != "conformance-test-client" {
		return fmt.Errorf("JWT algorithm or client identity does not match")
	}
	if claims["aud"] != audience && claims["aud"] != audience+"/" {
		return fmt.Errorf("JWT audience does not match issuer")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		return fmt.Errorf("JWT signature has invalid encoding")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		return fmt.Errorf("JWT signature does not verify")
	}
	return nil
}

// RunClientCredentials ports the OAuth client_credentials Basic and ES256 JWT fixtures.
func RunClientCredentials(ctx context.Context, process ClientProcess, version, scenario string) []Check {
	jwtMode := scenario == "auth/client-credentials-jwt"
	if !jwtMode && scenario != "auth/client-credentials-basic" {
		return []Check{failure("client-credentials-basic-auth", "ClientCredentialsBasicAuth", "OAuth client credentials", "unknown scenario")}
	}
	key, keyErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if keyErr != nil {
		return []Check{failure("client-credentials-jwt-verified", "ClientCredentialsJwtVerified", "Generate JWT verification key", keyErr.Error())}
	}
	privateDER, keyErr := x509.MarshalPKCS8PrivateKey(key)
	if keyErr != nil {
		return []Check{failure("client-credentials-jwt-verified", "ClientCredentialsJwtVerified", "Export client test key", keyErr.Error())}
	}
	var mu sync.Mutex
	var observed *Check
	var auth, protected *httptest.Server
	auth = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/.well-known/oauth-authorization-server":
			method := "client_secret_basic"
			if jwtMode {
				method = "private_key_jwt"
			}
			result := map[string]any{
				"issuer": auth.URL, "authorization_endpoint": auth.URL + "/authorize", "token_endpoint": auth.URL + "/token",
				"grant_types_supported": []string{"client_credentials"}, "token_endpoint_auth_methods_supported": []string{method}, "response_types_supported": []string{"code"},
			}
			if jwtMode {
				result["token_endpoint_auth_signing_alg_values_supported"] = []string{"ES256"}
			}
			writeJSON(writer, http.StatusOK, result)
		case "/token":
			_ = request.ParseForm()
			id, name := "client-credentials-basic-auth", "ClientCredentialsBasicAuth"
			if jwtMode {
				id, name = "client-credentials-jwt-verified", "ClientCredentialsJwtVerified"
			}
			check := newCheck(id, name, "Client authenticated with client_credentials grant", nil)
			if request.Form.Get("grant_type") != "client_credentials" {
				check.Status, check.ErrorMessage = "FAILURE", "grant_type is not client_credentials"
			} else if jwtMode {
				if request.Form.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" {
					check.Status, check.ErrorMessage = "FAILURE", "client_assertion_type is invalid"
				} else if err := verifyClientAssertion(request.Form.Get("client_assertion"), auth.URL, &key.PublicKey); err != nil {
					check.Status, check.ErrorMessage = "FAILURE", err.Error()
				}
			} else {
				clientID, secret, ok := request.BasicAuth()
				if !ok || clientID != "conformance-test-client" || secret != "conformance-test-secret" {
					check.Status, check.ErrorMessage = "FAILURE", "Basic client credentials are missing or invalid"
				}
			}
			mu.Lock()
			observed = &check
			mu.Unlock()
			if check.Status != "SUCCESS" {
				writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
				return
			}
			writeJSON(writer, http.StatusOK, map[string]any{"access_token": "cc-token", "token_type": "Bearer", "expires_in": 3600})
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer auth.Close()
	protected = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/.well-known/oauth-protected-resource/mcp" {
			writeJSON(writer, http.StatusOK, map[string]any{"resource": protected.URL + "/mcp", "authorization_servers": []string{auth.URL}})
			return
		}
		if request.URL.Path != "/mcp" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		if request.Header.Get("Authorization") != "Bearer cc-token" {
			writer.Header().Set("WWW-Authenticate", fmt.Sprintf("Bearer resource_metadata=%q", protected.URL+"/.well-known/oauth-protected-resource/mcp"))
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		if serveAuthFixturePreamble(writer, request, version, rpc.ID, rpc.Method, rpc.Params) {
			return
		}
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "initialize":
			requested, _ := rpc.Params["protocolVersion"].(string)
			if requested != "2026-07-28" {
				requested = "2025-11-25"
			}
			result["protocolVersion"] = requested
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]string{"name": "credentials-fixture", "version": "1.0.0"}
		case "server/discover":
			result["supportedVersions"] = []string{version}
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]string{"name": "credentials-fixture", "version": "1.0.0"}
		case "tools/list":
			result["tools"] = []map[string]any{{"name": "test-tool", "inputSchema": map[string]any{"type": "object"}}}
		case "tools/call":
			result["content"] = []map[string]string{{"type": "text", "text": "test"}}
		}
		if version == "draft" || version >= "2026-07-28" {
			result = withRequiredFixtureResultFields(rpc.Method, result)
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer protected.Close()
	contextData := map[string]any{"name": scenario, "client_id": "conformance-test-client"}
	if jwtMode {
		contextData["private_key_pem"] = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}))
		contextData["signing_algorithm"] = "ES256"
	} else {
		contextData["client_secret"] = "conformance-test-secret"
	}
	encoded, _ := json.Marshal(contextData)
	process.Environment = append(append([]string{}, process.Environment...), "MCP_CONFORMANCE_CONTEXT="+string(encoded))
	driveErr := runClientProcess(ctx, process, scenario, version, protected.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	if observed == nil {
		id, name := "client-credentials-basic-auth", "ClientCredentialsBasicAuth"
		if jwtMode {
			id, name = "client-credentials-jwt-verified", "ClientCredentialsJwtVerified"
		}
		check := failure(id, name, "Client makes client_credentials token request", "client did not make a token request")
		observed = &check
	}
	if driveErr != nil {
		observed.Details = map[string]any{"processError": driveErr.Error()}
	}
	return []Check{*observed}
}
