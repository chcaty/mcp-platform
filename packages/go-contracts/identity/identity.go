package identity

import (
	"strings"

	"github.com/mcp-platform/contracts"
)

// Built-in anonymous identities. They mirror the three constants in
// the removed packages/contracts/src/intranet-identity.ts, including their roles: the
// intranet identity is the one an `AUTH_MODE=none` deployment grants, so it
// carries the administrative role the platform expects from a trusted
// deployment.
var (
	// DevelopmentIdentity is the identity of DEV_AUTH and of the tests.
	developmentIdentity = contracts.UserContext{
		Subject:  "dev-user",
		Username: "developer",
		Email:    "developer@local",
		Groups:   []string{"developers"},
		Roles:    []string{"mcp-admin"},
		Issuer:   "development",
		Audience: []string{"mcp-platform"},
		Claims:   map[string]any{},
	}

	// AnonymousIdentity is the identity used when a token is optional and the
	// request carries none. It deliberately has no groups and no roles.
	anonymousIdentity = contracts.UserContext{
		Subject:  "anonymous",
		Username: "anonymous",
		Groups:   []string{},
		Roles:    []string{},
		Issuer:   "mcp-platform-anonymous",
		Audience: []string{"mcp-platform"},
		Claims:   map[string]any{},
	}

	// ManagerIdentity is the internal identity of Manager-to-Gateway calls.
	ManagerIdentity = contracts.UserContext{
		Subject:  "mcp-platform-manager",
		Username: "mcp-platform-manager",
		Groups:   []string{},
		Roles:    []string{},
		Issuer:   "mcp-platform-internal",
		Audience: []string{"mcp-gateway"},
		Claims:   map[string]any{},
	}
)

// DevelopmentIdentity returns the DEV_AUTH identity.
func DevelopmentIdentity() *contracts.UserContext { return clone(developmentIdentity) }

// AnonymousIdentity returns the token-less identity.
func AnonymousIdentity() *contracts.UserContext { return clone(anonymousIdentity) }

// IntranetOptions carries the ANONYMOUS_* environment values that shape the
// `AUTH_MODE=none` identity.
type IntranetOptions struct {
	Subject  string
	Username string
	Email    string
	Issuer   string
	Groups   []string
	Roles    []string
}

// IntranetIdentity builds the identity an `AUTH_MODE=none` deployment runs as.
// Every field falls back to the same default the contract applies.
func IntranetIdentity(options IntranetOptions) *contracts.UserContext {
	subject := strings.TrimSpace(options.Subject)
	if subject == "" {
		subject = "intranet-user"
	}
	username := strings.TrimSpace(options.Username)
	if username == "" {
		username = subject
	}
	email := strings.TrimSpace(options.Email)
	if email == "" {
		email = subject + "@intranet"
	}
	issuer := strings.TrimSpace(options.Issuer)
	if issuer == "" {
		issuer = "intranet"
	}
	roles := options.Roles
	if len(roles) == 0 {
		roles = []string{"mcp-admin"}
	}
	groups := options.Groups
	if groups == nil {
		groups = []string{}
	}
	return &contracts.UserContext{
		Subject:  subject,
		Username: username,
		Email:    email,
		Groups:   groups,
		Roles:    roles,
		Issuer:   issuer,
		Audience: []string{"mcp-platform"},
		Claims:   map[string]any{},
	}
}

// IntranetIdentityFromEnv reads the ANONYMOUS_* variables. `getenv` is
// os.Getenv in production and a stub in tests.
func IntranetIdentityFromEnv(getenv func(string) string) *contracts.UserContext {
	if getenv == nil {
		return IntranetIdentity(IntranetOptions{})
	}
	return IntranetIdentity(IntranetOptions{
		Subject:  getenv("ANONYMOUS_SUBJECT"),
		Username: getenv("ANONYMOUS_USERNAME"),
		Email:    getenv("ANONYMOUS_EMAIL"),
		Issuer:   getenv("ANONYMOUS_ISSUER"),
		Groups:   SplitList(getenv("ANONYMOUS_GROUPS"), nil),
		Roles:    SplitList(getenv("ANONYMOUS_ROLES"), nil),
	})
}

// SplitList parses a comma-separated environment list, returning the fallback
// when the value is empty or has no non-blank items. It mirrors the `list`
// helper in intranet-identity.ts.
func SplitList(raw string, fallback []string) []string {
	items := make([]string, 0, 4)
	for _, item := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	if len(items) == 0 {
		return fallback
	}
	return items
}

// TrustedGatewayJWT decodes identity already authenticated by an upstream
// gateway, mirroring `parseTrustedGatewayJwt` in
// packages/keycloak-identity/src/trusted-gateway.ts.
//
// This does NOT verify the signature, issuer or audience. Use it only behind an
// enforced gateway: the upstream owns every authenticity and validity check, and
// repeating exp/nbf/alg checks here would make this mode behave like a second
// verifier. The token must still be a three-segment JWS with a JSON payload, and
// the identity claims are mapped and validated exactly as in keycloak mode.
func TrustedGatewayJWT(token string, mapping contracts.ClaimMapping) (*contracts.UserContext, error) {
	_, claims, err := DecodeJWTUnverified(token)
	if err != nil {
		return nil, err
	}
	return MapClaims(claims, mapping)
}

// clone returns a copy so a caller mutating the identity cannot corrupt the
// shared constants.
func clone(user contracts.UserContext) *contracts.UserContext {
	copied := user
	copied.Groups = append([]string(nil), user.Groups...)
	copied.Roles = append([]string(nil), user.Roles...)
	copied.Audience = append([]string(nil), user.Audience...)
	copied.Claims = map[string]any{}
	return &copied
}
