// Package architecture holds the repository-level guards that a unit test
// cannot see: the Docker build context, the Helm deployment topology, and the
// RBAC verbs the Kubernetes driver depends on at runtime.
//
// These assertions used to live in tests/architecture/*.test.ts, which were
// wired into `npm run check` through `vitest run tests` (see
// `git show da895eb^:package.json` and `:vitest.config.ts`). Commit da895eb
// deleted the whole TypeScript tree and nothing replaced them: until this
// package no Go test read `deploy/`, the Helm chart or `.dockerignore` at all.
//
// Everything here asserts on SOURCES rather than rendered output, so `go test`
// needs neither helm nor docker. `go test` also runs with the working directory
// set to this package directory, hence repoRoot below.
package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// repoRoot walks up from this package directory until it finds the repository
// root. `go test` sets the working directory to the package directory, so a
// relative path like ".dockerignore" would otherwise silently miss the file.
func repoRoot(t *testing.T) string {
	t.Helper()
	start, err := os.Getwd()
	if err != nil {
		t.Fatalf("resolving the working directory: %v", err)
	}
	for dir := start; ; {
		if isFile(filepath.Join(dir, "apps", "manager-go", "go.mod")) && isDirectory(filepath.Join(dir, "deploy")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("repository root not found above %s: expected a directory holding apps/manager-go/go.mod and deploy/", start)
		}
		dir = parent
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// readRepoFile reads a repository-relative file and fails the test with the
// relative path, which is what a reader needs to locate it.
func readRepoFile(t *testing.T, root, relative string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		t.Fatalf("reading %s: %v", relative, err)
	}
	// Git may check out repository text with CRLF on Windows. Source guards
	// compare logical lines, so normalize line endings before inspecting them.
	return strings.ReplaceAll(string(content), "\r\n", "\n")
}

// dockerignorePatterns returns the effective lines of a .dockerignore: blank
// lines and comments are not patterns.
func dockerignorePatterns(content string) []string {
	var patterns []string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		patterns = append(patterns, trimmed)
	}
	return patterns
}

// wholeContextCopy matches a COPY instruction whose source is the build-context
// root, with or without leading flags (`COPY --chown=x . /app`). The space after
// the dot keeps `COPY ./examples .` out of the match.
var wholeContextCopy = regexp.MustCompile(`(?mi)^\s*COPY\s+(?:--\S+\s+)*\.\s`)

// TestBuildContextExcludesNonRuntimeTrees restores the guard deleted with
// tests/architecture/image-build-context.test.ts. The two image builds use the
// repository root as their context (the Go modules need the local
// packages/go-contracts replace), so a tree that must not ship has to be named
// here.
func TestBuildContextExcludesNonRuntimeTrees(t *testing.T) {
	root := repoRoot(t)
	patterns := dockerignorePatterns(readRepoFile(t, root, ".dockerignore"))
	// `tests` is deliberately in this list although the directory does not
	// currently exist: .gitignore:45 still reserves tests/go-k8s/ for local
	// cluster material and deploy/helm/mcp-platform/.helmignore:6 still lists
	// tests/. Commit 8c036d8 removed the line when the directory vanished, so it
	// is asserted here (and commented in .dockerignore) to stop that recurring.
	for _, directory := range []string{"examples", "docs", "contracts", "scripts", "tests"} {
		if !slices.Contains(patterns, directory) {
			t.Errorf(".dockerignore must exclude %q from the Docker build context", directory)
		}
	}
}

// TestNoDockerfileCopiesTheWholeBuildContext keeps the second half of the
// deleted build-context suite: the ignore list is the safety net, but a
// Dockerfile that copies the whole context is the mistake it is there for.
func TestNoDockerfileCopiesTheWholeBuildContext(t *testing.T) {
	root := repoRoot(t)
	var dockerfiles []string
	for _, pattern := range []string{
		filepath.Join(root, "deploy", "docker", "Dockerfile*"),
		filepath.Join(root, "apps", "*", "Dockerfile"),
	} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatalf("globbing %s: %v", pattern, err)
		}
		dockerfiles = append(dockerfiles, matches...)
	}
	if len(dockerfiles) == 0 {
		t.Fatal("no Dockerfile found under deploy/docker/ or apps/*/: the guard would pass vacuously")
	}
	for _, path := range dockerfiles {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			relative = path
		}
		if match := wholeContextCopy.FindString(string(content)); match != "" {
			t.Errorf("%s copies the whole build context (%q): the image must name the trees it needs", relative, strings.TrimSpace(match))
		}
	}
}

