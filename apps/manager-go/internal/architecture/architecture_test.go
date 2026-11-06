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
// the deleted topology suite. Manager uses one Role in the runtime namespace
// and a narrower Role in the platform namespace under the same identity.
func TestChartDeclaresOnlyTheTwoWorkloadIdentities(t *testing.T) {
	root := repoRoot(t)
	rbac := readRepoFile(t, root, "deploy/helm/mcp-platform/templates/rbac.yaml")
	if got := countTopLevelLines(rbac, "kind: ServiceAccount"); got != 2 {
		t.Errorf("rbac.yaml declares %d ServiceAccounts, want 2 (Manager and Gateway)", got)
	}
	if got := countTopLevelLines(rbac, "kind: Role"); got != 2 {
		t.Errorf("rbac.yaml declares %d Roles, want 2 (runtime and Gateway status)", got)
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
	rules := helmRoleRules(t, root, "manager")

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
	APIGroups     []string `yaml:"apiGroups"`
	Resources     []string `yaml:"resources"`
	ResourceNames []string `yaml:"resourceNames"`
	Verbs         []string `yaml:"verbs"`
}

// Only the rules are plain YAML. Select the Role document by name so runtime
// grants cannot accidentally satisfy the platform Role's assertions or vice versa.
func helmRoleRules(t *testing.T, root, suffix string) []roleRule {
	t.Helper()
	content := readRepoFile(t, root, "deploy/helm/mcp-platform/templates/rbac.yaml")
	name := `  name: {{ include "mcp-platform.fullname" . }}-` + suffix
	for doc := range strings.SplitSeq(content, "\n---\n") {
		if countTopLevelLines(doc, "kind: Role") != 1 || !slices.Contains(strings.Split(doc, "\n"), name) {
			continue
		}
		_, block, ok := strings.Cut(doc, "\nrules:\n")
		var rules []roleRule
		if !ok {
			t.Fatalf("Role %s has no rules block", suffix)
		}
		if err := yaml.Unmarshal([]byte(block), &rules); err != nil || len(rules) == 0 {
			t.Fatalf("read Role %s rules: %v (count %d)", suffix, err, len(rules))
		}
		return rules
	}
	t.Fatalf("missing Helm Role %s", suffix)
	return nil
}

func TestGatewayStatusRoleOnlyReadsReleaseServiceAndEndpointSlices(t *testing.T) {
	rules := helmRoleRules(t, repoRoot(t), "gateway-status")
	if len(rules) != 2 {
		t.Fatalf("Gateway status Role has %d rules, want 2", len(rules))
	}
	has := func(group, resource, verb string, names ...string) bool {
		return slices.ContainsFunc(rules, func(rule roleRule) bool {
			return slices.Equal(rule.APIGroups, []string{group}) && slices.Equal(rule.Resources, []string{resource}) &&
				slices.Equal(rule.Verbs, []string{verb}) && slices.Equal(rule.ResourceNames, names)
		})
	}
	if !has("", "services", "get", `{{ include "mcp-platform.fullname" . }}-gateway`) || !has("discovery.k8s.io", "endpointslices", "list") {
		t.Errorf("unexpected Gateway status Role permissions: %+v", rules)
	}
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
