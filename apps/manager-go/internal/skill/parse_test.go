package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanPreservesLongDescriptions(t *testing.T) {
	for _, commit := range []string{"", strings.Repeat("a", 40)} {
		name := "local"
		if commit != "" {
			name = "repository"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "claude-api")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			description := strings.Repeat("说明", 520)
			data := []byte(fmt.Sprintf("---\nname: claude-api\ndescription: %q\n---\n# API reference\n", description))
			if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), data, 0644); err != nil {
				t.Fatal(err)
			}
			records, issues, err := Scan(t.Context(), root, "skills", commit)
			if err != nil || len(records) != 1 {
				t.Fatalf("records=%d issues=%v err=%v", len(records), issues, err)
			}
			if records[0].Skill.Description != description || records[0].Body != "# API reference\n" {
				t.Fatal("instructions or description were truncated")
			}
			if len(issues) != 1 || !strings.Contains(issues[0].Message, "1040") {
				t.Fatalf("metadata warnings=%v", issues)
			}
			if commit == "" {
				got, err := ReadLocalFile(t.Context(), root, records[0], records[0].Skill.Commit, "SKILL.md")
				if err != nil || string(got) != string(data) {
					t.Fatalf("raw file changed: %v", err)
				}
			}
		})
	}
}

func TestMetadataWarningsPreserveReadableSkills(t *testing.T) {
	for _, test := range []struct {
		name, description, compatibility string
		warnings                         int
	}{
		{"normal", "Read API docs", "", 0},
		{"empty description", "", "", 1},
		{"blank description", "   ", "", 1},
		{"description at limit", strings.Repeat("读", 1024), "", 0},
		{"description above limit", strings.Repeat("读", 1025), "", 1},
		{"compatibility above limit", "Read API docs", strings.Repeat("a", 501), 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := fmt.Sprintf("---\nname: review\ndescription: %q\ncompatibility: %q\n---\n# Instructions", test.description, test.compatibility)
			value, body, err := Parse([]byte(data), "review")
			if err != nil {
				t.Fatal(err)
			}
			if value.Description != test.description || value.Compatibility != test.compatibility || body != "# Instructions" {
				t.Fatal("metadata or instructions were changed")
			}
			if issues := MetadataIssues(value); len(issues) != test.warnings {
				t.Fatalf("warnings=%v, want %d", issues, test.warnings)
			}
		})
	}
}
