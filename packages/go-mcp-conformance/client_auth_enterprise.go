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

func signEnterpriseJWT(key *ecdsa.PrivateKey, header, claims map[string]any) (string, error) {
	encode := func(value map[string]any) string {
		data, _ := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	input := encode(header) + "." + encode(claims)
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

func verifyEnterpriseJWT(assertion string, key *ecdsa.PublicKey, audience, issuer string) (map[string]any, map[string]any, error) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return nil, nil, fmt.Errorf("assertion is not a JWT")
	}
	var header, claims map[string]any
	for i, target := range []*map[string]any{&header, &claims} {
		data, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil || json.Unmarshal(data, target) != nil {
			return nil, nil, fmt.Errorf("malformed JWT segment")
		}
	}
	if header["alg"] != "ES256" {
		return nil, nil, fmt.Errorf("unsupported JWT algorithm")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, nil, fmt.Errorf("malformed signature")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, nil, fmt.Errorf("invalid JWT signature")
	}
	if claims["aud"] != audience && claims["aud"] != audience+"/" {
		return nil, nil, fmt.Errorf("audience mismatch")
	}
	if issuer != "" && claims["iss"] != issuer {
		return nil, nil, fmt.Errorf("issuer mismatch")
	}
	exp, ok := claims["exp"].(float64)
	if !ok || int64(exp) < time.Now().Unix()-30 {
		return nil, nil, fmt.Errorf("JWT expired")
	}
	return header, claims, nil
}

