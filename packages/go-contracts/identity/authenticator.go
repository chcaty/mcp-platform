package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"
)

// Mode is how a service authenticates its callers. The three values are the
// AUTH_MODE contract the deployment templates set for both services.
type Mode string

const (
	// ModeKeycloak verifies a Keycloak access token against JWKS. It is the
	// default, and the only mode in which a presented token is verified.
	ModeKeycloak Mode = "keycloak"
	// ModeTrustedGateway accepts identity already authenticated upstream.
	ModeTrustedGateway Mode = "trusted-gateway"
	// ModeNone authenticates nobody and runs every request as the configured
	// intranet identity. Deploy only on a network untrusted clients cannot reach.
	ModeNone Mode = "none"
)

// Authenticator failures. They are distinct values so a caller can tell a
// configuration problem from a rejected credential.
var (
	// ErrInvalidBearerToken reports a credentials header that cannot be used.
	ErrInvalidBearerToken = errors.New("invalid bearer token")
	// ErrTokenMismatch reports an Authorization header that disagrees with the
	// GoodCrew token carried in the request metadata.
	ErrTokenMismatch = errors.New("authorization and GoodCrew tokens do not match")
	// ErrInvalidAuthMode reports an AUTH_MODE outside the contract.
	ErrInvalidAuthMode = errors.New("AUTH_MODE must be keycloak, trusted-gateway or none")
	// ErrPartialKeycloakConfig reports a partially configured Keycloak.
	ErrPartialKeycloakConfig = errors.New("KEYCLOAK_ISSUER, KEYCLOAK_AUDIENCE and KEYCLOAK_JWKS_URI must be configured together")
	// ErrProductionWithoutVerifier reports a production service with no way to
	// authenticate anybody. It is a startup error, never a warning: the whole
	// point is to refuse to boot into a silently anonymous deployment.
	ErrProductionWithoutVerifier = errors.New("production requires KEYCLOAK_ISSUER, KEYCLOAK_AUDIENCE and KEYCLOAK_JWKS_URI, or explicit AUTH_MODE=trusted-gateway behind a trusted gateway")
)

// Options describes the authentication configuration of one service.
type Options struct {
	// Mode is AUTH_MODE. Empty means ModeKeycloak.
	Mode Mode
	// Keycloak holds the three Keycloak coordinates, which must be set together
	// or not at all.
	Keycloak Keycloak
	// DevAuth is DEV_AUTH. Only the exact string "true" enables it; a stray
	// quote, a different case or "1" keeps production behaviour.
	DevAuth bool
	// Production is NODE_ENV=production.
	Production bool
	// ClaimMapping maps JWT claims to a UserContext. Nil means the platform
	// default, which includes the department rule.
	ClaimMapping *contracts.ClaimMapping
	// JWKS verifies signatures in keycloak mode. It is required whenever the
	// Keycloak coordinates are set, and one client must be shared across every
	// authenticator a process builds so the key cache survives a rebuild.
	JWKS *JWKSClient
	// Intranet is the identity for ModeNone. Nil reads the ANONYMOUS_*
	// environment instead.
	Intranet *contracts.UserContext
	// Departments, when set, decorates an authenticated user with its platform
	// department. It applies to keycloak and trusted-gateway modes only: mode
	// "none" impersonates a fixed intranet identity, which carries no token to
	// map, exactly like the TypeScript createAuthenticator.
	Departments DepartmentResolver
}

// Keycloak holds the three coordinates Keycloak verification needs.
type Keycloak struct {
	Issuer   string
	Audience string
	JWKSURI  string
}

// Configured reports whether every coordinate is set.
func (k Keycloak) Configured() bool {
	return strings.TrimSpace(k.Issuer) != "" &&
		strings.TrimSpace(k.Audience) != "" &&
		strings.TrimSpace(k.JWKSURI) != ""
}

// Any reports whether at least one coordinate is set.
func (k Keycloak) Any() bool {
	return strings.TrimSpace(k.Issuer) != "" ||
		strings.TrimSpace(k.Audience) != "" ||
		strings.TrimSpace(k.JWKSURI) != ""
}

