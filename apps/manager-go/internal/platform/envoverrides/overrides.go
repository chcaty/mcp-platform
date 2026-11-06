// Package envoverrides validates service environment overrides and resolves
// secret references when preparing a process for launch.
package envoverrides

import (
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/secretref"
)

// Env-override limits mirror the removed apps/manager/src/environment-overrides.ts.
const (
	// maxEnvOverrideVariables is the largest number of variables one
	// envOverrides body may declare.
	maxEnvOverrideVariables = 128
	// maxEnvOverrideLiteralBytes is the largest literal value accepted.
	maxEnvOverrideLiteralBytes = 32_768
)

// environmentNamePattern is the accepted environment-variable name shape.
var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ReusesSecrets checks that each requested secret is already bound to this variable.
func ReusesSecrets(next, approved contracts.DeploymentEnvOverrides) bool {
	for name, value := range next {
		if value.Kind == "secret" && (approved[name].Kind != "secret" || approved[name].SecretRef != value.SecretRef) {
			return false
		}
	}
	return true
}

// envOverrideEntry is one raw name/override pair taken from the request body.
type envOverrideEntry struct {
	name  string
	value any
}

// Normalize validates a raw envOverrides value. It returns the
// normalised map and an error message ("" when valid).
//
// Callers that already know the field was omitted should use
// NormalizeField instead: `nil` here is rejected, because a Go
// `map[string]any` cannot tell "the key is missing" from "the key is null".
func Normalize(value any) (contracts.DeploymentEnvOverrides, string) {
	return NormalizeField(value, false)
}

// NormalizeField validates a raw envOverrides value, with `absent`
// telling an omitted field apart from an explicit `null`.
//
// The distinction matters: the TypeScript normaliser treats only `undefined` as
// "no overrides" and rejects `null` with "envOverrides must be an object". A Go
// `map[string]any` reports both as a nil value, so the caller has to say which
// one it saw.
func NormalizeField(value any, absent bool) (contracts.DeploymentEnvOverrides, string) {
	if absent {
		return nil, ""
	}
	if value == nil {
		return nil, "envOverrides must be an object"
	}
	entries, ok := envOverrideEntries(value)
	if !ok {
		return nil, "envOverrides must be an object"
	}
	if len(entries) > maxEnvOverrideVariables {
		return nil, "envOverrides cannot contain more than 128 variables"
	}
	result := make(contracts.DeploymentEnvOverrides, len(entries))
	for _, entry := range entries {
		if !environmentNamePattern.MatchString(entry.name) {
			return nil, "Invalid environment variable name \"" + entry.name + "\""
		}
		override, tooLarge, valid := normalizeEnvOverrideValue(entry.value)
		if tooLarge {
			return nil, "Environment variable \"" + entry.name + "\" is too large"
		}
		if !valid {
			return nil, "Invalid override for environment variable \"" + entry.name + "\""
		}
		result[entry.name] = override
	}
	if len(result) == 0 {
		return nil, ""
	}
	return result, ""
}

// Apply resolves secret references at the last possible
// moment; persisted state only ever contains references. Mirrors
// applyEnvironmentOverrides.
func Apply(
	base map[string]string,
	overrides contracts.DeploymentEnvOverrides,
) (map[string]string, error) {
	result := make(map[string]string, len(base)+len(overrides))
	for name, value := range base {
		result[name] = value
	}
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		override := overrides[name]
		switch override.Kind {
		case "remove":
			delete(result, name)
		case "literal":
			result[name] = override.Value
		default:
			// Anything that is not remove/literal is a secret reference, like
			// the TypeScript else branch.
			value, err := secretref.Read(override.SecretRef)
			if err != nil {
				return nil, err
			}
			result[name] = value
		}
	}
	return result, nil
}

// envOverrideEntries extracts the name/value pairs of an envOverrides body.
// It accepts any string-keyed map (the JSON-decoded map[string]any as well as
// the typed contracts.DeploymentEnvOverrides); everything else is not an
// object and is rejected, matching the TS Array.isArray / typeof checks.
func envOverrideEntries(value any) ([]envOverrideEntry, bool) {
	reflected := reflect.ValueOf(value)
	for reflected.Kind() == reflect.Pointer {
		if reflected.IsNil() {
			return nil, false
		}
		reflected = reflected.Elem()
	}
	if reflected.Kind() != reflect.Map || reflected.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	if reflected.IsNil() {
		return nil, true
	}
	keys := reflected.MapKeys()
	entries := make([]envOverrideEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, envOverrideEntry{name: key.String(), value: reflected.MapIndex(key).Interface()})
	}
	return entries, true
}

// normalizeEnvOverrideValue validates one raw override. It returns the
// normalised override, whether the literal was too large, and whether the
// override is valid at all.
func normalizeEnvOverrideValue(raw any) (contracts.DeploymentEnvOverride, bool, bool) {
	switch item := raw.(type) {
	case contracts.DeploymentEnvOverride:
		return normalizeTypedEnvOverride(item)
	case *contracts.DeploymentEnvOverride:
		if item == nil {
			return contracts.DeploymentEnvOverride{}, false, false
		}
		return normalizeTypedEnvOverride(*item)
	case map[string]any:
		return normalizeRawEnvOverride(item)
	default:
		return contracts.DeploymentEnvOverride{}, false, false
	}
}

// normalizeTypedEnvOverride validates an already-typed override.
func normalizeTypedEnvOverride(item contracts.DeploymentEnvOverride) (contracts.DeploymentEnvOverride, bool, bool) {
	switch item.Kind {
	case "remove":
		return contracts.DeploymentEnvOverride{Kind: "remove"}, false, true
	case "literal":
		if len(item.Value) > maxEnvOverrideLiteralBytes {
			return contracts.DeploymentEnvOverride{}, true, false
		}
		return contracts.DeploymentEnvOverride{Kind: "literal", Value: item.Value}, false, true
	case "secret":
		secretRef := strings.TrimSpace(item.SecretRef)
		if secretRef == "" {
			return contracts.DeploymentEnvOverride{}, false, false
		}
		return contracts.DeploymentEnvOverride{Kind: "secret", SecretRef: secretRef}, false, true
	default:
		return contracts.DeploymentEnvOverride{}, false, false
	}
}

// normalizeRawEnvOverride validates one JSON-decoded override object, applying
// the exact TypeScript field checks (kind/value/secretRef must be strings).
func normalizeRawEnvOverride(item map[string]any) (contracts.DeploymentEnvOverride, bool, bool) {
	kind, _ := item["kind"].(string)
	if kind == "remove" {
		return contracts.DeploymentEnvOverride{Kind: "remove"}, false, true
	}
	if value, ok := item["value"].(string); ok && kind == "literal" {
		if len(value) > maxEnvOverrideLiteralBytes {
			return contracts.DeploymentEnvOverride{}, true, false
		}
		return contracts.DeploymentEnvOverride{Kind: "literal", Value: value}, false, true
	}
	if secretRef, ok := item["secretRef"].(string); ok && kind == "secret" && strings.TrimSpace(secretRef) != "" {
		return contracts.DeploymentEnvOverride{Kind: "secret", SecretRef: strings.TrimSpace(secretRef)}, false, true
	}
	return contracts.DeploymentEnvOverride{}, false, false
}
