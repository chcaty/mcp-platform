package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	"github.com/mcp-platform/manager/internal/skill"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestSkillRepositoryAPIUsesTheSyncedGitCommit(t *testing.T) {
	f := newAPIFixture(t, false)
	origin := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = origin
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Skill test", "GIT_AUTHOR_EMAIL=skill@example.test",
			"GIT_COMMITTER_NAME=Skill test", "GIT_COMMITTER_EMAIL=skill@example.test")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", output, err)
		}
	}
	git("init", "--quiet", "--initial-branch=main")
	if err := os.Mkdir(filepath.Join(origin, "review"), 0755); err != nil {
		t.Fatal(err)
	}
	document := filepath.Join(origin, "review", "SKILL.md")
	write := func(title string) {
		t.Helper()
		if err := os.WriteFile(document, []byte("---\nname: review\ndescription: Git review\n---\n# "+title+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "--quiet", "-m", title)
	}
	write("First")
	catalog := sourcecatalog.New(sourcecatalog.Options{Root: t.TempDir(), Store: docstore.NewFile(filepath.Join(t.TempDir(), "catalog.json"), sourcecatalog.DefaultDocument, sourcecatalog.NormalizeDocument)})
	f.configure(func(o *control.Options) { o.Catalog = catalog })
	spec := contracts.RepositorySpec{ID: "skills", Content: "skill", URL: origin, Auth: contracts.RepositoryAuthHTTPSToken, Ref: "main", Enabled: true}
	body, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	response := do(t, f.api, http.MethodPut, "/api/repositories/skills", string(body))
	if response.Code != http.StatusOK {
		t.Fatalf("register=%d %s", response.Code, response.Body.String())
	}
	response = do(t, f.api, http.MethodGet, "/api/skills", "")
	var listing contracts.SkillList
	if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil || len(listing.Items) != 1 {
		t.Fatalf("list=%s %v", response.Body.String(), err)
	}
	item := listing.Items[0]
	if item.Source != "repository" {
		t.Fatalf("source=%s", item.Source)
	}
	query := url.Values{"commit": {item.Commit}, "path": {"SKILL.md"}}
	response = do(t, f.api, http.MethodGet, "/api/skills/"+item.ID+"/file?"+query.Encode(), "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "# First") {
		t.Fatalf("file=%d %s", response.Code, response.Body.String())
	}
	write("Second")
	response = do(t, f.api, http.MethodPost, "/api/repositories/skills/sync", "")
	if response.Code != http.StatusOK {
		t.Fatalf("sync=%d %s", response.Code, response.Body.String())
	}
	response = do(t, f.api, http.MethodGet, "/api/skills/"+item.ID+"/file?"+query.Encode(), "")
	if response.Code != http.StatusConflict {
		t.Fatalf("stale file=%d %s", response.Code, response.Body.String())
	}
}

func TestLocalSkillUsesTheLocalSourceRoot(t *testing.T) {
	f := newAPIFixture(t, true)
	root := t.TempDir()
	dir := filepath.Join(root, "review")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: review\ndescription: Local review\n---\n# Local\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.configure(func(o *control.Options) {
		o.LocalSources = localhosting.New(localhosting.Options{Directory: root})
		o.Catalog = nil
	})
	response := do(t, f.api, http.MethodGet, "/api/skills", "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"source":"local"`) {
		t.Fatalf("local list=%d %s", response.Code, response.Body.String())
	}
	response = do(t, f.api, http.MethodGet, "/api/skills/"+skill.Key("local", "review"), "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "# Local") {
		t.Fatalf("local detail=%d %s", response.Code, response.Body.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: review\ndescription: Local review\n---\n# Updated\n"), 0644); err != nil {
		t.Fatal(err)
	}
	response = do(t, f.api, http.MethodGet, "/api/skills/"+skill.Key("local", "review")+"?refresh=true", "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "# Updated") {
		t.Fatalf("refreshed detail=%d %s", response.Code, response.Body.String())
	}
}

