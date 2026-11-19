package skill

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalSkillVersionFollowsFilesAndRejectsChangedOrEscapingReferences(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "review")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: review\ndescription: Review code\n---\n# Review\n"), 0644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "guide.md")
	if err := os.WriteFile(file, []byte("first"), 0644); err != nil {
		t.Fatal(err)
	}
	read := func() Record {
		t.Helper()
		records, issues, err := Scan(t.Context(), root, "local", "")
		if err != nil || len(records) != 1 || len(issues) != 0 {
			t.Fatalf("scan=%+v issues=%+v err=%v", records, issues, err)
		}
		return records[0]
	}
	first := read()
	if first.Skill.Source != "local" {
		t.Fatalf("source=%s", first.Skill.Source)
	}
	if data, err := ReadLocalFile(t.Context(), root, first, first.Skill.Commit, "guide.md"); err != nil || string(data) != "first" {
		t.Fatalf("file=%q err=%v", data, err)
	}
	if err := os.WriteFile(file, []byte("second"), 0644); err != nil {
		t.Fatal(err)
	}
	second := read()
	if first.Skill.Commit == second.Skill.Commit {
		t.Fatal("changed reference did not update the revision")
	}
	if _, err := ReadLocalFile(t.Context(), root, first, first.Skill.Commit, "guide.md"); !errors.Is(err, ErrChanged) {
		t.Fatalf("changed file=%v", err)
	}
	if _, err := ReadLocalFile(t.Context(), root, second, first.Skill.Commit, "guide.md"); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale revision=%v", err)
	}
	if _, err := ReadLocalFile(t.Context(), root, second, second.Skill.Commit, "../SKILL.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("escape=%v", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "secret"), file); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLocalFile(t.Context(), root, second, second.Skill.Commit, "guide.md"); err == nil {
		t.Fatal("followed a replaced file outside the source root")
	}
}
