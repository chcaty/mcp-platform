package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAuthorizationServerRoleScenarios(t *testing.T) {
	var base string
	nonceRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}, "dpop_signing_alg_values_supported": []string{"ES256"}, "token_endpoint_auth_methods_supported": []string{"none"}})
		case "/authorize":
			redirect, err := url.Parse(r.URL.Query().Get("redirect_uri"))
			if err != nil {
				t.Errorf("redirect URI: %v", err)
				w.WriteHeader(400)
				return
			}
			query := redirect.Query()
			query.Set("code", "fixture-code")
			query.Set("state", r.URL.Query().Get("state"))
			query.Set("iss", base)
			redirect.RawQuery = query.Encode()
			http.Redirect(w, r, redirect.String(), http.StatusFound)
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Errorf("token form: %v", err)
			}
			if r.Form.Get("code") != "fixture-code" || r.Form.Get("code_verifier") == "" {
				t.Errorf("invalid code exchange: %v", r.Form)
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if proof := r.Header.Get("DPoP"); proof != "" {
				parsed, err := validateDPoPProof(proof, "POST", base+"/token", "")
				if err != nil {
					t.Errorf("proof: %v", err)
					w.WriteHeader(400)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_dpop_proof"})
					return
				}
				if parsed.Nonce == "" {
					nonceRequests++
					w.Header().Set("DPoP-Nonce", "test-nonce")
					w.WriteHeader(400)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "use_dpop_nonce"})
					return
				}
				if parsed.Nonce != "test-nonce" {
					t.Errorf("nonce = %q", parsed.Nonce)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": mintDPoPBoundToken(parsed.Thumbprint), "token_type": "DPoP"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "opaque-bearer-token", "token_type": "Bearer"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base = server.URL
	options := AuthorizationServerOptions{Issuer: base, ClientID: "fixture-client"}
	for _, check := range RunAuthorizationCodeGrant(context.Background(), options, nil) {
		if check.Status != "SUCCESS" {
			t.Errorf("authorization code: %+v", check)
		}
	}
	checks := RunAuthorizationServerDPoP(context.Background(), options, nil)
	if len(checks) != 3 {
		t.Fatalf("DPoP check count = %d", len(checks))
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("DPoP: %+v", check)
		}
	}
	if nonceRequests != 1 {
		t.Errorf("nonce requests = %d", nonceRequests)
	}
}

func TestAuthorizationServerDPoPSkipsUnadvertised(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/.well-known/") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issuer":"test"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	checks := RunAuthorizationServerDPoP(context.Background(), AuthorizationServerOptions{Issuer: server.URL}, nil)
	if len(checks) != 3 {
		t.Fatalf("check count = %d", len(checks))
	}
	for _, check := range checks {
		if check.Status != "SKIPPED" {
			t.Errorf("check = %+v", check)
		}
	}
}