// RunClientEnterpriseAuthorization ports the SEP-990 ID token, ID-JAG and access-token flow.
func RunClientEnterpriseAuthorization(ctx context.Context, process ClientProcess, version string) []Check {
	idpKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return []Check{failure("complete-flow-token-exchange", "CompleteFlowTokenExchange", "Generate IDP key", err.Error())}
	}
	var idp, auth, protected *httptest.Server
	var mu sync.Mutex
	var exchangeCheck, grantCheck *Check
	var grantKey *ecdsa.PrivateKey
	var issuedToken string
	idp = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/.well-known/openid-configuration":
			writeJSON(writer, http.StatusOK, map[string]any{"issuer": idp.URL, "authorization_endpoint": idp.URL + "/authorize", "token_endpoint": idp.URL + "/token", "jwks_uri": idp.URL + "/.well-known/jwks.json", "grant_types_supported": []string{"urn:ietf:params:oauth:grant-type:token-exchange"}})
		case "/token":
			_ = request.ParseForm()
			check := newCheck("complete-flow-token-exchange", "CompleteFlowTokenExchange", "Exchange IDP ID token for ID-JAG", nil)
			form := request.Form
			if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:token-exchange" || form.Get("subject_token_type") != "urn:ietf:params:oauth:token-type:id_token" || form.Get("requested_token_type") != "urn:ietf:params:oauth:token-type:id-jag" || form.Get("audience") == "" || form.Get("resource") == "" {
				check.Status, check.ErrorMessage = "FAILURE", "token exchange parameters are missing or invalid"
			}
			_, idClaims, verifyErr := verifyEnterpriseJWT(form.Get("subject_token"), &idpKey.PublicKey, "conformance-test-idp-client", idp.URL)
			if verifyErr != nil {
				check.Status, check.ErrorMessage = "FAILURE", "ID token invalid: "+verifyErr.Error()
			}
			if check.Status != "SUCCESS" {
				mu.Lock()
				exchangeCheck = &check
				mu.Unlock()
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
				return
			}
			key, keyErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if keyErr != nil {
				writer.WriteHeader(http.StatusInternalServerError)
				return
			}
			claims := map[string]any{"iss": idp.URL, "sub": idClaims["sub"], "aud": form.Get("audience"), "resource": form.Get("resource"), "client_id": "conformance-test-xaa-client", "iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(), "jti": fmt.Sprintf("%d", time.Now().UnixNano())}
			grant, signErr := signEnterpriseJWT(key, map[string]any{"alg": "ES256", "typ": "oauth-id-jag+jwt"}, claims)
			if signErr != nil {
				writer.WriteHeader(http.StatusInternalServerError)
				return
			}
			mu.Lock()
			grantKey = key
			exchangeCheck = &check
			mu.Unlock()
			writeJSON(writer, http.StatusOK, map[string]any{"access_token": grant, "issued_token_type": "urn:ietf:params:oauth:token-type:id-jag", "token_type": "N_A"})
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer idp.Close()
	auth = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/.well-known/oauth-authorization-server":
			writeJSON(writer, http.StatusOK, map[string]any{"issuer": auth.URL, "token_endpoint": auth.URL + "/token", "grant_types_supported": []string{jwtBearerGrant}, "token_endpoint_auth_methods_supported": []string{"client_secret_basic"}, "response_types_supported": []string{"code"}})
		case "/token":
			_ = request.ParseForm()
			check := newCheck("complete-flow-jwt-bearer", "CompleteFlowJwtBearer", "Exchange ID-JAG for MCP access token", nil)
			clientID, secret, basic := request.BasicAuth()
			if !basic || clientID != "conformance-test-xaa-client" || secret != "conformance-test-xaa-secret" || request.Form.Get("grant_type") != jwtBearerGrant {
				check.Status, check.ErrorMessage = "FAILURE", "client authentication or grant type invalid"
			}
			mu.Lock()
			key := grantKey
			mu.Unlock()
			if key == nil {
				check.Status, check.ErrorMessage = "FAILURE", "ID-JAG was not issued by IDP"
			}
			if key != nil {
				header, claims, verifyErr := verifyEnterpriseJWT(request.Form.Get("assertion"), &key.PublicKey, auth.URL, "")
				if verifyErr != nil || header["typ"] != "oauth-id-jag+jwt" || claims["client_id"] != clientID || claims["resource"] != protected.URL+"/mcp" {
					check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("ID-JAG signature, typ or claims invalid: %v", verifyErr)
				}
			}
			mu.Lock()
			grantCheck = &check
			mu.Unlock()
			if check.Status != "SUCCESS" {
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
				return
			}
			mu.Lock()
			issuedToken = fmt.Sprintf("test-token-%d", time.Now().UnixNano())
			token := issuedToken
			mu.Unlock()
			writeJSON(writer, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 3600})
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
		mu.Lock()
		token := issuedToken
		mu.Unlock()
		if token == "" || request.Header.Get("Authorization") != "Bearer "+token {
			writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp"`, protected.URL))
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
			result["protocolVersion"], result["capabilities"], result["serverInfo"] = requested, map[string]any{"tools": map[string]any{}}, map[string]string{"name": "enterprise-fixture", "version": "1.0.0"}
		case "server/discover":
			result["supportedVersions"], result["capabilities"], result["serverInfo"] = []string{version}, map[string]any{"tools": map[string]any{}}, map[string]string{"name": "enterprise-fixture", "version": "1.0.0"}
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
	idToken, signErr := signEnterpriseJWT(idpKey, map[string]any{"alg": "ES256"}, map[string]any{"iss": idp.URL, "sub": "demo-user@example.com", "email": "demo-user@example.com", "aud": "conformance-test-idp-client", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()})
	if signErr != nil {
		return []Check{failure("complete-flow-token-exchange", "CompleteFlowTokenExchange", "Sign IDP ID token", signErr.Error())}
	}
	contextData, _ := json.Marshal(map[string]string{"name": "auth/enterprise-managed-authorization", "client_id": "conformance-test-xaa-client", "client_secret": "conformance-test-xaa-secret", "idp_client_id": "conformance-test-idp-client", "idp_id_token": idToken, "idp_issuer": idp.URL, "idp_token_endpoint": idp.URL + "/token"})
	process.Environment = append(append([]string{}, process.Environment...), "MCP_CONFORMANCE_CONTEXT="+string(contextData))
	driveErr := runClientProcess(ctx, process, "auth/enterprise-managed-authorization", version, protected.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	if exchangeCheck == nil {
		check := failure("complete-flow-token-exchange", "CompleteFlowTokenExchange", "Exchange ID token for ID-JAG", "client did not perform token exchange")
		exchangeCheck = &check
	}
	if grantCheck == nil {
		check := failure("complete-flow-jwt-bearer", "CompleteFlowJwtBearer", "Exchange ID-JAG for access token", "client did not perform JWT bearer grant")
		grantCheck = &check
	}
	if driveErr != nil {
		exchangeCheck.Details = map[string]any{"processError": driveErr.Error()}
	}
	return []Check{*exchangeCheck, *grantCheck}
}