// Validate rejects a partially configured Keycloak. A half-configured set must
// never be rounded up to "configured" or down to "anonymous": one of those
// accepts unverified tokens and the other locks every caller out.
func (k Keycloak) Validate() error {
	if k.Any() && !k.Configured() {
		return ErrPartialKeycloakConfig
	}
	return nil
}

// ResolveMode normalises and validates AUTH_MODE. An empty value is keycloak,
// which is the documented deployment default.
func ResolveMode(raw Mode) (Mode, error) {
	switch strings.TrimSpace(string(raw)) {
	case "":
		return ModeKeycloak, nil
	case string(ModeKeycloak):
		return ModeKeycloak, nil
	case string(ModeTrustedGateway):
		return ModeTrustedGateway, nil
	case string(ModeNone):
		return ModeNone, nil
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidAuthMode, raw)
}

// Validate checks a configuration without building anything, so a service can
// refuse to start rather than fail on the first request. It applies every rule
// New applies except the presence of a JWKS client, which New adds once it knows
// Keycloak is really configured.
//
// Only keycloak mode reads the Keycloak coordinates: `none` and
// `trusted-gateway` deliberately ignore them, so a stray KEYCLOAK_* variable
// must not stop a deployment that does not verify tokens itself.
func (o Options) Validate() error {
	mode, err := ResolveMode(o.Mode)
	if err != nil {
		return err
	}
	if mode != ModeKeycloak {
		return nil
	}
	if err := o.Keycloak.Validate(); err != nil {
		return err
	}
	if o.Production && !o.Keycloak.Configured() && !o.DevAuth {
		return ErrProductionWithoutVerifier
	}
	return nil
}

// Authenticator turns an Authorization header into a UserContext. It is the Go
// counterpart of `RequestAuthenticator` plus `createAuthenticator`, and it
// resolves the mode exactly as the removed apps/gateway/src/auth-config.ts does.
type Authenticator struct {
	mode         Mode
	verifier     verifier
	anonymous    *contracts.UserContext
	claimMapping contracts.ClaimMapping
	departments  DepartmentResolver
}

// verifier is the subset of the token sources an authenticator uses.
type verifier interface {
	verifyToken(ctx context.Context, token string, mapping contracts.ClaimMapping) (*contracts.UserContext, error)
}

// keycloakVerifier verifies a signature against JWKS and maps its claims.
type keycloakVerifier struct {
	client   *JWKSClient
	issuer   string
	audience string
}

func (v keycloakVerifier) verifyToken(ctx context.Context, token string, mapping contracts.ClaimMapping) (*contracts.UserContext, error) {
	claims, err := VerifyJWT(ctx, token, v.client, v.issuer, v.audience)
	if err != nil {
		return nil, err
	}
	return MapClaims(claims, mapping)
}

// trustedGatewayVerifier decodes identity the upstream gateway authenticated.
type trustedGatewayVerifier struct{}

func (trustedGatewayVerifier) verifyToken(_ context.Context, token string, mapping contracts.ClaimMapping) (*contracts.UserContext, error) {
	return TrustedGatewayJWT(token, mapping)
}

