package identity

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"
)

// Claim mapping defaults. They are the Go copy of
// `DEFAULT_CLAIM_MAPPING` / `DEFAULT_DEPARTMENT_MAPPING` in
// the removed apps/gateway/src/node.ts and the removed packages/contracts/src/identity-defaults.ts, and
// must keep the department rule: a Gateway replica authenticates requests before
// its first route snapshot arrives, so a mapping without `department` would
// leave department resolution unconfigured at boot.
const (
	DefaultUsernameClaim = "preferred_username"
	DefaultEmailClaim    = "email"
	DefaultTenantIDClaim = "tenant_id"
	DefaultGroupsClaim   = "groups"
	DefaultRolesClaim    = "realm_access.roles"
	DefaultDepartment    = "wecom_department_ids"
)

// DefaultClaimMapping returns the mapping used when neither the platform config
// nor the caller supplies one.
func DefaultClaimMapping() contracts.ClaimMapping {
	return contracts.ClaimMapping{
		Username: DefaultUsernameClaim,
		Email:    DefaultEmailClaim,
		TenantID: DefaultTenantIDClaim,
		Groups:   DefaultGroupsClaim,
		Roles:    DefaultRolesClaim,
		Department: &contracts.DepartmentClaimMapping{
			Source:    DefaultDepartment,
			OnNoMatch: "omit",
		},
	}
}

// ValidateClaimMapping rejects a JSON-backed mapping before it is used to
// authenticate anything, mirroring `validateClaimMapping` in
// packages/keycloak-identity/src/jwt-verifier.ts.
//
// An unvalidated mapping is not harmless: a blank path makes every lookup
// return nil, so a token would authenticate with empty groups and roles —
// a silent downgrade to "authenticated with no authorization".
func ValidateClaimMapping(mapping *contracts.ClaimMapping) error {
	if mapping == nil {
		return errors.New("claimMapping must be an object")
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"username", mapping.Username},
		{"email", mapping.Email},
		{"tenantId", mapping.TenantID},
		{"groups", mapping.Groups},
		{"roles", mapping.Roles},
	} {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("claimMapping.%s must be a non-empty claim path", field.name)
		}
	}

	department := mapping.Department
	if department == nil {
		return nil
	}
	if strings.TrimSpace(department.Source) == "" {
		return errors.New("claimMapping.department.source must be a non-empty claim path")
	}
	if department.Strategy != "" && department.Strategy != "priority" {
		return errors.New("claimMapping.department.strategy must be 'priority' when present")
	}
	for _, id := range department.PriorityIDs {
		if id < 0 {
			return errors.New("claimMapping.department.priorityIds must be an array of non-negative safe integers")
		}
	}
	seen := make(map[int]bool, len(department.PriorityIDs))
	for _, id := range department.PriorityIDs {
		if seen[id] {
			return errors.New("claimMapping.department.priorityIds must not contain duplicates")
		}
		seen[id] = true
	}
	if department.OnNoMatch != "" && department.OnNoMatch != "omit" && department.OnNoMatch != "reject" {
		return errors.New("claimMapping.department.onNoMatch must be 'omit' or 'reject'")
	}
	return nil
}

// MapClaims turns verified JWT claims into a UserContext, mirroring `mapClaims`
// in packages/keycloak-identity/src/jwt-verifier.ts field for field.
//
// `iss` and `sub` are mandatory in every mode: the platform identity model has
// no room for a principal without an issuer.
func MapClaims(claims map[string]any, mapping contracts.ClaimMapping) (*contracts.UserContext, error) {
	if err := ValidateClaimMapping(&mapping); err != nil {
		return nil, err
	}

	subject := stringClaim(claims, "sub")
	issuer := stringClaim(claims, "iss")
	if subject == "" || issuer == "" {
		return nil, errors.New("JWT is missing sub or iss")
	}

	user := &contracts.UserContext{
		Subject:  subject,
		Username: stringClaimAt(claims, mapping.Username),
		Email:    stringClaimAt(claims, mapping.Email),
		TenantID: stringClaimAt(claims, mapping.TenantID),
		Groups:   stringListClaim(claims, mapping.Groups),
		Roles:    stringListClaim(claims, mapping.Roles),
		Issuer:   issuer,
		Audience: audienceClaim(claims["aud"]),
		Claims:   claims,
	}

	source := DefaultDepartment
	if mapping.Department != nil && strings.TrimSpace(mapping.Department.Source) != "" {
		source = mapping.Department.Source
	}
	user.WecomDepartmentIDs = integerListClaim(claims, source)

	if expires, ok := numericDate(claims["exp"]); ok {
		seconds := expires.Unix()
		user.ExpiresAt = &seconds
	}

	return user, nil
}

// claimAt walks a dotted claim path, returning nil as soon as the path leaves
// the objects it can descend into.
func claimAt(claims map[string]any, path string) any {
	if path == "" {
		return nil
	}
	var current any = claims
	for _, part := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[part]
	}
	return current
}

func stringClaim(claims map[string]any, name string) string {
	value, _ := claims[name].(string)
	return strings.TrimSpace(value)
}

// stringClaimAt returns a mapped claim that must be a non-empty string.
func stringClaimAt(claims map[string]any, path string) string {
	value, _ := claimAt(claims, path).(string)
	if value == "" {
		return ""
	}
	return value
}

// stringListClaim returns a mapped claim as a list. A single string counts as a
// one-element list, matching the TypeScript `strings` helper.
func stringListClaim(claims map[string]any, path string) []string {
	switch value := claimAt(claims, path).(type) {
	case string:
		if value == "" {
			return nil
		}
		return []string{value}
	case []any:
		var out []string
		for _, item := range value {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	case []string:
		return value
	}
	return nil
}

// integerListClaim returns a claim as a list of non-negative integers, or nil
// when any element is not one — the TypeScript `optionalIntegers` rule.
func integerListClaim(claims map[string]any, path string) []int {
	value := claimAt(claims, path)
	if value == nil {
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]int, 0, len(items))
	for _, item := range items {
		number, ok := integerValue(item)
		if !ok || number < 0 {
			return nil
		}
		out = append(out, number)
	}
	return out
}

// integerValue accepts the numeric shapes an integer claim can arrive in.
func integerValue(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int(typed)) {
			return 0, false
		}
		return int(typed), true
	case float32:
		if typed != float32(int(typed)) {
			return 0, false
		}
		return int(typed), true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	}
	return 0, false
}

// audienceClaim normalises the aud claim, which may be a string or an array.
func audienceClaim(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	case []string:
		return typed
	}
	return nil
}
