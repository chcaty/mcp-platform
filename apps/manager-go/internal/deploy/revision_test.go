package deploy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func TestRollbackRestoresPersistedFullUnresolvedRevision(t *testing.T) {
	t.Setenv("REVISION_TEST_TOKEN", "do-not-persist-this-secret")
	path := filepath.Join(t.TempDir(), "deployments.json")
	catalog := dmSingleEndpointCatalog()
	entry := catalog.mcps["repo\x00weather"]
	entry.Commit = "manifest-a"
	entry.Runtime = contracts.McpRuntimeSpec{Port: 8000, McpPath: "/old", Env: map[string]string{"BASE": "old"}, Docker: &contracts.McpDockerRuntime{Resources: &contracts.McpDockerResources{CPUs: 1, Memory: "256m"}, Volumes: map[string]contracts.McpVolumeSpec{"data": {Path: "/data", Size: "1Gi"}}}}
	entry.Endpoints = []contracts.McpEndpoint{{ID: "weather", Path: "/old"}}
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/old", Digest: testfixture.Digest("a")}}
	options := func(options *Options) {
		options.Store = docstore.NewFile(path, DefaultDocument, NormalizeDocument)
	}
	m := newDMTestManager(t, catalog, driver, options)
	overrides := contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "secret", SecretRef: "env:REVISION_TEST_TOKEN"}, "LITERAL": {Kind: "literal", Value: "old"}}
	first, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v1", EnvOverrides: overrides})
	if err != nil {
		t.Fatal(err)
	}
	if got := driver.inputs()[0].Runtime.Env["TOKEN"]; got != "do-not-persist-this-secret" {
		t.Fatalf("driver token = %q", got)
	}
	entry.Commit = "manifest-b"
	entry.Runtime = contracts.McpRuntimeSpec{Port: 9000, McpPath: "/new", Env: map[string]string{"BASE": "new"}, Docker: &contracts.McpDockerRuntime{Resources: &contracts.McpDockerResources{CPUs: 2, Memory: "1g"}}}
	entry.Endpoints = []contracts.McpEndpoint{{ID: "weather", Path: "/new"}}
	driver.deployResult.Digest = testfixture.Digest("b")
	second, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v2"})
	if err != nil {
		t.Fatal(err)
	}
	if second.PreviousRevision == nil || !reflect.DeepEqual(second.PreviousRevision, revisionFor(*first)) {
		t.Fatalf("previous revision = %+v", second.PreviousRevision)
	}
	if _, err := m.Retry(t.Context(), "weather"); err != nil {
		t.Fatal(err)
	}
	retried := deploymentRecord(t, m)
	if !reflect.DeepEqual(retried.PreviousRevision, second.PreviousRevision) {
		t.Fatal("retry replaced previous revision")
	}
	calls := driver.inputs()
	if calls[len(calls)-1].Image != "registry.local/weather@"+testfixture.Digest("b") {
		t.Fatalf("retry used mutable tag: %s", calls[len(calls)-1].Image)
	}
	// Reload from the durable store so a memory-only revision cannot pass.
	m = newDMTestManager(t, catalog, driver, options)
	driver.deployResult.Digest = testfixture.Digest("a")
	rolled, err := m.Rollback(t.Context(), "weather")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(revisionFor(*rolled), revisionFor(*first)) {
		t.Fatalf("rollback = %+v, want %+v", revisionFor(*rolled), revisionFor(*first))
	}
	calls = driver.inputs()
	last := calls[len(calls)-1]
	if last.Image != "registry.local/weather@"+testfixture.Digest("a") || last.Runtime.Env["TOKEN"] != "do-not-persist-this-secret" {
		t.Fatalf("rollback input = %+v", last)
	}
	if rolled.PreviousRevision == nil || !reflect.DeepEqual(rolled.PreviousRevision, revisionFor(*second)) {
		t.Fatal("rollback did not preserve roll-forward revision")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "do-not-persist-this-secret") || !strings.Contains(string(raw), "env:REVISION_TEST_TOKEN") {
		t.Fatalf("secret persistence boundary violated: %s", raw)
	}
	driver.deployResult.Digest = testfixture.Digest("b")
	forward, err := m.Rollback(t.Context(), "weather")
	if err != nil || !reflect.DeepEqual(revisionFor(*forward), revisionFor(*second)) {
		t.Fatalf("roll-forward = %+v, %v", forward, err)
	}
}

