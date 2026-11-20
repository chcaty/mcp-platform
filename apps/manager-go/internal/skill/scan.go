package skill

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/mcp-platform/contracts"
)

// Record keeps the last successfully scanned instructions alongside their index.
type Record struct {
	Skill   contracts.Skill       `json:"skill"`
	Body    string                `json:"body"`
	Files   []contracts.SkillFile `json:"files"`
	Digests map[string]string     `json:"digests,omitempty"`
}

func CloneRecords(records []Record) []Record {
	result := slices.Clone(records)
	for i := range result {
		result[i].Skill.Metadata = maps.Clone(result[i].Skill.Metadata)
		result[i].Files = slices.Clone(result[i].Files)
		result[i].Digests = maps.Clone(result[i].Digests)
	}
	return result
}

func Key(repoID, directory string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(repoID + "\x00" + directory))
}

func skipDirectory(name string) bool {
	switch name {
	case ".git", ".venv", "venv", "node_modules", "__pycache__", ".cache":
		return true
	}
	return false
}

func Scan(ctx context.Context, root, repoID, commit string) ([]Record, []contracts.RepositoryScanIssue, error) {
	records := []Record{}
	issues := []contracts.RepositoryScanIssue{}
	err := filepath.WalkDir(root, func(filename string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && skipDirectory(entry.Name()) {
			return filepath.SkipDir
		}
		if entry.Name() != "SKILL.md" || !entry.Type().IsRegular() {
			return nil
		}
		directory, err := filepath.Rel(root, filepath.Dir(filename))
		if err != nil {
			return err
		}
		directory = filepath.ToSlash(directory)
		record, err := scanDirectory(ctx, filename, directory)
		if err == nil && commit == "" {
			err = pinLocal(filepath.Dir(filename), &record)
		}
		if err != nil {
			issues = append(issues, contracts.RepositoryScanIssue{Subdir: filepath.ToSlash(filepath.Join(directory, "SKILL.md")), Message: err.Error()})
			return nil
		}
		record.Skill.ID, record.Skill.RepoID, record.Skill.Path = Key(repoID, directory), repoID, directory
		if commit == "" {
			record.Skill.Source = "local"
		} else {
			record.Skill.Source, record.Skill.Commit = "repository", commit
		}
		issues = append(issues, MetadataIssues(record.Skill)...)
		records = append(records, record)
		return nil
	})
	return records, issues, err
}

func scanDirectory(ctx context.Context, filename, directory string) (Record, error) {
	record := Record{Files: []contracts.SkillFile{}}
	data, err := ReadFile(filename)
	if err != nil {
		return record, err
	}
	record.Skill, record.Body, err = Parse(data, directory)
	if err != nil {
		return record, err
	}
	root := filepath.Dir(filename)
	err = filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && skipDirectory(entry.Name()) {
			return filepath.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		if len(record.Files) >= 1000 {
			return fmt.Errorf("skill directory exceeds 1000 files")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		record.Files = append(record.Files, contracts.SkillFile{Path: filepath.ToSlash(relative), Size: info.Size()})
		return nil
	})
	return record, err
}

func ReadFile(filename string) ([]byte, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFileSize {
		return nil, fmt.Errorf("file must be regular and at most 1 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxFileSize+1))
	if len(data) > MaxFileSize {
		return nil, fmt.Errorf("file exceeds 1 MiB")
	}
	return data, err
}
