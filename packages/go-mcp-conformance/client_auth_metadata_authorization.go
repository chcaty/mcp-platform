package mcpconformance

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (f *authMetadataFixture) serveAuthorization(writer http.ResponseWriter, request *http.Request) {
	issuer := f.auth.URL + f.config.routePrefix
	endpointPrefix := f.config.routePrefix
	if f.config.metadataMismatch {
		issuer = "https://attacker.example.com"
		endpointPrefix = "/mismatched-as"
	}
	switch {
	case request.Method == http.MethodGet && request.URL.Path == f.config.metadataPath:
		f.add(newCheck("authorization-server-metadata", "AuthorizationServerMetadata", "Client requested authorization server metadata", nil))
		writeJSON(writer, http.StatusOK, authorizationServerMetadata(f.config, f.auth.URL, issuer, endpointPrefix))
	case request.Method == http.MethodGet && request.URL.Path == "/.well-known/oauth-authorization-server" && f.config.routePrefix != "":
		check := newCheck("authorization-server-metadata-wrong-path", "AuthorizationServerMetadataWrongPath", "Client requested AS metadata at root instead of issuer path", nil)
		check.Status = "FAILURE"
		f.add(check)
		writer.WriteHeader(http.StatusNotFound)
	case request.Method == http.MethodPost && request.URL.Path == issuerPath(endpointPrefix, "/register"):
		if f.config.preRegistered {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(request.Body).Decode(&body)
		if f.config.offlineAccess == "supported" {
			grantTypes, _ := body["grant_types"].([]any)
			hasRefresh := false
			for _, item := range grantTypes {
				if item == "refresh_token" {
					hasRefresh = true
				}
			}
			check := newCheck("sep-2207-client-metadata-grant-types", "ClientMetadataGrantTypes", "Client metadata includes refresh_token", nil)
			if !hasRefresh {
				check.Status, check.ErrorMessage = "WARNING", "registration omitted refresh_token grant"
			}
			check.Details = map[string]any{"registrationMethod": "DCR", "grantTypes": grantTypes}
			f.add(check)
			f.mu.Lock()
			f.grantTypesChecked = true
			f.mu.Unlock()
		}
		f.add(newCheck("client-registration", "ClientRegistration", "Client registered with authorization server", nil))
		if f.version >= "2026-07-28" {
			appType, _ := body["application_type"].(string)
			check := newCheck("sep-837-application-type-present", "DCRApplicationType", "Client specifies native or web application_type", nil)
			if appType != "native" && appType != "web" {
				check.Status, check.ErrorMessage = "FAILURE", "application_type must be native or web"
			}
			f.add(check)
		}
		registration := map[string]any{"client_id": "test-client-id", "client_name": "test-client", "redirect_uris": body["redirect_uris"]}
		if f.config.tokenAuthMethod != "none" {
			registration["client_secret"] = "test-client-secret"
		}
		if f.config.tokenAuthMethod != "" {
			registration["token_endpoint_auth_method"] = f.config.tokenAuthMethod
		}
		writeJSON(writer, http.StatusCreated, registration)
	case request.Method == http.MethodGet && request.URL.Path == issuerPath(endpointPrefix, "/authorize"):
		f.add(newCheck("authorization-request", "AuthorizationRequest", "Client made authorization request", nil))
		query := request.URL.Query()
		f.mu.Lock()
		f.authorizationResource = query.Get("resource")
		f.codeChallenge = query.Get("code_challenge")
		challenge := f.codeChallenge
		f.authAttempts++
		attempt := f.authAttempts
		f.lastAuthScopes = strings.Fields(query.Get("scope"))
		f.mu.Unlock()
		if f.config.stepUp {
			id, wanted := "scope-step-up-initial", "mcp:basic"
			if attempt > 1 {
				id, wanted = "scope-step-up-escalation", "mcp:write"
			}
			if attempt <= 2 {
				check := newCheck(id, "ClientScopeStepUp", "Client requests challenged scope", nil)
				if !stringSliceContains(strings.Fields(query.Get("scope")), wanted) {
					check.Status, check.ErrorMessage = "WARNING", "client omitted "+wanted
				}
				f.add(check)
			}
			if attempt == 2 && f.version >= "2026-07-28" {
				check := newCheck("sep-2350-scope-union-on-reauth", "ClientScopeUnion", "Client retains previously granted scope", nil)
				if !stringSliceContains(strings.Fields(query.Get("scope")), "mcp:basic") {
					check.Status, check.ErrorMessage = "WARNING", "client dropped previously granted mcp:basic"
				}
				f.add(check)
			}
		}
		if f.config.retryLimit {
			check := newCheck("scope-retry-auth-attempt", "AuthorizationAttempt", "Client made authorization request", nil)
			check.Status = "INFO"
			check.Details = map[string]any{"attemptNumber": attempt, "requestedScope": query.Get("scope")}
			f.add(check)
		}
		if f.config.offlineAccess != "" {
			requested := stringSliceContains(strings.Fields(query.Get("scope")), "offline_access")
			id := "sep-2207-offline-access-requested"
			check := newCheck(id, "ClientOfflineAccess", "Client handles offline_access scope", nil)
			if f.config.offlineAccess == "supported" {
				if !requested {
					check.Status, check.ErrorMessage = "INFO", "client chose not to request optional offline_access"
				}
			} else {
				check.ID = "sep-2207-offline-access-not-requested"
				if requested {
					check.Status, check.ErrorMessage = "FAILURE", "client requested unsupported offline_access"
				}
			}
			check.Details = map[string]any{"requestedScope": query.Get("scope")}
			f.add(check)
		}
		challengeCheck := newCheck("pkce-code-challenge-sent", "PKCECodeChallenge", "Client sends PKCE challenge", nil)
		if challenge == "" {
			challengeCheck.Status, challengeCheck.ErrorMessage = "FAILURE", "missing code_challenge"
		}
		f.add(challengeCheck)
		methodCheck := newCheck("pkce-s256-method-used", "PKCES256Method", "Client uses PKCE S256", nil)
		if query.Get("code_challenge_method") != "S256" {
			methodCheck.Status, methodCheck.ErrorMessage = "FAILURE", "code_challenge_method is not S256"
		}
		f.add(methodCheck)
		if f.config.cimd {
			check := newCheck("cimd-client-id-used", "ClientIDMetadataDocumentUsage", "Client uses metadata URL as client_id", nil)
			check.Details = map[string]any{"expectedClientId": "https://conformance-test.local/client-metadata.json", "actualClientId": query.Get("client_id")}
			if query.Get("client_id") != "https://conformance-test.local/client-metadata.json" {
				check.Status, check.ErrorMessage = "WARNING", "client did not use URL-based client_id"
			}
			f.add(check)
		}
		if f.config.scopeMode != "" {
			check := newCheck(scopeCheckID(f.config.scopeMode), "ClientScopeSelection", "Client selects scope from advertised source", nil)
			scopes := strings.Fields(query.Get("scope"))
			switch f.config.scopeMode {
			case "www":
				if !stringSliceContains(scopes, "mcp:basic") {
					check.Status, check.ErrorMessage = "WARNING", "client omitted WWW-Authenticate scope"
				}
			case "prm":
				for _, expected := range []string{"mcp:basic", "mcp:read", "mcp:write"} {
					if !stringSliceContains(scopes, expected) {
						check.Status, check.ErrorMessage = "WARNING", "client did not request all PRM scopes"
						break
					}
				}
			case "omit":
				if strings.TrimSpace(query.Get("scope")) != "" {
					check.Status, check.ErrorMessage = "WARNING", "client sent scope when no scope was advertised"
				}
			}
			check.Details = map[string]any{"requestedScope": query.Get("scope")}
			f.add(check)
		}
		redirect, err := url.Parse(query.Get("redirect_uri"))
		if err != nil || redirect.Scheme == "" {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		params := redirect.Query()
		params.Set("code", "test-auth-code")
		if state := query.Get("state"); state != "" {
			params.Set("state", state)
		}
		switch f.config.issMode {
		case "not-advertised", "supported-missing":
			// Deliberately omit iss in these official fixtures.
		case "wrong-issuer", "unexpected":
			params.Set("iss", "https://evil.example.com")
		case "normalized":
			params.Set("iss", issuer+"/")
		default:
			params.Set("iss", issuer)
		}
		redirect.RawQuery = params.Encode()
		http.Redirect(writer, request, redirect.String(), http.StatusFound)
	case request.Method == http.MethodPost && request.URL.Path == issuerPath(endpointPrefix, "/token"):
		_ = request.ParseForm()
		f.add(newCheck("token-request", "TokenRequest", "Client requested access token", nil))
		var dpopThumbprint string
		if f.config.dpopMode != "" && request.Form.Get("grant_type") == "authorization_code" {
			f.mu.Lock()
			f.dpopTokenObserved = true
			f.mu.Unlock()
			proof, proofErr := validateDPoPProof(request.Header.Get("DPoP"), http.MethodPost, f.auth.URL+issuerPath(endpointPrefix, "/token"), "")
			if proofErr != nil {
				f.mu.Lock()
				f.dpopProofError = proofErr.Error()
				f.mu.Unlock()
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_dpop_proof"})
				return
			}
			dpopThumbprint = proof.Thumbprint
			if f.config.dpopMode == "nonce" && proof.Nonce != "conformance-as-dpop-nonce" {
				f.mu.Lock()
				f.dpopASChallenge = true
				f.mu.Unlock()
				writer.Header().Set("DPoP-Nonce", "conformance-as-dpop-nonce")
				writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "use_dpop_nonce"})
				return
			}
			f.mu.Lock()
			f.dpopTokenValid = true
			if f.config.dpopMode == "nonce" {
				f.dpopASHonored = true
			}
			f.mu.Unlock()
		}
		if f.config.preRegistered {
			encoded := strings.TrimPrefix(request.Header.Get("Authorization"), "Basic ")
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			check := newCheck("pre-registration-auth", "PreRegistrationAuthentication", "Client uses pre-registered Basic credentials", nil)
			if err != nil || string(decoded) != "pre-registered-client:pre-registered-secret" {
				check.Status, check.ErrorMessage = "FAILURE", "missing or incorrect pre-registered Basic credentials"
				f.add(check)
				writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
				return
			}
			f.add(check)
		}
		if f.config.tokenAuthMethod != "" {
			actual := "none"
			if strings.HasPrefix(request.Header.Get("Authorization"), "Basic ") {
				actual = "client_secret_basic"
			} else if request.Form.Get("client_secret") != "" {
				actual = "client_secret_post"
			}
			check := newCheck("token-endpoint-auth-method", "TokenEndpointAuthMethod", "Client uses the advertised token endpoint auth method", nil)
			check.Details = map[string]any{"expectedAuthMethod": f.config.tokenAuthMethod, "actualAuthMethod": actual}
			if actual != f.config.tokenAuthMethod {
				check.Status, check.ErrorMessage = "FAILURE", "client used "+actual+" instead of "+f.config.tokenAuthMethod
			}
			if actual == "client_secret_basic" {
				encoded := strings.TrimPrefix(request.Header.Get("Authorization"), "Basic ")
				decoded, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil || !strings.Contains(string(decoded), ":") {
					check.Status, check.ErrorMessage = "FAILURE", "Basic auth credentials are malformed"
				}
			}
			f.add(check)
		}
		f.mu.Lock()
		f.tokenResource = request.Form.Get("resource")
		challenge := f.codeChallenge
		f.mu.Unlock()
		if request.Form.Get("grant_type") == "authorization_code" {
			verifier := request.Form.Get("code_verifier")
			verifierCheck := newCheck("pkce-code-verifier-sent", "PKCECodeVerifier", "Client sends code_verifier", nil)
			if verifier == "" {
				verifierCheck.Status, verifierCheck.ErrorMessage = "FAILURE", "missing code_verifier"
			}
			f.add(verifierCheck)
			sum := sha256.Sum256([]byte(verifier))
			actual := base64.RawURLEncoding.EncodeToString(sum[:])
			matchCheck := newCheck("pkce-verifier-matches-challenge", "PKCEVerifierMatchesChallenge", "Verifier matches S256 challenge", nil)
			if verifier == "" || challenge == "" || actual != challenge {
				matchCheck.Status, matchCheck.ErrorMessage = "FAILURE", "verifier does not match challenge"
			}
			f.add(matchCheck)
		}
		token := "test-token"
		if f.config.stepUp || f.config.retryLimit {
			f.mu.Lock()
			f.tokenSerial++
			token = fmt.Sprintf("test-token-%d", f.tokenSerial)
			f.tokenScopes[token] = append([]string{}, f.lastAuthScopes...)
			f.mu.Unlock()
		}
		if f.config.dpopMode != "" {
			token = mintDPoPBoundToken(dpopThumbprint)
			f.mu.Lock()
			f.boundToken = token
			f.mu.Unlock()
			writeJSON(writer, http.StatusOK, map[string]any{"access_token": token, "token_type": "DPoP", "expires_in": 3600})
		} else {
			writeJSON(writer, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 3600})
		}
	default:
		writer.WriteHeader(http.StatusNotFound)
	}
}
