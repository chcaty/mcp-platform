package node

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

func (n *Node) serveOAuthMetadata(w http.ResponseWriter, r *http.Request) {
	if n.cfg.OAuthResourceURL == "" {
		http.NotFound(w, r)
		return
	}
	parsed, _ := url.Parse(n.cfg.OAuthMetadataURL())
	if r.URL.Path != parsed.Path && r.URL.Path != "/.well-known/oauth-protected-resource" {
		http.NotFound(w, r)
		return
	}
	sdkauth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               n.cfg.OAuthResourceURL,
		AuthorizationServers:   []string{n.cfg.KeycloakIssuer},
		ScopesSupported:        n.cfg.OAuthScopes,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "MCP Platform Gateway",
	}).ServeHTTP(w, r)
}

// authenticateBearer delegates signature/issuer/audience and claim mapping to
// the existing identity verifier, and bearer/scopes/challenges to the SDK.
// Trusted-gateway uses the same bearer envelope with upstream-verified claims.
// Internal Manager credentials and explicit none/dev-auth modes bypass it.
func (n *Node) authenticateBearer(r *http.Request, authenticator *identity.Authenticator, goodcrewToken string) (*contracts.UserContext, int, string) {
	var user *contracts.UserContext
	verifier := func(ctx context.Context, token string, req *http.Request) (*sdkauth.TokenInfo, error) {
		result, err := authenticator.Authenticate(ctx, r.Header.Get("Authorization"), goodcrewToken)
		if err != nil {
			return nil, sdkauth.ErrInvalidToken
		}
		user = result.User
		info := &sdkauth.TokenInfo{UserID: user.Subject, Scopes: tokenScopes(user.Claims)}
		if raw, ok := user.Claims["exp"]; ok {
			seconds, err := strconv.ParseFloat(fmtNumericDate(raw), 64)
			if err == nil {
				info.Expiration = time.Unix(int64(seconds), 0)
			}
		}
		return info, nil
	}
	request := r.Clone(r.Context())
	if request.Header.Get("Authorization") == "" && goodcrewToken != "" {
		request.Header.Set("Authorization", "Bearer "+goodcrewToken)
	}
	response := &authResponseWriter{header: make(http.Header), status: http.StatusOK}
	sdkauth.RequireBearerToken(verifier, &sdkauth.RequireBearerTokenOptions{
		ResourceMetadataURL: n.cfg.OAuthMetadataURL(), Scopes: n.cfg.OAuthScopes,
		AllowMissingExpiration: n.cfg.OAuthResourceURL == "",
	})(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(response, request)
	return user, response.status, response.header.Get("WWW-Authenticate")
}

func tokenScopes(claims map[string]any) []string {
	if scope, ok := claims["scope"].(string); ok {
		return strings.Fields(scope)
	}
	if scopes, ok := claims["scp"].([]any); ok {
		var result []string
		for _, value := range scopes {
			if scope, ok := value.(string); ok {
				result = append(result, scope)
			}
		}
		return result
	}
	return nil
}

func fmtNumericDate(value any) string {
	switch number := value.(type) {
	case float64:
		return strconv.FormatFloat(number, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(number, 10)
	case int:
		return strconv.Itoa(number)
	case json.Number:
		return number.String()
	default:
		return ""
	}
}

type authResponseWriter struct {
	header http.Header
	status int
}

func (w *authResponseWriter) Header() http.Header          { return w.header }
func (w *authResponseWriter) WriteHeader(status int)       { w.status = status }
func (*authResponseWriter) Write(body []byte) (int, error) { return len(body), nil }
