package mcpconformance

import (
	_ "embed"
	"encoding/json"
	"slices"
	"sync"
)

// RegistryCoverage reports scenario-name coverage against the pinned upstream
// registry. It is separate from frozen requirement coverage and says nothing
// about identical grading on every failure path.
type RegistryCoverage struct {
	Role       string   `json:"role"`
	Registered []string `json:"registered"`
	Missing    []string `json:"missing"`
	Complete   bool     `json:"complete"`
}

// This snapshot is exported by the official registry, independently of the
// Go implementation lists. Never derive the expected set from local coverage.
//
//go:embed testdata/upstream-registry.json
var upstreamRegistryData []byte

type registrySnapshot struct {
	Commit   string
	Roles    map[string][]string
	Versions map[string][]string
}

var upstreamRegistry = sync.OnceValues(func() (registrySnapshot, error) {
	var registry registrySnapshot
	err := json.Unmarshal(upstreamRegistryData, &registry)
	return registry, err
})

func RegisteredCoverage(role string) (RegistryCoverage, bool) {
	registry, err := upstreamRegistry()
	if err != nil {
		return RegistryCoverage{}, false
	}
	registered, known := registry.Roles[role]
	if !known {
		return RegistryCoverage{}, false
	}
	names := slices.Clone(registered)
	var ported []string
	mark := func(name string) {
		if !slices.Contains(ported, name) {
			ported = append(ported, name)
		}
	}
	switch role {
	case "server":
		for _, name := range implementedServerScenarios {
			mark(name)
		}
		for _, item := range frozenUnscored2026 {
			if item.Leg == "server" {
				if item.Implemented {
					mark(item.Scenario)
				}
			}
		}
		for _, name := range []string{"server-session-lifecycle", "server-sse-polling", "sep-2640-skills-directory", "sep-2640-skills-enumeration", "sep-2640-skills-manifest"} {
			mark(name)
		}
	case "client":
		for _, name := range ClientScenarioNames() {
			mark(name)
		}
	case "authorization-server":
		for _, name := range []string{"authorization-server-metadata-endpoint", "authorization-code-grant", "dpop"} {
			mark(name)
		}
	default:
		return RegistryCoverage{}, false
	}
	slices.Sort(names)
	missing := []string{}
	for _, name := range names {
		if !slices.Contains(ported, name) {
			missing = append(missing, name)
		}
	}
	return RegistryCoverage{Role: role, Registered: names, Missing: missing, Complete: len(missing) == 0}, true
}

// ScenarioApplicable checks the pinned upstream version tags. Unknown names
// and unsupported revisions fail closed. Extensions apply to dated revisions.
func ScenarioApplicable(role, name, version string) bool {
	registry, err := upstreamRegistry()
	if err != nil || !slices.Contains(registry.Roles[role], name) {
		return false
	}
	if !slices.Contains([]string{"2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28", "draft"}, version) {
		return false
	}
	tags := registry.Versions[name]
	return slices.Contains(tags, version) || slices.Contains(tags, "extension")
}