// New resolves the mode and builds an authenticator, failing closed on every
// configuration that would leave the service unable to authenticate anybody in
// production.
func New(options Options) (*Authenticator, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	mode, _ := ResolveMode(options.Mode)

	mapping := options.ClaimMapping
	if mapping == nil {
		defaults := DefaultClaimMapping()
		mapping = &defaults
	}
	if err := ValidateClaimMapping(mapping); err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}

	switch mode {
	case ModeNone:
		intranet := options.Intranet
		if intranet == nil {
			intranet = IntranetIdentity(IntranetOptions{})
		}
		return &Authenticator{mode: ModeNone, anonymous: intranet, claimMapping: *mapping}, nil

	case ModeTrustedGateway:
		return &Authenticator{
			mode:         ModeTrustedGateway,
			verifier:     trustedGatewayVerifier{},
			anonymous:    AnonymousIdentity(),
			claimMapping: *mapping,
			departments:  options.Departments,
		}, nil
	}

	// A token-less request runs as the development identity locally and as the
	// anonymous identity in production. This is deliberately independent of
	// whether Keycloak is configured, matching the identity the Node Gateway
	// passes to RequestAuthenticator.
	anonymous := DevelopmentIdentity()
	if options.Production && !options.DevAuth {
		anonymous = AnonymousIdentity()
	}

	authenticator := &Authenticator{
		mode:         ModeKeycloak,
		claimMapping: *mapping,
		anonymous:    anonymous,
		departments:  options.Departments,
	}
	if !options.Keycloak.Configured() {
		// No verifier: either local development, or the production DEV_AUTH
		// escape hatch. A production deployment without DEV_AUTH was already
		// rejected above, so there is nothing left to configure.
		return authenticator, nil
	}
	if options.JWKS == nil {
		return nil, errors.New("identity: Keycloak is configured but no JWKS client was supplied")
	}
	authenticator.verifier = keycloakVerifier{
		client:   options.JWKS,
		issuer:   strings.TrimSpace(options.Keycloak.Issuer),
		audience: strings.TrimSpace(options.Keycloak.Audience),
	}
	return authenticator, nil
}

// Mode returns the resolved authentication mode.
func (a *Authenticator) Mode() Mode { return a.mode }

// Anonymous returns the identity a token-less request runs as.
func (a *Authenticator) Anonymous() *contracts.UserContext { return clone(*a.anonymous) }

// Result holds the outcome of an authentication attempt.
type Result struct {
	Token string
	User  *contracts.UserContext
}

// Authenticate resolves the caller from an Authorization header and, for the
// Gateway, the GoodCrew token carried in the MCP request metadata.
func (a *Authenticator) Authenticate(ctx context.Context, authorization, goodcrewToken string) (*Result, error) {
	// Trusted intranet deployment: no user authentication. Any Authorization
	// header is ignored rather than validated, so a stale token cannot lock a
	// client out of a deployment that has no verifier configured.
	if a.mode == ModeNone {
		return &Result{Token: "intranet", User: a.Anonymous()}, nil
	}

	// The scheme check runs on the raw header so that "Basic ...", a bare
	// "Bearer" with no token, and an empty value are all rejected instead of
	// being mistaken for "no credentials".
	if authorization != "" && (!strings.HasPrefix(authorization, "Bearer ") || len(authorization) <= len("Bearer ")) {
		return nil, ErrInvalidBearerToken
	}

	var authorizationToken string
	if authorization != "" {
		authorizationToken = authorization[len("Bearer "):]
	}
	if authorizationToken != "" && goodcrewToken != "" && authorizationToken != goodcrewToken {
		return nil, ErrTokenMismatch
	}
	token := goodcrewToken
	if token == "" {
		token = authorizationToken
	}

	if token == "" {
		return &Result{Token: "anonymous", User: a.Anonymous()}, nil
	}
	if a.verifier == nil {
		// A token was presented but this deployment has no way to check it.
		// Never fall back to the anonymous identity here: that would turn an
		// unverifiable credential into access.
		return nil, fmt.Errorf("%w: no verifier is configured", ErrInvalidBearerToken)
	}

	user, err := a.verifier.verifyToken(ctx, token, a.claimMapping)
	if err != nil {
		// Both errors stay in the chain: the caller matches the rejection, an
		// operator can still see whether the key set or the token was at fault.
		return nil, fmt.Errorf("%w: %w", ErrInvalidBearerToken, err)
	}
	if a.departments != nil {
		// A resolution failure rejects the request rather than forwarding a user
		// with no department: the downstream MCP cannot tell "we could not look
		// it up" apart from "this user has none", and the mapping's OnNoMatch
		// decision is about the latter.
		enriched, err := a.departments.Resolve(ctx, *user)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidBearerToken, err)
		}
		user = &enriched
	}
	return &Result{Token: token, User: user}, nil
}