func TestSkillMetadataWarningsDoNotHideDirectoryOrFiles(t *testing.T) {
	f := newAPIFixture(t, true)
	root := t.TempDir()
	dir := filepath.Join(root, "claude-api")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	description := strings.Repeat("description ", 100)
	document := "---\nname: claude-api\ndescription: " + description + "\n---\n# Claude API\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(document), 0644); err != nil {
		t.Fatal(err)
	}
	f.configure(func(o *control.Options) {
		o.LocalSources = localhosting.New(localhosting.Options{Directory: root})
		o.Catalog = nil
	})
	response := do(t, f.api, http.MethodGet, "/api/skills?q=claude-api&refresh=true", "")
	var list contracts.SkillList
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || list.Total != 1 || len(list.Items) != 1 || len(list.Issues) != 1 {
		t.Fatalf("directory=%d %s", response.Code, response.Body.String())
	}
	// A plain YAML scalar drops trailing spaces, so compare to its parsed value.
	if list.Items[0].Description != strings.TrimSpace(description) {
		t.Fatal("description was truncated")
	}
	item := list.Items[0]
	response = do(t, f.api, http.MethodGet, "/api/skills/"+item.ID, "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "# Claude API") {
		t.Fatalf("detail=%d %s", response.Code, response.Body.String())
	}
	query := url.Values{"path": {"SKILL.md"}, "commit": {item.Commit}}
	response = do(t, f.api, http.MethodGet, "/api/skills/"+item.ID+"/file?"+query.Encode(), "")
	var file contracts.SkillFileContent
	if err := json.Unmarshal(response.Body.Bytes(), &file); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || file.Content != document {
		t.Fatalf("raw file=%d", response.Code)
	}
}

func TestSkillDirectoryListsSourcesAndProtectsModelBoundary(t *testing.T) {
	f := newAPIFixture(t, false)
	document := sourcecatalog.DefaultDocument()
	description := strings.Repeat("Review code. ", 100)
	for _, repo := range []string{"first", "second"} {
		spec := contracts.RepositorySpec{ID: repo, URL: "https://example.test/" + repo, Ref: "main", Enabled: true, Content: "skill"}
		document.Repositories[repo] = spec
		document.Checkouts[repo] = sourcecatalog.Entry{Spec: spec, Checkout: &contracts.RepositoryCheckout{Commit: strings.Repeat("a", 40)},
			Skills: []skill.Record{{Skill: contracts.Skill{ID: skill.Key(repo, "review"), Source: "repository", RepoID: repo, Path: "review", Commit: strings.Repeat("a", 40),
				Name: "review", Description: description}, Body: "# Review", Files: []contracts.SkillFile{{Path: "SKILL.md", Size: 40}}}}}
	}
	catalog := sourcecatalog.New(sourcecatalog.Options{Root: t.TempDir(), Store: docstore.NewFile("", func() sourcecatalog.Document { return document }, sourcecatalog.NormalizeDocument)})
	f.configure(func(o *control.Options) { o.Catalog = catalog })
	response := do(t, f.api, http.MethodGet, "/api/skills?q=review&repoId=first&limit=1", "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"total":1`) || strings.Contains(response.Body.String(), "# Review") {
		t.Fatalf("filtered list = %d %s", response.Code, response.Body.String())
	}
	var list contracts.SkillList
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Description != description || len(list.Issues) != 2 || list.Issues[0].Subdir == list.Issues[1].Subdir {
		t.Fatalf("repository warnings=%+v", list.Issues)
	}
	response = do(t, f.api, http.MethodGet, "/api/skills/"+skill.Key("second", "review"), "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "# Review") {
		t.Fatalf("detail = %d %s", response.Code, response.Body.String())
	}
	for _, path := range []string{"/api/skills", "/api/skills/" + skill.Key("first", "review"), "/api/skills/unknown/file?path=SKILL.md&commit=" + strings.Repeat("a", 40)} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request = request.WithContext(withManagementGrant(request.Context(), managementTestGrant([]string{"first"})))
		writer := httptest.NewRecorder()
		f.api.route.ServeHTTP(writer, request)
		if writer.Code != http.StatusForbidden {
			t.Fatalf("scoped model read %s: %d", path, writer.Code)
		}
	}
	for _, query := range []string{"limit=0", "offset=-1", "limit=1&limit=2", "refresh=1", "refresh=true&refresh=false"} {
		if response := do(t, f.api, http.MethodGet, "/api/skills?"+query, ""); response.Code != http.StatusBadRequest {
			t.Fatalf("invalid query %s: %d", query, response.Code)
		}
	}
	if response := do(t, f.api, http.MethodGet, "/api/skills/unknown?refresh=1", ""); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid detail refresh=%d", response.Code)
	}
}
