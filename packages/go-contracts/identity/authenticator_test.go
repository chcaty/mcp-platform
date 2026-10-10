package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// testKeycloakOptions is a fully configured Keycloak deployment.
func testKeycloakOptions(t *testing.T, production bool, devAuth bool) (Options, string) {
	t.Helper()
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	token := signRS256(t, key, "key-1", jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour)))
	return Options{
		Mode:       ModeKeycloak,
		Keycloak:   Keycloak{Issuer: testIssuer, Audience: testAudience, JWKSURI: server.URL},
		DevAuth:    devAuth,
		Production: production,
		JWKS:       NewJWKSClient(JWKSOptions{URI: server.URL}),
	}, token
}

// --- configuration resolution ---------------------------------------------

func TestNewRejectsConfigurationThatCannotAuthenticate(t *testing.T) {
	t.Parallel()
	mapping := DefaultClaimMapping()

	t.Run("unknown mode", func(t *testing.T) {
		t.Parallel()
		if _, err := New(Options{Mode: "trusted", ClaimMapping: &mapping}); !errors.Is(err, ErrInvalidAuthMode) {
			t.Fatalf("error = %v, want ErrInvalidAuthMode", err)
		}
	})

	t.Run("partial keycloak configuration", func(t *testing.T) {
		t.Parallel()
		_, err := New(Options{Keycloak: Keycloak{Issuer: testIssuer, Audience: testAudience}, ClaimMapping: &mapping})
		if !errors.Is(err, ErrPartialKeycloakConfig) {
			t.Fatalf("error = %v, want ErrPartialKeycloakConfig", err)
		}
	})

	t.Run("production without keycloak or dev auth", func(t *testing.T) {
		t.Parallel()
		_, err := New(Options{Production: true, ClaimMapping: &mapping})
		if !errors.Is(err, ErrProductionWithoutVerifier) {
			t.Fatalf("error = %v, want ErrProductionWithoutVerifier", err)
		}
	})

	t.Run("modes that ignore keycloak accept a stray coordinate", func(t *testing.T) {
		t.Parallel()
		// Only keycloak mode reads these: a deployment that does not verify
		// tokens itself must not be stopped by one leftover variable.
		stray := Keycloak{Issuer: testIssuer}
		for _, mode := range []Mode{ModeNone, ModeTrustedGateway} {
			if _, err := New(Options{Mode: mode, Keycloak: stray, ClaimMapping: &mapping}); err != nil {
				t.Errorf("mode %s: %v", mode, err)
			}
		}
	})

	t.Run("keycloak configured without a jwks client", func(t *testing.T) {
		t.Parallel()
		_, err := New(Options{
			Keycloak:     Keycloak{Issuer: testIssuer, Audience: testAudience, JWKSURI: "https://iss/jwks"},
			ClaimMapping: &mapping,
		})
		if err == nil || !strings.Contains(err.Error(), "no JWKS client") {
			t.Fatalf("error = %v, want a missing-JWKS-client error", err)
		}
	})

	t.Run("invalid claim mapping", func(t *testing.T) {
		t.Parallel()
		_, err := New(Options{Mode: ModeTrustedGateway, ClaimMapping: &contracts.ClaimMapping{}})
		if err == nil || !strings.Contains(err.Error(), "claimMapping.username") {
			t.Fatalf("error = %v, want a claimMapping validation error", err)
		}
	})
}

// TestNewProductionDevAuthIsTheExplicitEscapeHatch pins both halves of the
// guard: production refuses to boot without a verifier, and DEV_AUTH=true is the
// only way to override it.
func TestNewProductionDevAuthIsTheExplicitEscapeHatch(t *testing.T) {
	t.Parallel()
	mapping := DefaultClaimMapping()

	a, err := New(Options{Production: true, DevAuth: true, ClaimMapping: &mapping})
	if err != nil {
		t.Fatalf("DEV_AUTH=true in production must be allowed: %v", err)
	}
	if got := a.Anonymous(); got.Subject != "dev-user" {
		t.Fatalf("anonymous = %+v, want the development identity", got)
	}
	// A dev-auth deployment still has no verifier, so a presented token is
	// rejected rather than trusted.
	if _, err := a.Authenticate(context.Background(), "Bearer anything", ""); !errors.Is(err, ErrInvalidBearerToken) {
		t.Fatalf("error = %v, want ErrInvalidBearerToken", err)
	}
}

// --- none mode -------------------------------------------------------------

