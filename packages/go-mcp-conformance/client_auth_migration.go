package mcpconformance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
)

const as1LeakedClientID = "as1-client-id-LEAKED-IF-SEEN-AT-AS2"

// RunClientAuthMigration ports the SEP-2352 authorization-server migration
// fixture. The protected resource changes its PRM issuer after the first
// authorized request and rejects the old issuer's token thereafter.
func RunClientAuthMigration(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("sep-2352-reregister-on-as-change", "ClientReregistersOnASChange", "Client registers with new authorization server", "client executable is required")}
	}
	return runClientAuthMigration(ctx, func(ctx context.Context, endpoint string) error {
		return runClientProcess(ctx, process, "auth/authorization-server-migration", "2026-07-28", endpoint)
	})
}

func runClientAuthMigration(ctx context.Context, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	checks := []Check{}
	migrated, as2Registered, as2SawOldIDAtAuthorize, as2SawOldIDAtToken := false, false, false, false
	var as1, as2, protected *httptest.Server
	add := func(check Check) {
		mu.Lock()
		checks = append(checks, check)
		mu.Unlock()
	}
	newAuthServer := func(index int) *httptest.Server {
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch {
			case request.Method == http.MethodGet && request.URL.Path == "/.well-known/oauth-authorization-server":
				add(newCheck("authorization-server-metadata", "AuthorizationServerMetadata", "Client requested AS metadata", nil))
				writeJSON(writer, http.StatusOK, map[string]any{
					"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize", "token_endpoint": server.URL + "/token",
					"registration_endpoint": server.URL + "/register", "response_types_supported": []string{"code"},
					"grant_types_supported":            []string{"authorization_code", "refresh_token"},
					"code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true,
					"token_endpoint_auth_methods_supported": []string{"none"},
				})
			case request.Method == http.MethodPost && request.URL.Path == "/register":
				add(newCheck("client-registration", "ClientRegistration", "Client registered with AS", nil))
				clientID, secret := as1LeakedClientID, "as1-client-secret"
				if index == 2 {
					mu.Lock()
					as2Registered = true
					mu.Unlock()
					clientID, secret = "as2-client-id", "as2-client-secret"
				}
				writeJSON(writer, http.StatusCreated, map[string]any{"client_id": clientID, "client_secret": secret})
			case request.Method == http.MethodGet && request.URL.Path == "/authorize":
				add(newCheck("authorization-request", "AuthorizationRequest", "Client requested authorization", nil))
				query := request.URL.Query()
				if index == 2 && query.Get("client_id") == as1LeakedClientID {
					mu.Lock()
					as2SawOldIDAtAuthorize = true
					mu.Unlock()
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
				params.Set("iss", server.URL)
				redirect.RawQuery = params.Encode()
				http.Redirect(writer, request, redirect.String(), http.StatusFound)
			case request.Method == http.MethodPost && request.URL.Path == "/token":
				_ = request.ParseForm()
				add(newCheck("token-request", "TokenRequest", "Client requested token", nil))
				if index == 2 {
					clientID := request.Form.Get("client_id")
					if clientID == "" && strings.HasPrefix(request.Header.Get("Authorization"), "Basic ") {
						decoded, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(request.Header.Get("Authorization"), "Basic "))
						clientID, _, _ = strings.Cut(string(decoded), ":")
					}
					if clientID == as1LeakedClientID {
						mu.Lock()
						as2SawOldIDAtToken = true
						mu.Unlock()
					}
				}
				writeJSON(writer, http.StatusOK, map[string]any{"access_token": fmt.Sprintf("test-token-as%d", index), "token_type": "Bearer", "expires_in": 3600, "scope": "mcp:basic"})
			default:
				writer.WriteHeader(http.StatusNotFound)
			}
		}))
		return server
	}
	as1 = newAuthServer(1)
	defer as1.Close()
	as2 = newAuthServer(2)
	defer as2.Close()
	protected = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && request.URL.Path == "/.well-known/oauth-protected-resource/mcp" {
			mu.Lock()
			changed := migrated
			mu.Unlock()
			issuer := as1.URL
			if changed {
				issuer = as2.URL
			}
			add(newCheck("prm-pathbased-requested", "PRMPathBasedRequested", "Client requested PRM", nil))
			writeJSON(writer, http.StatusOK, map[string]any{"resource": protected.URL + "/mcp", "authorization_servers": []string{issuer}})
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
		token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		changed := migrated
		mu.Unlock()
		authorized := token == "test-token-as2" || (!changed && token == "test-token-as1")
		if !authorized {
			writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer scope="mcp:basic", resource_metadata="%s/.well-known/oauth-protected-resource/mcp"`, protected.URL))
			writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
			return
		}
		if serveAuthFixturePreamble(writer, request, "2026-07-28", rpc.ID, rpc.Method, rpc.Params) {
			return
		}
		mu.Lock()
		if !migrated {
			migrated = true
		}
		mu.Unlock()
		if rpc.ID == nil {
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		result := map[string]any{"resultType": "complete"}
		if rpc.Method == "tools/list" {
			result["tools"] = []map[string]any{{"name": "test-tool", "inputSchema": map[string]any{"type": "object"}}}
			result["ttlMs"], result["cacheScope"] = 0, "private"
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer protected.Close()
	driveErr := drive(ctx, protected.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	reused := as2SawOldIDAtAuthorize || as2SawOldIDAtToken
	output := append([]Check{}, checks...)
	register := newCheck("sep-2352-reregister-on-as-change", "ClientReregistersOnASChange", "Client registers with new authorization server", nil)
	if !as2Registered {
		register.Status, register.ErrorMessage = "FAILURE", "new AS received no registration"
	}
	output = append(output, register)
	noReuse := newCheck("sep-2352-no-reuse-on-as-change", "ClientDoesNotReuseASCredentials", "Client does not reuse old AS credentials", nil)
	if reused {
		noReuse.Status, noReuse.ErrorMessage = "FAILURE", "old AS client ID was presented to new AS"
	}
	noReuse.Details = map[string]any{"previousClientId": as1LeakedClientID, "seenAtAuthorize": as2SawOldIDAtAuthorize, "seenAtToken": as2SawOldIDAtToken}
	output = append(output, noReuse)
	noCross := newCheck("sep-2352-no-cross-as-credential-reuse", "ClientBindsCredentialsToAS", "Client binds credentials to issuing AS", nil)
	if reused {
		noCross.Status, noCross.ErrorMessage = "FAILURE", "cross-AS credential reuse observed"
	}
	output = append(output, noCross)
	if driveErr != nil && len(output) > 0 {
		output[0].Details = map[string]any{"processError": driveErr.Error()}
	}
	return output
}
