package mcpconformance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// AuthorizationServerOptions configures the authorization-server-role probes.
// OnAuthorizationURL receives the login URL when the server requires a browser.
type AuthorizationServerOptions struct {
	Issuer             string
	ClientID           string
	ClientSecret       string
	Resource           string
	Port               int
	OnAuthorizationURL func(string)
}

func authorizationMetadata(ctx context.Context, issuer string, client *http.Client) (map[string]any, error) {
	base, err := url.Parse(issuer)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("issuer must be an absolute URL")
	}
	origin := base.Scheme + "://" + base.Host
	path := strings.TrimSuffix(base.EscapedPath(), "/")
	for _, location := range []string{origin + "/.well-known/oauth-authorization-server" + path, origin + "/.well-known/openid-configuration" + path, origin + path + "/.well-known/openid-configuration"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			continue
		}
		var metadata map[string]any
		err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&metadata)
		resp.Body.Close()
		if err == nil && metadata != nil {
			return metadata, nil
		}
	}
	return nil, fmt.Errorf("no authorization server metadata endpoint returned JSON 200")
}

func randomURLToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

type authorizationCode struct{ code, verifier, redirectURI, responseURL, requestURL string }

func acquireAuthorizationCode(ctx context.Context, metadata map[string]any, options AuthorizationServerOptions, client *http.Client) (authorizationCode, error) {
	endpoint, _ := metadata["authorization_endpoint"].(string)
	if endpoint == "" {
		return authorizationCode{}, fmt.Errorf("authorization_endpoint missing")
	}
	state, err := randomURLToken()
	if err != nil {
		return authorizationCode{}, err
	}
	verifier, err := randomURLToken()
	if err != nil {
		return authorizationCode{}, err
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(options.Port)))
	if err != nil {
		return authorizationCode{}, err
	}
	defer listener.Close()
	redirectURI := "http://" + listener.Addr().String() + "/callback"
	callback := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		select {
		case callback <- redirectURI + "?" + r.URL.RawQuery:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Authorization response received. You may close this tab.")
	})
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	challenge := sha256.Sum256([]byte(verifier))
	values := url.Values{"response_type": {"code"}, "client_id": {options.ClientID}, "state": {state}, "redirect_uri": {redirectURI}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"}}
	if options.Resource != "" {
		values.Set("resource", options.Resource)
	}
	authorizeURL, err := url.Parse(endpoint)
	if err != nil {
		return authorizationCode{}, err
	}
	query := authorizeURL.Query()
	for key, vals := range values {
		query.Set(key, vals[0])
	}
	authorizeURL.RawQuery = query.Encode()
	requestURL := authorizeURL.String()
	// A direct redirect is enough for headless fixtures. Login-gated servers use the callback.
	probeClient := *client
	probeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return authorizationCode{}, err
	}
	response, probeErr := probeClient.Do(request)
	responseURL := ""
	if probeErr == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			if location, err := url.Parse(response.Header.Get("Location")); err == nil {
				resolved := authorizeURL.ResolveReference(location)
				if resolved.Scheme+"://"+resolved.Host+resolved.Path == redirectURI {
					responseURL = resolved.String()
				}
			}
		}
	}
	if responseURL == "" {
		if options.OnAuthorizationURL != nil {
			options.OnAuthorizationURL(requestURL)
		}
		select {
		case responseURL = <-callback:
		case <-ctx.Done():
			return authorizationCode{}, ctx.Err()
		}
	}
	parsed, err := url.Parse(responseURL)
	if err != nil {
		return authorizationCode{}, err
	}
	if parsed.Scheme+"://"+parsed.Host+parsed.Path != redirectURI {
		return authorizationCode{}, fmt.Errorf("unexpected redirect target")
	}
	if parsed.Query().Has("error") {
		return authorizationCode{}, fmt.Errorf("authorization error: %s", parsed.Query().Get("error"))
	}
	if states := parsed.Query()["state"]; len(states) != 1 || states[0] != state {
		return authorizationCode{}, fmt.Errorf("invalid state parameter")
	}
	codes := parsed.Query()["code"]
	if len(codes) != 1 || codes[0] == "" {
		return authorizationCode{}, fmt.Errorf("invalid code parameter")
	}
	if issuers := parsed.Query()["iss"]; len(issuers) > 0 && (len(issuers) != 1 || issuers[0] != metadata["issuer"]) {
		return authorizationCode{}, fmt.Errorf("invalid iss parameter")
	}
	return authorizationCode{codes[0], verifier, redirectURI, responseURL, requestURL}, nil
}

