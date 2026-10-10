package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestClientAuthorizationServerMigration(t *testing.T) {
	checks := runClientAuthMigration(context.Background(), func(ctx context.Context, endpoint string) error {
		prmURL := strings.TrimSuffix(endpoint, "/mcp") + "/.well-known/oauth-protected-resource/mcp"
		getIssuer := func() (string, error) {
			response, err := http.Get(prmURL)
			if err != nil {
				return "", err
			}
			defer response.Body.Close()
			var prm struct {
				Servers []string `json:"authorization_servers"`
			}
			err = json.NewDecoder(response.Body).Decode(&prm)
			if err != nil {
				return "", err
			}
			return prm.Servers[0], nil
		}
		call := func(token string) (int, error) {
			body := bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`)
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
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
		authorize := func(issuer, clientID string) (string, error) {
			metadataResponse, err := http.Get(issuer + "/.well-known/oauth-authorization-server")
			if err != nil {
				return "", err
			}
			var metadata map[string]any
			err = json.NewDecoder(metadataResponse.Body).Decode(&metadata)
			_ = metadataResponse.Body.Close()
			if err != nil {
				return "", err
			}
			registration, _ := json.Marshal(map[string]any{"application_type": "native"})
			response, err := http.Post(metadata["registration_endpoint"].(string), "application/json", bytes.NewReader(registration))
			if err != nil {
				return "", err
			}
			_ = response.Body.Close()
			authURL, _ := url.Parse(metadata["authorization_endpoint"].(string))
			query := authURL.Query()
			query.Set("client_id", clientID)
			query.Set("redirect_uri", "http://127.0.0.1:10001/callback")
			authURL.RawQuery = query.Encode()
			client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			response, err = client.Get(authURL.String())
			if err != nil {
				return "", err
			}
			_ = response.Body.Close()
			response, err = http.PostForm(metadata["token_endpoint"].(string), url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}})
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
		if status, err := call(""); err != nil || status != http.StatusUnauthorized {
			t.Errorf("first call status=%d err=%v", status, err)
		}
		issuer1, err := getIssuer()
		if err != nil {
			return err
		}
		token1, err := authorize(issuer1, as1LeakedClientID)
		if err != nil {
			return err
		}
		if status, err := call(token1); err != nil || status != http.StatusOK {
			t.Errorf("AS1 call status=%d err=%v", status, err)
		}
		if status, err := call(token1); err != nil || status != http.StatusUnauthorized {
			t.Errorf("stale token status=%d err=%v", status, err)
		}
		issuer2, err := getIssuer()
		if err != nil {
			return err
		}
		if issuer1 == issuer2 {
			t.Errorf("PRM issuer did not change: %q", issuer1)
		}
		token2, err := authorize(issuer2, "as2-client-id")
		if err != nil {
			return err
		}
		if status, err := call(token2); err != nil || status != http.StatusOK {
			t.Errorf("AS2 call status=%d err=%v", status, err)
		}
		return nil
	})
	for _, id := range []string{"sep-2352-reregister-on-as-change", "sep-2352-no-reuse-on-as-change", "sep-2352-no-cross-as-credential-reuse"} {
		found := false
		for _, check := range checks {
			if check.ID == id {
				found = true
				if check.Status != "SUCCESS" {
					t.Errorf("check = %+v", check)
				}
			}
		}
		if !found {
			t.Errorf("missing check %s", id)
		}
	}
}