func TestLegacyRollbackDoesNotReuseCurrentDigest(t *testing.T) {
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/mcp", Digest: testfixture.Digest("b")}}
	m := observeTestManager(t, driver)
	_, err := m.store.Mutate(t.Context(), func(doc *Document) error {
		d := doc.Deployments["weather"]
		d.PreviousRevision = nil
		d.PreviousImage = "registry.local/weather:legacy"
		d.ReleaseID = "current-release"
		doc.Deployments["weather"] = d
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	driver.deployResult.Digest = ""
	d, err := m.Rollback(t.Context(), "weather")
	if err != nil {
		t.Fatal(err)
	}
	inputs := driver.inputs()
	last := inputs[len(inputs)-1]
	if last.Image != "registry.local/weather:legacy" || d.Digest != "" || d.ReleaseID != "" {
		t.Fatalf("legacy rollback inherited wrong digest: %+v, %+v", last, d)
	}
	lines, err := os.ReadFile(filepath.Join(m.logDirectory, "weather.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lines), "legacy rollback") {
		t.Fatalf("legacy limitation was not logged: %v", lines)
	}
}

func TestReleaseProvenanceSurvivesRecoveryAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deployments.json")
	const legacy = `{"version":1,"deployments":{"weather":{
		"id":"weather","repoId":"repo","mcpId":"weather","state":"healthy","driver":"docker",
		"image":"registry.local/weather:v2","releaseId":"release-two","runtime":{"port":8002},
		"previousImage":"registry.local/weather:v1","previousRevision":{"repoId":"repo","mcpId":"weather",
		"image":"registry.local/weather:v1","releaseId":"release-one","runtime":{"port":8001}}
	}}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	options := func(options *Options) {
		options.Store = docstore.NewFile(path, DefaultDocument, NormalizeDocument)
	}
	driver := &dmFakeDriver{deployErr: errors.New("retry readiness failure")}
	manager := newDMTestManager(t, newDMFakeCatalog(), driver, options)
	check := func(d *contracts.Deployment, err error, current, previous string) {
		t.Helper()
		if err != nil || d == nil || d.ReleaseID != current || d.PreviousRevision == nil || d.PreviousRevision.ReleaseID != previous {
			t.Fatalf("want release IDs %q/%q, got %+v, %v", current, previous, d, err)
		}
	}
	retried, err := manager.Retry(t.Context(), "weather")
	check(retried, err, "release-two", "release-one")
	if retried.State != contracts.DeploymentError {
		t.Fatalf("retry state = %s", retried.State)
	}
	driver.deployErr = nil
	driver.deployResult = runtime.DeployResult{InternalURL: "http://live/mcp"}
	manager = newDMTestManager(t, dmSingleEndpointCatalog(), driver, options)
	if err := manager.PrepareRecovery(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RestoreDesiredState(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(deploymentRecord(t, manager), nil, "release-two", "release-one")
	rolled, err := manager.Rollback(t.Context(), "weather")
	check(rolled, err, "release-one", "release-two")
	if rolled.Runtime == nil || rolled.Runtime.Port != 8001 {
		t.Fatal("rollback lost the original runtime")
	}
	forward, err := manager.Rollback(t.Context(), "weather")
	check(forward, err, "release-two", "release-one")
	deployed, err := manager.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v3"})
	check(deployed, err, "", "release-two")
	if deployed.State != contracts.DeploymentHealthy {
		t.Fatalf("tag deployment state = %s", deployed.State)
	}
}

func TestRollbackRejectsDifferentServiceRevision(t *testing.T) {
	for _, field := range []string{"repo", "mcp"} {
		t.Run(field, func(t *testing.T) {
			driver := &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/mcp"}}
			m := observeTestManager(t, driver)
			_, err := m.store.Mutate(t.Context(), func(doc *Document) error {
				d := doc.Deployments["weather"]
				d.PreviousRevision = revisionFor(d)
				if field == "repo" {
					d.PreviousRevision.RepoID = "other"
				} else {
					d.PreviousRevision.McpID = "other"
				}
				doc.Deployments["weather"] = d
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			before := m.store.Get()
			calls, _ := driver.calls()
			if _, err := m.Rollback(t.Context(), "weather"); err != nil {
				t.Fatal(err)
			}
			afterCalls, _ := driver.calls()
			if afterCalls != calls || !reflect.DeepEqual(before, m.store.Get()) {
				t.Fatal("rejected rollback mutated deployment")
			}
		})
	}
}

func TestFailedRedeployRetainsLastRollbackRevision(t *testing.T) {
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/mcp", Digest: testfixture.Digest("a")}}
	m := observeTestManager(t, driver)
	original := revisionFor(*deploymentRecord(t, m))
	driver.deployErr = errors.New("readiness failure")
	for _, tag := range []string{"v2", "v3"} {
		failed, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: tag})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(failed.PreviousRevision, original) || failed.PreviousImage != original.Image {
			t.Fatalf("failed deployment lost rollback: %+v", failed)
		}
	}
}

func TestRevisionJSONRoundTripIsNonrecursive(t *testing.T) {
	runtime := contracts.McpRuntimeSpec{Port: 8080}
	d := contracts.Deployment{ID: "weather", RepoID: "repo", McpID: "weather", Image: "repo:v2", Runtime: &runtime, ManifestCommit: "manifest-new", PreviousRevision: &contracts.DeploymentRevision{RepoID: "repo", McpID: "weather", Image: "repo:v1", Digest: testfixture.Digest("a"), ManifestCommit: "manifest-old", Runtime: &runtime}}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var decoded contracts.Deployment
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, d) || strings.Count(string(raw), "previousRevision") != 1 {
		t.Fatalf("revision JSON changed: %s", raw)
	}
}

func TestReusedDeploymentIDDoesNotRetainOtherServiceHistory(t *testing.T) {
	for _, field := range []string{"repo", "mcp"} {
		t.Run(field, func(t *testing.T) {
			catalog := dmSingleEndpointCatalog()
			other := *catalog.mcps["repo\x00weather"]
			if field == "repo" {
				other.RepoID = "other"
			} else {
				other.ID = "other"
			}
			catalog.mcps[other.RepoID+"\x00"+other.ID] = &other
			driver := &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/mcp"}}
			m := newDMTestManager(t, catalog, driver)
			if _, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", DeployID: "reused", Tag: "a", EnvOverrides: contracts.DeploymentEnvOverrides{"PRIVATE": {Kind: "literal", Value: "service-a-private"}}}); err != nil {
				t.Fatal(err)
			}
			b, err := m.Deploy(t.Context(), Request{RepoID: other.RepoID, McpID: other.ID, DeployID: "reused", Tag: "b"})
			if err != nil {
				t.Fatal(err)
			}
			if b.PreviousRevision != nil || b.PreviousImage != "" {
				t.Fatalf("cross-service history retained: %+v", b)
			}
			raw, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "service-a-private") {
				t.Fatalf("private history leaked: %s", raw)
			}
			before, _ := driver.calls()
			if _, err := m.Rollback(t.Context(), "reused"); err != nil {
				t.Fatal(err)
			}
			after, _ := driver.calls()
			if after != before {
				t.Fatal("legacy image fallback restored previous service")
			}
		})
	}
}

func TestMismatchedPersistedHistoryIsRedactedFromEveryRead(t *testing.T) {
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/mcp"}}
	m := observeTestManager(t, driver)
	_, err := m.store.Mutate(t.Context(), func(doc *Document) error {
		d := doc.Deployments["weather"]
		d.PreviousRevision = revisionFor(d)
		d.PreviousRevision.RepoID = "other-repo"
		d.PreviousRevision.EnvOverrides = contracts.DeploymentEnvOverrides{"PRIVATE": {Kind: "literal", Value: "other-service-private"}}
		d.PreviousImage = "other-image:v1"
		doc.Deployments["weather"] = d
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	original := m.store.Get()
	check := func(name string, d *contracts.Deployment, err error) {
		t.Helper()
		if err != nil || d == nil {
			t.Fatalf("%s = %+v, %v", name, d, err)
		}
		if d.PreviousRevision != nil || d.PreviousImage != "" {
			t.Fatalf("%s leaked cross-service history: %+v", name, d)
		}
	}
	d, err := m.Get(t.Context(), "weather")
	check("get", d, err)
	d, err = m.FindByServerID(t.Context(), "weather")
	check("find", d, err)
	for _, read := range []struct {
		name string
		fn   func() ([]contracts.Deployment, error)
	}{
		{"list", func() ([]contracts.Deployment, error) { return m.List(t.Context()) }},
		{"page", func() ([]contracts.Deployment, error) { return m.ListPage(t.Context(), "repo", "weather", 10, 0, nil) }},
		{"current", func() ([]contracts.Deployment, error) {
			return m.CurrentForService(t.Context(), "repo", "weather", nil)
		}},
	} {
		rows, err := read.fn()
		if len(rows) != 1 {
			t.Fatalf("%s returned %d rows, %v", read.name, len(rows), err)
		}
		check(read.name, &rows[0], err)
	}
	if !reflect.DeepEqual(original, m.store.Get()) {
		t.Fatal("read-path sanitization mutated source state")
	}
	normalized := NormalizeDocument(m.store.Get()).Deployments["weather"]
	check("normalized", &normalized, nil)
}