// TestManagerIsPinnedToOneRecreateReplica restores the deployment-topology
// guard. The Manager owns desired state and runs the execution plane in-process
// (buildx, local processes, the Kubernetes driver) and it is the only writer of
// the state volume, so two replicas would race on that state and a rolling
// update would briefly run the old and new Manager against the same volume.
func TestManagerIsPinnedToOneRecreateReplica(t *testing.T) {
	root := repoRoot(t)
	var values struct {
		Manager struct {
			Replicas int `yaml:"replicas"`
		} `yaml:"manager"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, root, "deploy/helm/mcp-platform/values.yaml")), &values); err != nil {
		t.Fatalf("decoding values.yaml: %v", err)
	}
	if values.Manager.Replicas != 1 {
		t.Errorf("manager.replicas = %d, want 1: the Manager is a single-replica control+execution plane", values.Manager.Replicas)
	}

	// Helm renders the template, so this is the closest a source assertion gets:
	// the strategy block must be Recreate, not the default RollingUpdate.
	manager := readRepoFile(t, root, "deploy/helm/mcp-platform/templates/manager-deployment.yaml")
	if !regexp.MustCompile(`(?m)^\s*strategy:\s*\n\s+type:\s*Recreate\s*$`).MatchString(manager) {
		t.Error("manager-deployment.yaml must declare `strategy: {type: Recreate}`: a rolling update would run two Managers against one state volume")
	}
}

// TestChartDeclaresOnlyTheTwoWorkloadIdentities restores the identity half of
// the deleted topology suite: Manager and Gateway are the only workloads left,
// so the chart must not grow a third ServiceAccount (or a second Role).
func TestChartDeclaresOnlyTheTwoWorkloadIdentities(t *testing.T) {
	root := repoRoot(t)
	rbac := readRepoFile(t, root, "deploy/helm/mcp-platform/templates/rbac.yaml")
	if got := countTopLevelLines(rbac, "kind: ServiceAccount"); got != 2 {
		t.Errorf("rbac.yaml declares %d ServiceAccounts, want 2 (Manager and Gateway)", got)
	}
	if got := countTopLevelLines(rbac, "kind: Role"); got != 1 {
		t.Errorf("rbac.yaml declares %d Roles, want 1 (the Manager's)", got)
	}
}

// countTopLevelLines counts lines that are exactly want at column zero. The
// indentation matters: a RoleBinding's `roleRef.kind: Role` and its subjects'
// `kind: ServiceAccount` are indented, and counting them would make a chart
// with no Role look like one with two.
func countTopLevelLines(content, want string) int {
	count := 0
	for _, line := range strings.Split(content, "\n") {
		if line == want {
			count++
		}
	}
	return count
}

// rbacResource names one Kubernetes resource for RBAC purposes. The core API
// group is the empty string.
type rbacResource struct {
	apiGroup string
	resource string
}

// deleteCollectionResources maps each `DeleteCollection` call site the Manager
// is allowed to make to the resource its Role has to cover. The key is the
// client-go accessor name (which is the plural resource in CamelCase), so the
// mapping is mechanical; keeping it explicit means a new call site fails this
// test until someone decides which RBAC grant it needs, instead of silently
// deriving a resource name from a method name.
var deleteCollectionResources = map[string]rbacResource{
	// `KubernetesDriver.Remove` purges an instance's PVCs with
	// `PersistentVolumeClaims(ns).DeleteCollection(...)` when the caller asks
	// for storage to be reclaimed.
	"PersistentVolumeClaims": {apiGroup: "", resource: "persistentvolumeclaims"},
}

// TestHelmRoleGrantsDeleteCollectionForEveryCallSite is the guard that would
// have caught the bug another workstream is fixing: Kubernetes RBAC separates
// `delete` from `deletecollection`, so the Role granting `delete` on
// persistentvolumeclaims is not enough for the purge path above. The failure is
// invisible at scan time and only shows up on a live cluster, after the other
// objects of the instance have already been removed — the worst moment to learn
// that a verb is missing. So the verbs are checked against the call sites in the
// sources themselves: code is the source of truth for what RBAC must allow.
func TestHelmRoleGrantsDeleteCollectionForEveryCallSite(t *testing.T) {
	root := repoRoot(t)
	rules := helmRoleRules(t, root)

	callSites := deleteCollectionCallSites(t, filepath.Join(root, "apps", "manager-go", "internal", "runtime"))
	if len(callSites) == 0 {
		t.Fatal("no DeleteCollection call site found in internal/runtime: if the driver really stopped using Delete, this guard must be removed deliberately rather than left to go quiet")
	}
	for _, accessor := range slices.Sorted(maps.Keys(callSites)) {
		required, known := deleteCollectionResources[accessor]
		if !known {
			t.Errorf("DeleteCollection call site on %s has no RBAC mapping: add it to deleteCollectionResources", accessor)
			continue
		}
		if !ruleAllows(rules, required, "deletecollection") {
			t.Errorf("the Helm Role must grant \"deletecollection\" on %s (apiGroup %q): the Manager calls %s.DeleteCollection",
				required.resource, required.apiGroup, accessor)
		}
	}

	// The PVC purge is the call site this guard exists for. Asserting it again
	// without the derivation keeps the intent explicit: if the driver is ever
	// refactored the guard may go quiet, but the Role must still carry the verb
	// the Manager needs to actually reclaim storage.
	if !ruleAllows(rules, deleteCollectionResources["PersistentVolumeClaims"], "deletecollection") {
		t.Error("the Helm Role must grant \"deletecollection\" on persistentvolumeclaims: Kubernetes RBAC treats it as a separate verb from \"delete\"")
	}
}

// deleteCollectionCallSites parses the non-test Go sources below dir and returns
// the accessor name of every `<Accessor>(namespace).DeleteCollection(...)` call.
func deleteCollectionCallSites(t *testing.T, dir string) map[string]bool {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			entries = append(entries, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	fileSet := token.NewFileSet()
	sites := map[string]bool{}
	for _, name := range entries {
		file, err := parser.ParseFile(fileSet, name, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, isCall := node.(*ast.CallExpr)
			if !isCall {
				return true
			}
			method, isSelector := call.Fun.(*ast.SelectorExpr)
			if !isSelector || method.Sel.Name != "DeleteCollection" {
				return true
			}
			receiver, isCall := method.X.(*ast.CallExpr)
			if !isCall {
				return true
			}
			accessor, isSelector := receiver.Fun.(*ast.SelectorExpr)
			if !isSelector {
				return true
			}
			sites[accessor.Sel.Name] = true
			return true
		})
	}
	return sites
}

type roleRule struct {
	APIGroups []string `yaml:"apiGroups"`
	Resources []string `yaml:"resources"`
	Verbs     []string `yaml:"verbs"`
}

// helmRoleRules decodes just the `rules:` block of the chart's Role. The rest of
// rbac.yaml is Helm-templated (`{{ include "mcp-platform.fullname" . }}` is not
// valid YAML), but the rules themselves are plain YAML, so they are read as data
// rather than grepped as text. Exactly one such block must exist: the Role count
// above pins the number of Roles, and this pins their rules.
func helmRoleRules(t *testing.T, root string) []roleRule {
	t.Helper()
	content := readRepoFile(t, root, "deploy/helm/mcp-platform/templates/rbac.yaml")
	lines := strings.Split(content, "\n")
	start := -1
	for index, line := range lines {
		if line == "rules:" {
			if start >= 0 {
				t.Fatal("rbac.yaml has more than one top-level `rules:` block: this guard only reads the first")
			}
			start = index + 1
		}
	}
	if start < 0 {
		t.Fatal("rbac.yaml declares no top-level `rules:` block: the Role has no rules to check")
	}
	end := len(lines)
	for index := start; index < len(lines); index++ {
		line := lines[index]
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			end = index
			break
		}
	}
	var rules []roleRule
	if err := yaml.Unmarshal([]byte(strings.Join(lines[start:end], "\n")), &rules); err != nil {
		t.Fatalf("decoding the Role rules from rbac.yaml: %v", err)
	}
	if len(rules) == 0 {
		t.Fatal("the Role in rbac.yaml has no rules")
	}
	return rules
}

// ruleAllows reports whether some rule grants verb on the resource, in the
// resource's own API group.
func ruleAllows(rules []roleRule, want rbacResource, verb string) bool {
	for _, rule := range rules {
		if !slices.Contains(rule.APIGroups, want.apiGroup) || !slices.Contains(rule.Resources, want.resource) {
			continue
		}
		if slices.Contains(rule.Verbs, verb) {
			return true
		}
	}
	return false
}

// TestRuleAllowsDistinguishesVerbAndGroup keeps the live assertion above honest
// by exercising the matcher on the ruleset the chart carried before the fix: the
// exact pre-fix rule (persistentvolumeclaims with `delete` but not
// `deletecollection`) must not satisfy the requirement. Without this, a matcher
// that returned true for any resource match would let the guard pass whatever
// the chart said.
func TestRuleAllowsDistinguishesVerbAndGroup(t *testing.T) {
	pvc := deleteCollectionResources["PersistentVolumeClaims"]
	beforeTheFix := []roleRule{{
		APIGroups: []string{""},
		Resources: []string{"persistentvolumeclaims"},
		Verbs:     []string{"get", "list", "watch", "create", "update", "patch", "delete"},
	}}
	if ruleAllows(beforeTheFix, pvc, "deletecollection") {
		t.Error("a rule granting only `delete` must not satisfy the deletecollection requirement")
	}
	afterTheFix := append(slices.Clone(beforeTheFix), roleRule{
		APIGroups: []string{""},
		Resources: []string{"persistentvolumeclaims"},
		Verbs:     []string{"deletecollection"},
	})
	if !ruleAllows(afterTheFix, pvc, "deletecollection") {
		t.Error("a rule granting deletecollection on the resource must satisfy the requirement")
	}
	wrongGroup := []roleRule{{
		APIGroups: []string{"apps"},
		Resources: []string{"persistentvolumeclaims"},
		Verbs:     []string{"deletecollection"},
	}}
	if ruleAllows(wrongGroup, pvc, "deletecollection") {
		t.Error("a grant in another API group must not satisfy a core-group requirement")
	}
}
