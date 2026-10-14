package mcpconformance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

func (f *authMetadataFixture) serveProtected(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodGet && request.URL.Path == f.config.prmPath {
		f.add(newCheck("prm-pathbased-requested", "PRMPathBasedRequested", "Client requested protected resource metadata", nil))
		prm, resource := protectedResourceMetadata(f.config, f.protected.URL, f.auth.URL)
		f.mu.Lock()
		f.prmResource = resource
		f.mu.Unlock()
		writeJSON(writer, http.StatusOK, prm)
		return
	}
	if request.Method == http.MethodGet && request.URL.Path == "/.well-known/oauth-protected-resource" && f.config.trapRoot {
		check := newCheck("prm-priority-order", "PRMPriorityOrder", "Client requested root PRM before path-based PRM", nil)
		check.Status = "FAILURE"
		f.add(check)
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	if request.Method != http.MethodPost || request.URL.Path != "/mcp" {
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
	lifecycleExempt := f.version < "2026-07-28" && f.version != "draft" && (f.config.stepUp || f.config.retryLimit) && (rpc.Method == "initialize" || strings.HasPrefix(rpc.Method, "notifications/"))
	if f.config.dpopMode != "" {
		authorization := request.Header.Get("Authorization")
		if authorization == "" {
			writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`DPoP resource_metadata="%s%s"`, f.protected.URL, f.config.prmPath))
			writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		f.mu.Lock()
		f.dpopRSAuthenticated = true
		expectedToken := f.boundToken
		f.mu.Unlock()
		if !strings.HasPrefix(authorization, "DPoP ") {
			f.mu.Lock()
			f.dpopNonDPoPScheme = true
			f.mu.Unlock()
		}
		presented := strings.TrimPrefix(strings.TrimPrefix(authorization, "DPoP "), "Bearer ")
		proof, proofErr := validateDPoPProof(request.Header.Get("DPoP"), http.MethodPost, f.protected.URL+"/mcp", presented)
		if proofErr != nil || presented != expectedToken {
			f.mu.Lock()
			if proofErr != nil {
				f.dpopProofError = proofErr.Error()
			} else {
				f.dpopProofError = "access token mismatch"
			}
			f.mu.Unlock()
		} else {
			f.mu.Lock()
			if f.dpopJTIs[proof.JTI] {
				f.dpopReplay = true
			}
			f.dpopJTIs[proof.JTI] = true
			f.mu.Unlock()
			if f.config.dpopMode == "nonce" && proof.Nonce != "conformance-rs-dpop-nonce" {
				f.mu.Lock()
				f.dpopRSChallenge = true
				f.mu.Unlock()
				writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`DPoP error="use_dpop_nonce", resource_metadata="%s%s"`, f.protected.URL, f.config.prmPath))
				writer.Header().Set("DPoP-Nonce", "conformance-rs-dpop-nonce")
				writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "use_dpop_nonce"})
				return
			}
			if f.config.dpopMode == "nonce" {
				f.mu.Lock()
				f.dpopRSHonored = true
				f.mu.Unlock()
			}
		}
	} else if !lifecycleExempt && !(f.config.stepUp || f.config.retryLimit) && request.Header.Get("Authorization") != "Bearer test-token" {
		challenge := "Bearer"
		if f.config.inChallenge {
			challenge += fmt.Sprintf(` resource_metadata="%s%s"`, f.protected.URL, f.config.prmPath)
		}
		if f.config.scopeMode == "www" {
			challenge += `, scope="mcp:basic"`
		}
		writer.Header().Set("WWW-Authenticate", challenge)
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !lifecycleExempt && (f.config.stepUp || f.config.retryLimit) {
		token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
		f.mu.Lock()
		scopes, valid := f.tokenScopes[token]
		if valid {
			f.authenticatedRequests++
		}
		count := f.authenticatedRequests
		f.mu.Unlock()
		if !valid {
			wanted := "mcp:basic"
			if f.config.retryLimit {
				wanted = "mcp:admin"
			}
			writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer scope="%s", resource_metadata="%s%s"`, wanted, f.protected.URL, f.config.prmPath))
			writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
			return
		}
		if f.config.retryLimit {
			if count > 3 {
				writeJSON(writer, http.StatusGone, map[string]any{"error": "test_complete"})
				return
			}
			writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_scope", scope="mcp:admin", resource_metadata="%s%s"`, f.protected.URL, f.config.prmPath))
			writeJSON(writer, http.StatusForbidden, map[string]any{"error": "insufficient_scope"})
			return
		}
		wanted := "mcp:basic"
		if rpc.Method == "tools/call" {
			wanted = "mcp:write"
		}
		if !stringSliceContains(scopes, wanted) {
			writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer scope="mcp:write", resource_metadata="%s%s", error="insufficient_scope"`, f.protected.URL, f.config.prmPath))
			writeJSON(writer, http.StatusForbidden, map[string]any{"error": "insufficient_scope"})
			return
		}
	}
	if serveAuthFixturePreamble(writer, request, f.version, rpc.ID, rpc.Method, rpc.Params) {
		return
	}
	if rpc.ID == nil {
		writer.WriteHeader(http.StatusAccepted)
		return
	}
	result := map[string]any{"resultType": "complete"}
	switch rpc.Method {
	case "initialize":
		result["protocolVersion"] = f.version
		result["serverInfo"] = map[string]string{"name": "auth-prm-pathbased-server", "version": "1.0.0"}
		result["capabilities"] = map[string]any{"tools": map[string]any{}}
	case "server/discover":
		result["supportedVersions"] = []string{f.version}
		result["capabilities"] = map[string]any{"tools": map[string]any{}}
		result["serverInfo"] = map[string]string{"name": "auth-prm-pathbased-server", "version": "1.0.0"}
		result["ttlMs"], result["cacheScope"] = 0, "private"
	case "tools/list":
		result["tools"] = []map[string]any{{"name": "test-tool", "inputSchema": map[string]any{"type": "object"}}}
		result["ttlMs"], result["cacheScope"] = 0, "private"
	case "tools/call":
		result["content"] = []map[string]string{{"type": "text", "text": "test"}}
	}
	writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
}
