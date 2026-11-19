package catalog

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestSkillRepositorySnapshotLifecycle(t *testing.T) {
	origin := t.TempDir()
	gitCommand(t, origin, "init", "--quiet", "--initial-branch=main")
	testfiles.Write(t, origin, ".agents/skills/review/SKILL.md", "---\nname: review\ndescription: Review code\n---\n# First\n")
	testfiles.Write(t, origin, ".agents/skills/review/references/guide.md", "first guide")
	testfiles.Write(t, origin, "outside.txt", "private")
	testfiles.Write(t, origin, "svc/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, origin, "svc/mcp.yaml", "id: svc\nruntime:\n  port: 8080\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "initial")
	state := filepath.Join(t.TempDir(), "catalog.json")
	checkouts := t.TempDir()
	newService := func() *Service {
		return New(Options{Root: checkouts, Store: docstore.NewFile(state, DefaultDocument, NormalizeDocument)})
	}
	service := newService()
	spec := contracts.RepositorySpec{ID: "repo", URL: origin, Auth: contracts.RepositoryAuthHTTPSToken, Ref: "main", Enabled: true, Content: "both",
		MCPSelection: &contracts.MCPSelection{MCPIDs: []string{"svc"}}}
	view, err := service.Put(t.Context(), spec)
	if err != nil || view.Checkout.Error != "" || len(view.Checkout.Skills) != 1 || len(view.Checkout.Mcps) != 1 {
		t.Fatalf("mixed repository: %+v, %v", view, err)
	}
	item := view.Checkout.Skills[0]
	testfiles.Write(t, service.CheckoutDirectory("repo"), ".agents/skills/review/references/guide.md", "mutable checkout")
	data, err := service.ReadSkillFile(t.Context(), item.ID, item.Commit, "references/guide.md")
	if err != nil || string(data) != "first guide" {
		t.Fatalf("committed file = %q, %v", data, err)
	}
	for _, name := range []string{"../outside.txt", "/etc/passwd", "references/../../../../outside.txt", "missing"} {
		if _, err := service.ReadSkillFile(t.Context(), item.ID, item.Commit, name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("read %s = %v", name, err)
		}
	}
	if _, err := service.ReadSkillFile(t.Context(), item.ID, strings.Repeat("f", 40), "SKILL.md"); !errors.Is(err, ErrSkillChanged) {
		t.Fatalf("stale commit = %v", err)
	}
	// Reopen the actual durable catalog, then sync a changed document.
	service = newService()
	records, err := service.Skills(t.Context())
	if err != nil || len(records) != 1 || !strings.Contains(records[0].Body, "First") {
		t.Fatalf("restored = %+v, %v", records, err)
	}
	testfiles.Write(t, origin, ".agents/skills/review/SKILL.md", "---\nname: review\ndescription: Review code\n---\n# Second\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "updated")
	if err := service.Sync(t.Context(), []string{"repo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReadSkillFile(t.Context(), item.ID, item.Commit, "SKILL.md"); !errors.Is(err, ErrSkillChanged) {
		t.Fatalf("updated file = %v", err)
	}
	if err := os.RemoveAll(filepath.Join(origin, ".agents")); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "remove")
	if err := service.Sync(t.Context(), []string{"repo"}); err != nil {
		t.Fatal(err)
	}
	if records, err := service.Skills(t.Context()); err != nil || len(records) != 0 {
		t.Fatalf("deleted = %+v, %v", records, err)
	}
	spec.Content, spec.MCPSelection = "skill", nil
	view, err = service.Put(t.Context(), spec)
	if err != nil || len(view.Checkout.Mcps) != 0 {
		t.Fatalf("skill-only repository scanned MCPs: %+v, %v", view, err)
	}
}
