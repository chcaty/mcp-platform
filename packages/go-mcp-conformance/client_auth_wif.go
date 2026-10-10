package mcpconformance

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

const jwtBearerGrant = "urn:ietf:params:oauth:grant-type:jwt-bearer"

func signWorkloadJWT(key *ecdsa.PrivateKey, audience string, expiration time.Time) (string, error) {
	segment := func(value map[string]any) string {
		data, _ := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	input := segment(map[string]any{"alg": "ES256"}) + "." + segment(map[string]any{
		"iss": "https://idp.conformance-test.local", "sub": "conformance-workload", "aud": audience,
		"iat": time.Now().Unix(), "exp": expiration.Unix(), "jti": fmt.Sprintf("%d", time.Now().UnixNano()),
	})
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func verifyWorkloadJWT(assertion, audience string, key *ecdsa.PublicKey) (string, error) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return "wif-assertion-malformed", fmt.Errorf("assertion is not a JWT")
	}
	var header, claims map[string]any
	for index, target := range []*map[string]any{&header, &claims} {
		data, err := base64.RawURLEncoding.DecodeString(parts[index])
		if err != nil || json.Unmarshal(data, target) != nil {
			return "wif-assertion-malformed", fmt.Errorf("JWT segment %d invalid", index)
		}
	}
	if header["alg"] != "ES256" {
		return "wif-assertion-malformed", fmt.Errorf("JWT algorithm is not ES256")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		return "wif-assertion-malformed", fmt.Errorf("invalid signature encoding")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		return "wif-assertion-malformed", fmt.Errorf("signature did not verify")
	}
	if claims["aud"] != audience && claims["aud"] != audience+"/" {
		return "wif-assertion-audience", fmt.Errorf("audience mismatch")
	}
	exp, ok := claims["exp"].(float64)
	if !ok || int64(exp) <= time.Now().Unix()-5 {
		return "wif-assertion-expired", fmt.Errorf("assertion expired")
	}
	return "wif-assertion-verified", nil
}

// RunClientWIF ports the RFC 7523 JWT-bearer workload identity fixture.
func RunClientWIF(ctx context.Context, process ClientProcess, version string) []Check {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return []Check{failure("wif-assertion-verified", "WifAssertionVerified", "Generate workload key", err.Error())}
	}
	var auth, protected *httptest.Server
	var mu sync.Mutex
	checks := []Check{}
	tokenRequests, failedOnce := 0, false
	add := func(id, name, description, status, message string) {
		check := newCheck(id, name, description, nil)
		check.Status, check.ErrorMessage = status, message
		checks = append(checks, check)
	}
	auth = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/.well-known/oauth-authorization-server":
			writeJSON(writer, http.StatusOK, map[string]any{"issuer": auth.URL, "authorization_endpoint": auth.URL + "/authorize", "token_endpoint": auth.URL + "/token", "response_types_supported": []string{"code"}, "grant_types_supported": []string{jwtBearerGrant}, "token_endpoint_auth_methods_supported": []string{"none"}})
		case "/token":
			_ = request.ParseForm()
			grant := request.Form.Get("grant_type")
			mu.Lock()
			defer mu.Unlock()
			if tokenRequests > 0 && failedOnce {
				if grant != jwtBearerGrant {
					add("wif-grant-fallback", "WifGrantFallback", "Client switched grants after failure", "WARNING", "grant fallback after JWT-bearer failure")
				} else {
					add("wif-no-retry", "WifNoRetry", "Client retried after failure", "WARNING", "retry after JWT-bearer failure")
				}
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
				return
			}
			tokenRequests++
			if grant != jwtBearerGrant {
				failedOnce = true
				add("wif-grant-type", "WifGrantType", "Use JWT-bearer grant", "FAILURE", "wrong grant_type")
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
				return
			}
			assertion := request.Form.Get("assertion")
			if assertion == "" {
				failedOnce = true
				add("wif-assertion-missing", "WifAssertionMissing", "Send assertion parameter", "FAILURE", "assertion missing")
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
				return
			}
			id, verifyErr := verifyWorkloadJWT(assertion, auth.URL, &key.PublicKey)
			if verifyErr != nil {
				failedOnce = true
				add(id, "WifAssertionInvalid", "Verify signed workload assertion", "FAILURE", verifyErr.Error())
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
				return
			}
			add("wif-assertion-verified", "WifAssertionVerified", "Signed workload assertion verified", "SUCCESS", "")
			scope := request.Form.Get("scope")
			if strings.Contains(scope, "wif.trigger-unauthorized") {
				failedOnce = true
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "unauthorized_client"})
				return
			}
			if strings.Contains(scope, "wif.rejected") {
				failedOnce = true
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_scope"})
				return
			}
			writeJSON(writer, http.StatusOK, map[string]any{"access_token": "wif-token", "token_type": "Bearer", "expires_in": 3600})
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
		if request.Header.Get("Authorization") != "Bearer wif-token" {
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
			result["protocolVersion"], result["capabilities"], result["serverInfo"] = requested, map[string]any{"tools": map[string]any{}}, map[string]string{"name": "wif-fixture", "version": "1.0.0"}
		case "server/discover":
			result["supportedVersions"], result["capabilities"], result["serverInfo"] = []string{version}, map[string]any{"tools": map[string]any{}}, map[string]string{"name": "wif-fixture", "version": "1.0.0"}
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
	valid, err := signWorkloadJWT(key, auth.URL, time.Now().Add(5*time.Minute))
	if err != nil {
		return []Check{failure("wif-assertion-verified", "WifAssertionVerified", "Sign workload JWT", err.Error())}
	}
	wrong, err := signWorkloadJWT(key, "https://wrong.example", time.Now().Add(5*time.Minute))
	if err != nil {
		return []Check{failure("wif-assertion-verified", "WifAssertionVerified", "Sign workload JWT", err.Error())}
	}
	expired, err := signWorkloadJWT(key, auth.URL, time.Now().Add(-time.Minute))
	if err != nil {
		return []Check{failure("wif-assertion-verified", "WifAssertionVerified", "Sign workload JWT", err.Error())}
	}
	contextData, _ := json.Marshal(map[string]string{"name": "auth/wif-jwt-bearer", "client_id": "conformance-wif-workload", "valid_jwt": valid, "wrong_audience_jwt": wrong, "expired_jwt": expired})
	process.Environment = append(append([]string{}, process.Environment...), "MCP_CONFORMANCE_CONTEXT="+string(contextData))
	driveErr := runClientProcess(ctx, process, "auth/wif-jwt-bearer", version, protected.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	if tokenRequests == 0 {
		add("wif-assertion-verified", "WifAssertionVerified", "Client made JWT-bearer token request", "FAILURE", "client did not request token")
	}
	if driveErr != nil && len(checks) > 0 {
		checks[0].Details = map[string]any{"processError": driveErr.Error()}
	}
	return checks
}
