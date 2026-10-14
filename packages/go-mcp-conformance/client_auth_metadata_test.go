package mcpconformance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestClientAuthMetadataFixtures(t *testing.T) {
	for scenario, config := range authMetadataConfigs {
		if config.stepUp || config.retryLimit || config.resourceMismatch || config.metadataMismatch || config.dpopMode != "" || (config.issMode != "" && config.issMode != "supported" && config.issMode != "not-advertised") {
			continue
		}
		t.Run(scenario, func(t *testing.T) {
			drive := func(ctx context.Context, endpoint, authURL string) error {
				base := strings.TrimSuffix(endpoint, "/mcp")
				initial, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
				if err != nil {
					return err
				}
				response, err := http.DefaultClient.Do(initial)
				if err != nil {
					return err
				}
				_ = response.Body.Close()
				if response.StatusCode != http.StatusUnauthorized {
					t.Errorf("unauthorized = %d", response.StatusCode)
				}
				prmResponse, err := http.Get(base + config.prmPath)
				if err != nil {
					return err
				}
				var prm struct {
					Resource string   `json:"resource"`
					Servers  []string `json:"authorization_servers"`
				}
				err = json.NewDecoder(prmResponse.Body).Decode(&prm)
				_ = prmResponse.Body.Close()
				if err != nil {
					return err
				}
				authBase := strings.TrimSuffix(prm.Servers[0], config.routePrefix)
				metadataResponse, err := http.Get(authBase + config.metadataPath)
				if err != nil {
					return err
				}
				var metadata map[string]any
				err = json.NewDecoder(metadataResponse.Body).Decode(&metadata)
				_ = metadataResponse.Body.Close()
				if err != nil {
					return err
				}
				if !config.preRegistered && !config.cimd {
					registrationData := map[string]any{"client_name": "test", "application_type": "native"}
					if config.offlineAccess == "supported" {
						registrationData["grant_types"] = []string{"authorization_code", "refresh_token"}
					}
					registration, _ := json.Marshal(registrationData)
					registerResponse, err := http.Post(metadata["registration_endpoint"].(string), "application/json", bytes.NewReader(registration))
					if err != nil {
						return err
					}
					_ = registerResponse.Body.Close()
				}
				verifier := "sample-verifier"
				sum := sha256.Sum256([]byte(verifier))
				challenge := base64.RawURLEncoding.EncodeToString(sum[:])
				authorizeURL, _ := url.Parse(metadata["authorization_endpoint"].(string))
				query := authorizeURL.Query()
				query.Set("client_id", "test-client-id")
				if config.cimd {
					query.Set("client_id", "https://conformance-test.local/client-metadata.json")
				}
				if config.scopeMode == "www" {
					query.Set("scope", "mcp:basic")
				}
				if config.scopeMode == "prm" {
					query.Set("scope", "mcp:basic mcp:read mcp:write")
				}
				if config.offlineAccess == "supported" {
					query.Set("scope", "mcp:basic offline_access")
				}
				if config.offlineAccess == "unsupported" {
					query.Set("scope", "mcp:basic mcp:read")
				}
				query.Set("redirect_uri", "http://127.0.0.1:10001/callback")
				query.Set("state", "sample-state")
				query.Set("resource", prm.Resource)
				query.Set("code_challenge", challenge)
				query.Set("code_challenge_method", "S256")
				authorizeURL.RawQuery = query.Encode()
				client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
				authorizeResponse, err := client.Get(authorizeURL.String())
				if err != nil {
					return err
				}
				_ = authorizeResponse.Body.Close()
				if authorizeResponse.StatusCode != http.StatusFound {
					t.Errorf("authorize = %d", authorizeResponse.StatusCode)
				}
				form := url.Values{"grant_type": {"authorization_code"}, "code": {"test-auth-code"}, "code_verifier": {verifier}, "resource": {prm.Resource}}
				if config.tokenAuthMethod == "client_secret_post" {
					form.Set("client_id", "test-client-id")
					form.Set("client_secret", "test-client-secret")
				}
				tokenRequest, _ := http.NewRequestWithContext(ctx, http.MethodPost, metadata["token_endpoint"].(string), strings.NewReader(form.Encode()))
				tokenRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if config.tokenAuthMethod == "client_secret_basic" {
					tokenRequest.SetBasicAuth("test-client-id", "test-client-secret")
				}
				if config.preRegistered {
					tokenRequest.SetBasicAuth("pre-registered-client", "pre-registered-secret")
				}
				tokenResponse, err := http.DefaultClient.Do(tokenRequest)
				if err != nil {
					return err
				}
				_, _ = io.Copy(io.Discard, tokenResponse.Body)
				_ = tokenResponse.Body.Close()
				authorized, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`))
				authorized.Header.Set("Authorization", "Bearer test-token")
				authorized.Header.Set("Mcp-Protocol-Version", "2026-07-28")
				last, err := http.DefaultClient.Do(authorized)
				if err != nil {
					return err
				}
				_ = last.Body.Close()
				if last.StatusCode != http.StatusOK {
					t.Errorf("authorized = %d", last.StatusCode)
				}
				return nil
			}
			checks := runClientAuthMetadata(context.Background(), "2026-07-28", config, drive)
			for _, check := range checks {
				if check.Status != "SUCCESS" {
					t.Errorf("check = %+v", check)
				}
			}
		})
	}
}

func TestAuthMetadataFixtureLegacyInitializeServerInfo(t *testing.T) {
	fixture := newAuthMetadataFixture("2025-11-25", authMetadataConfigs["auth/metadata-default"])
	defer fixture.close()
	request, err := http.NewRequest(http.MethodPost, fixture.protected.URL+"/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer test-token")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("initialize status = %d", response.StatusCode)
	}
	var body struct {
		Result struct {
			ServerInfo map[string]string `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if got := body.Result.ServerInfo["version"]; got != "1.0.0" {
		t.Fatalf("serverInfo.version = %q, want 1.0.0", got)
	}
}

func TestClientResourceMismatchRequiresPRMRead(t *testing.T) {
	config := authMetadataConfigs["auth/resource-mismatch"]
	checks := runClientAuthMetadata(context.Background(), "2026-07-28", config, func(ctx context.Context, endpoint, _ string) error {
		response, err := http.Get(strings.TrimSuffix(endpoint, "/mcp") + config.prmPath)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		var prm struct {
			Resource string `json:"resource"`
		}
		if err := json.NewDecoder(response.Body).Decode(&prm); err != nil {
			return err
		}
		if prm.Resource != "https://evil.example.com/mcp" {
			t.Errorf("resource = %q", prm.Resource)
		}
		return nil
	})
	for _, check := range checks {
		if check.ID == "resource-mismatch-rejected" {
			if check.Status != "SUCCESS" {
				t.Fatalf("verdict = %+v", check)
			}
			return
		}
	}
	t.Fatalf("missing resource mismatch check: %+v", checks)
}

func TestClientIssuerRejectionFixtures(t *testing.T) {
	for scenario, config := range authMetadataConfigs {
		if config.issMode == "" && !config.metadataMismatch {
			continue
		}
		if config.issMode == "supported" || config.issMode == "not-advertised" {
			continue
		}
		t.Run(scenario, func(t *testing.T) {
			checks := runClientAuthMetadata(context.Background(), "2026-07-28", config, func(ctx context.Context, endpoint, authURL string) error {
				response, err := http.Get(strings.TrimSuffix(endpoint, "/mcp") + config.prmPath)
				if err != nil {
					return err
				}
				_ = response.Body.Close()
				response, err = http.Get(authURL + config.metadataPath)
				if err != nil {
					return err
				}
				var metadata map[string]any
				err = json.NewDecoder(response.Body).Decode(&metadata)
				_ = response.Body.Close()
				if err != nil {
					return err
				}
				if config.metadataMismatch {
					if metadata["issuer"] != "https://attacker.example.com" {
						t.Errorf("issuer = %v", metadata["issuer"])
					}
					return nil
				}
				u, _ := url.Parse(metadata["authorization_endpoint"].(string))
				query := u.Query()
				query.Set("redirect_uri", "http://127.0.0.1:10001/callback")
				query.Set("resource", endpoint)
				query.Set("code_challenge", "sample-challenge")
				query.Set("code_challenge_method", "S256")
				u.RawQuery = query.Encode()
				client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
				response, err = client.Get(u.String())
				if err != nil {
					return err
				}
				_ = response.Body.Close()
				if response.StatusCode != http.StatusFound {
					t.Errorf("authorize = %d", response.StatusCode)
				}
				return nil
			})
			wanted := "sep-2468-client-validate-metadata-issuer"
			if config.issMode != "" {
				wanted = issuerCheckID(config.issMode)
			}
			for _, check := range checks {
				if check.ID == wanted {
					if check.Status != "SUCCESS" {
						t.Fatalf("verdict = %+v", check)
					}
					return
				}
			}
			t.Fatalf("missing issuer verdict: %+v", checks)
		})
	}
}

func TestClientScopeEscalationFixtures(t *testing.T) {
	for _, scenario := range []string{"auth/scope-step-up", "auth/scope-retry-limit"} {
		t.Run(scenario, func(t *testing.T) {
			config := authMetadataConfigs[scenario]
			drive := func(ctx context.Context, endpoint, authURL string) error {
				base := strings.TrimSuffix(endpoint, "/mcp")
				prmResponse, err := http.Get(base + config.prmPath)
				if err != nil {
					return err
				}
				var prm struct {
					Resource string `json:"resource"`
				}
				err = json.NewDecoder(prmResponse.Body).Decode(&prm)
				_ = prmResponse.Body.Close()
				if err != nil {
					return err
				}
				metadataResponse, err := http.Get(authURL + config.metadataPath)
				if err != nil {
					return err
				}
				var metadata map[string]any
				err = json.NewDecoder(metadataResponse.Body).Decode(&metadata)
				_ = metadataResponse.Body.Close()
				if err != nil {
					return err
				}
				registration, _ := json.Marshal(map[string]any{"application_type": "native"})
				registered, err := http.Post(metadata["registration_endpoint"].(string), "application/json", bytes.NewReader(registration))
				if err != nil {
					return err
				}
				_ = registered.Body.Close()
				completeAuth := func(scope string) (string, error) {
					verifier := "scope-fixture-verifier"
					sum := sha256.Sum256([]byte(verifier))
					u, _ := url.Parse(metadata["authorization_endpoint"].(string))
					query := u.Query()
					query.Set("redirect_uri", "http://127.0.0.1:10001/callback")
					query.Set("resource", prm.Resource)
					query.Set("scope", scope)
					query.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
					query.Set("code_challenge_method", "S256")
					u.RawQuery = query.Encode()
					client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
					response, err := client.Get(u.String())
					if err != nil {
						return "", err
					}
					_ = response.Body.Close()
					form := url.Values{"grant_type": {"authorization_code"}, "code_verifier": {verifier}, "resource": {prm.Resource}}
					response, err = http.PostForm(metadata["token_endpoint"].(string), form)
					if err != nil {
						return "", err
					}
					defer response.Body.Close()
					var token struct {
						AccessToken string `json:"access_token"`
					}
					err = json.NewDecoder(response.Body).Decode(&token)
					return token.AccessToken, err
				}
				call := func(name, token string) (int, error) {
					body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": name, "params": map[string]any{"name": "test-tool", "_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{}}}})
					request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
					if err != nil {
						return 0, err
					}
					if token != "" {
						request.Header.Set("Authorization", "Bearer "+token)
					}
					request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
					response, err := http.DefaultClient.Do(request)
					if err != nil {
						return 0, err
					}
					_ = response.Body.Close()
					return response.StatusCode, nil
				}
				firstScope := "mcp:basic"
				if config.retryLimit {
					firstScope = "mcp:admin"
				}
				token, err := completeAuth(firstScope)
				if err != nil {
					return err
				}
				if config.stepUp {
					if status, err := call("tools/list", token); err != nil || status != http.StatusOK {
						t.Errorf("first list status=%d err=%v", status, err)
					}
					if status, err := call("tools/call", token); err != nil || status != http.StatusForbidden {
						t.Errorf("step-up status=%d err=%v", status, err)
					}
					token, err = completeAuth("mcp:basic mcp:write")
					if err != nil {
						return err
					}
					if status, err := call("tools/call", token); err != nil || status != http.StatusOK {
						t.Errorf("second call status=%d err=%v", status, err)
					}
				} else {
					if status, err := call("tools/list", token); err != nil || status != http.StatusForbidden {
						t.Errorf("first retry status=%d err=%v", status, err)
					}
					_, err = completeAuth("mcp:admin")
					if err != nil {
						return err
					}
				}
				return nil
			}
			checks := runClientAuthMetadata(context.Background(), "2026-07-28", config, drive)
			for _, check := range checks {
				if check.Status == "FAILURE" {
					t.Errorf("check = %+v", check)
				}
			}
		})
	}
}