func tokenAuthMethod(metadata map[string]any, secret string) string {
	if secret == "" {
		return "none"
	}
	methods, ok := metadata["token_endpoint_auth_methods_supported"].([]any)
	if !ok {
		methods = []any{"client_secret_basic"}
	}
	for _, method := range []string{"none", "client_secret_post", "client_secret_basic"} {
		if anyString(methods, method) {
			return method
		}
	}
	return ""
}

type tokenExchange struct {
	status int
	header http.Header
	body   map[string]any
}

func exchangeAuthorizationCode(ctx context.Context, metadata map[string]any, options AuthorizationServerOptions, code authorizationCode, proof string, client *http.Client) (tokenExchange, error) {
	endpoint, _ := metadata["token_endpoint"].(string)
	if endpoint == "" {
		return tokenExchange{}, fmt.Errorf("token_endpoint missing")
	}
	method := tokenAuthMethod(metadata, options.ClientSecret)
	if method == "" {
		return tokenExchange{}, fmt.Errorf("unsupported token endpoint client authentication")
	}
	values := url.Values{"grant_type": {"authorization_code"}, "code": {code.code}, "redirect_uri": {code.redirectURI}, "code_verifier": {code.verifier}}
	if options.Resource != "" {
		values.Set("resource", options.Resource)
	}
	if method == "none" || method == "client_secret_post" {
		values.Set("client_id", options.ClientID)
	}
	if method == "client_secret_post" {
		values.Set("client_secret", options.ClientSecret)
	}
	if proof != "" && method == "client_secret_basic" {
		values.Set("client_id", options.ClientID)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return tokenExchange{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if proof != "" {
		request.Header.Set("DPoP", proof)
	}
	if method == "client_secret_basic" {
		request.SetBasicAuth(strings.ReplaceAll(url.QueryEscape(options.ClientID), "+", "%20"), strings.ReplaceAll(url.QueryEscape(options.ClientSecret), "+", "%20"))
	}
	response, err := client.Do(request)
	if err != nil {
		return tokenExchange{}, err
	}
	defer response.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&body)
	return tokenExchange{response.StatusCode, response.Header.Clone(), body}, nil
}

func RunAuthorizationCodeGrant(ctx context.Context, options AuthorizationServerOptions, client *http.Client) []Check {
	check := newCheck("authorization-code-grant", "AuthorizationCodeGrant", "Valid authorization code grant", nil)
	check.Source = &CheckSource{IntroducedIn: "2025-03-26"}
	check.SpecReferences = []SpecReference{{ID: "OAUTH-2.1-authorization-code-grant", URL: "https://www.ietf.org/archive/id/draft-ietf-oauth-v2-1-13.html#section-4.1"}}
	if options.ClientID == "" {
		check.Status, check.ErrorMessage = "SKIPPED", "authorization-code-grant requires client ID"
		return []Check{check}
	}
	if client == nil {
		client = http.DefaultClient
	}
	metadata, err := authorizationMetadata(ctx, options.Issuer, client)
	if err != nil {
		check.Status, check.ErrorMessage = "FAILURE", err.Error()
		return []Check{check}
	}
	if tokenAuthMethod(metadata, options.ClientSecret) == "" {
		check.Status, check.ErrorMessage = "SKIPPED", "unsupported token endpoint authentication method"
		return []Check{check}
	}
	code, err := acquireAuthorizationCode(ctx, metadata, options, client)
	if err != nil {
		check.Status, check.ErrorMessage = "FAILURE", err.Error()
		return []Check{check}
	}
	token, err := exchangeAuthorizationCode(ctx, metadata, options, code, "", client)
	if err != nil {
		check.Status, check.ErrorMessage = "FAILURE", err.Error()
		return []Check{check}
	}
	problems := []string{}
	if token.status != 200 {
		problems = append(problems, fmt.Sprintf("token endpoint returned HTTP %d", token.status))
	}
	if !strings.Contains(strings.ToLower(token.header.Get("Content-Type")), "application/json") {
		problems = append(problems, "Content-Type is not application/json")
	}
	if !strings.Contains(strings.ToLower(token.header.Get("Cache-Control")), "no-store") {
		problems = append(problems, "Cache-Control lacks no-store")
	}
	if _, ok := token.body["access_token"].(string); !ok {
		problems = append(problems, "access_token missing")
	}
	if _, ok := token.body["token_type"].(string); !ok {
		problems = append(problems, "token_type missing")
	}
	if len(problems) > 0 {
		check.Status, check.ErrorMessage = "FAILURE", strings.Join(problems, "; ")
	}
	check.Details = map[string]any{"authorizationRequest": code.requestURL, "authorizationResponseUrl": code.responseURL, "tokenStatus": token.status}
	return []Check{check}
}
