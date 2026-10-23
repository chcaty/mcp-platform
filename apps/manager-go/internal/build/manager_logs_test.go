package build

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReadLogSlice(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      newFakeCatalog(),
		LogDirectory: directory,
	})
	if err := os.WriteFile(filepath.Join(directory, "job-1.log"), []byte("one\n\n two \r\nthree\r\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	cases := []struct {
		name   string
		count  int
		mode   string
		offset int
		want   []string
	}{
		{"tail keeps the last lines", 2, "tail", 0, []string{" two ", "three"}},
		{"tail of zero keeps one line", 0, "tail", 0, []string{"three"}},
		{"tail of everything", 10, "tail", 0, []string{"one", " two ", "three"}},
		{"offset window", 1, "offset", 1, []string{" two "}},
		{"offset to the end", 5, "offset", 2, []string{"three"}},
		{"offset past the end", 5, "offset", 10, []string{}},
		{"offset with zero count", 0, "offset", 0, []string{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			slice, err := manager.ReadLogSlice(ctx, "job-1", testCase.count, testCase.mode, testCase.offset)
			if err != nil {
				t.Fatalf("ReadLogSlice() error = %v", err)
			}
			if slice.Total != 3 {
				t.Fatalf("total = %d, want 3", slice.Total)
			}
			if len(slice.Lines) != len(testCase.want) {
				t.Fatalf("lines = %v, want %v", slice.Lines, testCase.want)
			}
			for index, want := range testCase.want {
				if slice.Lines[index] != want {
					t.Fatalf("lines = %v, want %v", slice.Lines, testCase.want)
				}
			}
		})
	}

	lines, err := manager.ReadLog(ctx, "job-1", 2)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	if !reflect.DeepEqual(lines, []string{" two ", "three"}) {
		t.Fatalf("ReadLog() = %v, want the last two lines", lines)
	}

	missing, err := manager.ReadLogSlice(ctx, "missing", 5, "tail", 0)
	if err != nil {
		t.Fatalf("ReadLogSlice() on a missing file error = %v", err)
	}
	if len(missing.Lines) != 0 || missing.Total != 0 {
		t.Fatalf("missing log = %+v, want an empty page with total 0", missing)
	}
	missingLines, err := manager.ReadLog(ctx, "missing", 5)
	if err != nil {
		t.Fatalf("ReadLog() on a missing file error = %v", err)
	}
	if len(missingLines) != 0 {
		t.Fatalf("missing log lines = %v, want none", missingLines)
	}
}