func TestAuthenticateNoneModeIgnoresAuthorization(t *testing.T) {
	t.Parallel()

	a, err := New(Options{Mode: ModeNone, ClaimMapping: mappingPtr()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for _, header := range []string{"", "Bearer stale-token", "Basic x", "Bearer"} {
		result, err := a.Authenticate(context.Background(), header, "")
		if err != nil {
			t.Fatalf("header %q: none mode must never reject a request: %v", header, err)
		}
		if result.Token != "intranet" {
			t.Fatalf("header %q: token = %q, want intranet", header, result.Token)
		}
		if result.User.Subject != "intranet-user" {
			t.Fatalf("header %q: subject = %q, want intranet-user", header, result.User.Subject)
		}
		if len(result.User.Roles) != 1 || result.User.Roles[0] != "mcp-admin" {
			t.Fatalf("header %q: roles = %v, want [mcp-admin]", header, result.User.Roles)
		}
		if result.User.Username != "intranet-user" || result.User.Email != "intranet-user@intranet" {
			t.Fatalf("header %q: identity = %+v", header, result.User)
		}
	}
}

func TestAuthenticateNoneModeUsesConfiguredIntranetIdentity(t *testing.T) {
	t.Parallel()

	fromEnv := IntranetIdentityFromEnv(func(key string) string {
		return map[string]string{
			"ANONYMOUS_SUBJECT":  "svc-intranet",
			"ANONYMOUS_USERNAME": "Intranet Caller",
			"ANONYMOUS_EMAIL":    "caller@corp.example",
			"ANONYMOUS_ISSUER":   "corp-intranet",
			"ANONYMOUS_GROUPS":   "ops, platform ,",
			"ANONYMOUS_ROLES":    "mcp-admin,mcp-viewer",
		}[key]
	})
	a, err := New(Options{Mode: ModeNone, Intranet: fromEnv, ClaimMapping: mappingPtr()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	user := a.Anonymous()
	if user.Subject != "svc-intranet" || user.Username != "Intranet Caller" {
		t.Fatalf("identity = %+v", user)
	}
	if user.Email != "caller@corp.example" || user.Issuer != "corp-intranet" {
		t.Fatalf("identity = %+v", user)
	}
	if strings.Join(user.Groups, "|") != "ops|platform" {
		t.Fatalf("groups = %v", user.Groups)
	}
	if strings.Join(user.Roles, "|") != "mcp-admin|mcp-viewer" {
		t.Fatalf("roles = %v", user.Roles)
	}

	// An empty ANONYMOUS_ROLES keeps the platform default role.
	empty := IntranetIdentityFromEnv(func(string) string { return "" })
	if len(empty.Roles) != 1 || empty.Roles[0] != "mcp-admin" {
		t.Fatalf("default roles = %v, want [mcp-admin]", empty.Roles)
	}
}

// --- trusted-gateway mode --------------------------------------------------

func TestAuthenticateTrustedGatewayDecodesWithoutVerifying(t *testing.T) {
	t.Parallel()

	// A token signed by nobody in particular: this mode deliberately does not
	// verify it, because the upstream gateway already did.
	token := signNone(t, map[string]any{
		"sub": "user-9", "iss": "https://upstream.example.com",
		"preferred_username": "bob", "realm_access": map[string]any{"roles": []any{"editor"}},
		"exp": float64(time.Now().Add(-time.Hour).Unix()),
	})
	a, err := New(Options{Mode: ModeTrustedGateway, ClaimMapping: mappingPtr()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	result, err := a.Authenticate(context.Background(), "Bearer "+token, "")
	if err != nil {
		t.Fatalf("trusted-gateway must accept an undecodable-signature token: %v", err)
	}
	if result.User.Subject != "user-9" || result.User.Username != "bob" {
		t.Fatalf("identity = %+v", result.User)
	}
	if len(result.User.Roles) != 1 || result.User.Roles[0] != "editor" {
		t.Fatalf("roles = %v", result.User.Roles)
	}

	// No token at all: the anonymous identity, which carries no roles.
	result, err = a.Authenticate(context.Background(), "", "")
	if err != nil {
		t.Fatalf("no token: %v", err)
	}
	if result.Token != "anonymous" || result.User.Subject != "anonymous" || len(result.User.Roles) != 0 {
		t.Fatalf("anonymous = %+v", result)
	}

	// A token that is not a JWS is still an error: decoding does not mean
	// "accept anything".
	if _, err := a.Authenticate(context.Background(), "Bearer not-a-jwt", ""); err == nil {
		t.Fatal("a non-JWS token must be rejected")
	}
}

// --- keycloak mode ---------------------------------------------------------

func TestAuthenticateKeycloakVerifiesRealSignature(t *testing.T) {
	options, token := testKeycloakOptions(t, false, false)
	a, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	result, err := a.Authenticate(context.Background(), "Bearer "+token, "")
	if err != nil {
		t.Fatalf("a valid token must authenticate: %v", err)
	}
	if result.User.Subject != "user-1" || result.User.Username != "alice" {
		t.Fatalf("identity = %+v", result.User)
	}
	if result.Token != token {
		t.Fatal("the verified token must be returned unchanged")
	}

	// Garbage, and a tampered signature, are rejected.
	if _, err := a.Authenticate(context.Background(), "Bearer not.a.jwt", ""); !errors.Is(err, ErrInvalidBearerToken) {
		t.Fatalf("error = %v, want ErrInvalidBearerToken", err)
	}
	tampered := token[:len(token)-4] + "AAAA"
	if _, err := a.Authenticate(context.Background(), "Bearer "+tampered, ""); !errors.Is(err, ErrInvalidBearerToken) {
		t.Fatalf("error = %v, want ErrInvalidBearerToken", err)
	}
}

func TestAuthenticateKeycloakWithoutTokenUsesAnonymousIdentity(t *testing.T) {
	t.Parallel()

	// Non-production: the development identity, so a local deployment works
	// without an IdP round trip.
	options, _ := testKeycloakOptions(t, false, false)
	a, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	result, err := a.Authenticate(context.Background(), "", "")
	if err != nil {
		t.Fatalf("no token must not be an error: %v", err)
	}
	if result.Token != "anonymous" || result.User.Subject != "dev-user" {
		t.Fatalf("anonymous = %+v", result)
	}

	// Production: the anonymous identity, which has no roles at all.
	productionOptions, _ := testKeycloakOptions(t, true, false)
	production, err := New(productionOptions)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	result, err = production.Authenticate(context.Background(), "", "")
	if err != nil {
		t.Fatalf("no token must not be an error: %v", err)
	}
	if result.User.Subject != "anonymous" || len(result.User.Roles) != 0 {
		t.Fatalf("production anonymous = %+v", result)
	}
}

// --- header and token handling ---------------------------------------------

func TestAuthenticateRejectsMalformedAuthorizationHeader(t *testing.T) {
	t.Parallel()

	options, _ := testKeycloakOptions(t, false, false)
	a, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Every one of these used to be read as "no credentials", which silently
	// turned a broken client into an anonymous caller.
	for _, header := range []string{"Basic dXNlcjpwYXNz", "bearer lower", "Bearer", "Bearer ", "Token abc"} {
		if _, err := a.Authenticate(context.Background(), header, ""); !errors.Is(err, ErrInvalidBearerToken) {
			t.Errorf("header %q: error = %v, want ErrInvalidBearerToken", header, err)
		}
	}

	// A bare "Bearer " with a token is fine.
	if _, err := a.Authenticate(context.Background(), "Bearer x.y.z", ""); err == nil {
		t.Error("a well-formed header must reach verification, not be rejected as malformed")
	}
}

func TestAuthenticateGoodCrewTokenPrecedence(t *testing.T) {
	t.Parallel()

	options, token := testKeycloakOptions(t, false, false)
	a, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// GoodCrew supplies the token when the header has none.
	result, err := a.Authenticate(context.Background(), "", token)
	if err != nil {
		t.Fatalf("GoodCrew-only token must authenticate: %v", err)
	}
	if result.Token != token {
		t.Fatalf("token = %q, want the GoodCrew token", result.Token)
	}

	// A matching pair is accepted.
	if _, err := a.Authenticate(context.Background(), "Bearer "+token, token); err != nil {
		t.Fatalf("matching tokens must be accepted: %v", err)
	}

	// Two different credentials are a conflict, not a preference.
	if _, err := a.Authenticate(context.Background(), "Bearer "+token, "other-token"); !errors.Is(err, ErrTokenMismatch) {
		t.Fatalf("error = %v, want ErrTokenMismatch", err)
	}
}

func TestAuthenticateModeIsReported(t *testing.T) {
	t.Parallel()

	none, err := New(Options{Mode: ModeNone, ClaimMapping: mappingPtr()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if none.Mode() != ModeNone {
		t.Fatalf("mode = %q, want none", none.Mode())
	}

	// An empty AUTH_MODE means keycloak, which is the deployment default.
	trusted, err := New(Options{Mode: ModeTrustedGateway, ClaimMapping: mappingPtr()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if trusted.Mode() != ModeTrustedGateway {
		t.Fatalf("mode = %q, want trusted-gateway", trusted.Mode())
	}
}

// --- claim mapping ---------------------------------------------------------

func TestMapClaimsMapsEveryConfiguredPath(t *testing.T) {
	t.Parallel()

	claims := map[string]any{
		"sub":                  "user-1",
		"iss":                  "https://iss",
		"aud":                  []any{"mcp-platform", "account"},
		"exp":                  float64(1900000000),
		"preferred_username":   "alice",
		"email":                "alice@example.com",
		"tenant_id":            "t-1",
		"groups":               []any{"devs", "ops"},
		"realm_access":         map[string]any{"roles": []any{"editor"}},
		"wecom_department_ids": []any{float64(7), float64(9)},
	}
	user, err := MapClaims(claims, DefaultClaimMapping())
	if err != nil {
		t.Fatalf("MapClaims: %v", err)
	}
	if user.Subject != "user-1" || user.Issuer != "https://iss" {
		t.Fatalf("identity = %+v", user)
	}
	if user.Username != "alice" || user.Email != "alice@example.com" || user.TenantID != "t-1" {
		t.Fatalf("mapped strings = %+v", user)
	}
	if strings.Join(user.Groups, "|") != "devs|ops" || strings.Join(user.Roles, "|") != "editor" {
		t.Fatalf("mapped lists = %+v", user)
	}
	if len(user.Audience) != 2 || user.Audience[0] != "mcp-platform" {
		t.Fatalf("audience = %v", user.Audience)
	}
	if user.ExpiresAt == nil || *user.ExpiresAt != 1900000000 {
		t.Fatalf("expiresAt = %v", user.ExpiresAt)
	}
	if len(user.WecomDepartmentIDs) != 2 || user.WecomDepartmentIDs[0] != 7 || user.WecomDepartmentIDs[1] != 9 {
		t.Fatalf("wecom departments = %v", user.WecomDepartmentIDs)
	}

	// A non-numeric department claim is omitted rather than partially mapped.
	claims["wecom_department_ids"] = []any{float64(7), "eight"}
	user, err = MapClaims(claims, DefaultClaimMapping())
	if err != nil {
		t.Fatalf("MapClaims: %v", err)
	}
	if user.WecomDepartmentIDs != nil {
		t.Fatalf("wecom departments = %v, want nil", user.WecomDepartmentIDs)
	}
}

func TestMapClaimsRequiresSubAndIss(t *testing.T) {
	t.Parallel()
	for _, claims := range []map[string]any{
		{"iss": "https://iss"},
		{"sub": "user-1"},
		{},
	} {
		if _, err := MapClaims(claims, DefaultClaimMapping()); err == nil {
			t.Fatalf("claims %v must not map", claims)
		}
	}
}

func TestValidateClaimMapping(t *testing.T) {
	t.Parallel()

	valid := DefaultClaimMapping()
	if err := ValidateClaimMapping(&valid); err != nil {
		t.Fatalf("the default mapping must validate: %v", err)
	}

	blankUsername := DefaultClaimMapping()
	blankUsername.Username = "  "
	if err := ValidateClaimMapping(&blankUsername); err == nil {
		t.Fatal("a blank claim path must be rejected")
	}

	badStrategy := DefaultClaimMapping()
	badStrategy.Department.Strategy = "first"
	if err := ValidateClaimMapping(&badStrategy); err == nil {
		t.Fatal("an unknown department strategy must be rejected")
	}

	duplicatePriority := DefaultClaimMapping()
	duplicatePriority.Department.PriorityIDs = []int{7, 7}
	if err := ValidateClaimMapping(&duplicatePriority); err == nil {
		t.Fatal("duplicate priority ids must be rejected")
	}

	badOnNoMatch := DefaultClaimMapping()
	badOnNoMatch.Department.OnNoMatch = "ignore"
	if err := ValidateClaimMapping(&badOnNoMatch); err == nil {
		t.Fatal("an unknown onNoMatch must be rejected")
	}

	if err := ValidateClaimMapping(nil); err == nil {
		t.Fatal("a nil mapping must be rejected")
	}
}

func mappingPtr() *contracts.ClaimMapping {
	mapping := DefaultClaimMapping()
	return &mapping
}
