package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanFindsHiddenSkillsAndIsolatesInvalidEntries(t *testing.T) {
	root := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		filename := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(".agents/skills/review/SKILL.md", "---\nname: review\ndescription: Review Go code\nmetadata:\n  team: engineering\n---\n# Review\nRead references/guide.md\n")
	write(".agents/skills/review/references/guide.md", "guide")
	write("broken/SKILL.md", "---\nname: INVALID\n---\nbroken")
	write("node_modules/ignored/SKILL.md", "---\nname: ignored\ndescription: skip\n---\n")
	if err := os.Symlink(filepath.Join(root, ".agents/skills/review"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	records, issues, err := Scan(t.Context(), root, "repo", strings.Repeat("a", 40))
	if err != nil || len(records) != 1 || len(issues) != 1 {
		t.Fatalf("scan = %+v, %+v, %v", records, issues, err)
	}
	if records[0].Skill.Path != ".agents/skills/review" || len(records[0].Files) != 2 || !strings.Contains(records[0].Body, "# Review") {
		t.Fatalf("unexpected skill: %+v", records[0])
	}
	if Key("a", "review") == Key("b", "review") {
		t.Fatal("same-name skills share an identity")
	}
}

func TestParseRejectsInvalidFrontmatter(t *testing.T) {
	for _, data := range []string{
		"# no frontmatter", "---\nname: review\n", "---\nname: review\nname: other\ndescription: text\n---\n",
		"---\nname: other\ndescription: text\n---\n", "---\nname: review\ndescription: ''\n---\n",
		"---\nname: review\ndescription: text\ncompatibility: " + strings.Repeat("a", 501) + "\n---\n",
	} {
		if _, _, err := Parse([]byte(data), "review"); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
}
