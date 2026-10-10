package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestClientAuthBackcompatScenarios(t *testing.T) {
	for _, scenario := range []string{authBackcompatMetadata, authBackcompatFallback} {
		t.Run(scenario, func(t *testing.T) {
			checks := runClientAuthBackcompat(context.Background(), scenario, func(_ context.Context, endpoint string) error {
				base := strings.TrimSuffix(endpoint, "/mcp")
				prefix := ""
				if scenario == authBackcompatMetadata {
					response, err := http.Get(base + "/.well-known/oauth-authorization-server")
					if err != nil {
						return err
					}
					defer response.Body.Close()
					var metadata map[string]any
					if err := json.NewDecoder(response.Body).Decode(&metadata); err != nil {
						return err
					}
					if metadata["issuer"] != base {
						t.Errorf("issuer = %v", metadata["issuer"])
					}
					prefix = "/oauth"
				}
				registration, err := http.Post(base+prefix+"/register", "application/json", strings.NewReader(`{"client_name":"test","redirect_uris":["http://127.0.0.1/callback"]}`))
				if err != nil {
					return err
				}
				registration.Body.Close()
				if registration.StatusCode != 201 {
					t.Errorf("registration status = %d", registration.StatusCode)
				}
				client := *http.DefaultClient
				client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
				authURL := base + prefix + "/authorize?response_type=code&client_id=test-client-id&redirect_uri=" + url.QueryEscape("http://127.0.0.1/callback") + "&state=test-state"
				authorized, err := client.Get(authURL)
				if err != nil {
					return err
				}
				authorized.Body.Close()
				if authorized.StatusCode != 302 {
					t.Errorf("authorize status = %d", authorized.StatusCode)
				}
				token, err := http.PostForm(base+prefix+"/token", url.Values{"grant_type": {"authorization_code"}, "code": {"test-auth-code"}})
				if err != nil {
					return err
				}
				token.Body.Close()
				if token.StatusCode != 200 {
					t.Errorf("token status = %d", token.StatusCode)
				}
				return nil
			})
			want := 3
			if scenario == authBackcompatMetadata {
				want = 4
			}
			if len(checks) != want {
				t.Fatalf("check count = %d, want %d: %+v", len(checks), want, checks)
			}
			for _, check := range checks {
				if check.Status != "SUCCESS" {
					t.Errorf("check = %+v", check)
				}
			}
		})
	}
}
