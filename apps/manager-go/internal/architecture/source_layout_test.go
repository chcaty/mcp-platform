package architecture

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Unit tests keep their source stem; package-wide fixtures, API contracts and
// integration tests declare their role explicitly. Pure test packages are valid.
func TestGoTestFilesHaveSourceOwner(t *testing.T) {
	root := repoRoot(t)
	for _, directory := range []string{"apps/manager-go", "apps/gateway-go", "packages"} {
		err := filepath.WalkDir(filepath.Join(root, directory), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				return nil
			}
			switch entry.Name() {
			case "testdata", "vendor", "node_modules", ".git", "dist":
				return filepath.SkipDir
			}
			files, err := os.ReadDir(path)
			if err != nil {
				return err
			}
			var sources, tests []string
			for _, file := range files {
				if file.IsDir() || !strings.HasSuffix(file.Name(), ".go") {
					continue
				}
				if stem, ok := strings.CutSuffix(file.Name(), "_test.go"); ok {
					tests = append(tests, stem)
				} else {
					sources = append(sources, strings.TrimSuffix(file.Name(), ".go"))
				}
			}
			if len(sources) == 0 {
				return nil
			}
			sort.Strings(sources)
			for _, test := range tests {
				if test == "test_helpers" || strings.HasPrefix(test, "test_helpers_") || strings.HasSuffix(test, "_fixture") || strings.HasSuffix(test, "_helpers") || strings.HasSuffix(test, "_integration") || strings.HasSuffix(test, "_contract") {
					continue
				}
				matched := false
				for _, source := range sources {
					if test == source || strings.HasPrefix(test, source+"_") {
						matched = true
						break
					}
				}
				if !matched {
					relative, _ := filepath.Rel(root, filepath.Join(path, test+"_test.go"))
					t.Errorf("%s: unit-test filename must start with its source stem, or explicitly identify a shared fixture, contract or integration test", filepath.ToSlash(relative))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
