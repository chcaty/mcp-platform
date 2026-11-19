package catalog

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
)

var ErrSkillChanged = errors.New("skill has changed; refresh the directory before reading its files")

func (s *Service) Skills(ctx context.Context) ([]skill.Record, error) {
	entries, err := s.Entries(ctx)
	if err != nil {
		return nil, err
	}
	result := []skill.Record{}
	for _, entry := range entries {
		result = append(result, entry.Skills...)
	}
	return result, nil
}

// ReadSkillFile reads only an indexed regular file at the scanned commit. It
// never reads the mutable working tree or follows a repository symlink.
func (s *Service) ReadSkillFile(ctx context.Context, id, commit, filename string) ([]byte, error) {
	if !fs.ValidPath(filename) || strings.Contains(filename, "\\") || !plumbing.IsHash(commit) {
		return nil, fs.ErrNotExist
	}
	records, err := s.Skills(ctx)
	if err != nil {
		return nil, err
	}
	var selected *skill.Record
	for i := range records {
		if records[i].Skill.ID == id {
			selected = &records[i]
			break
		}
	}
	if selected == nil {
		return nil, fs.ErrNotExist
	}
	var data []byte
	err = s.locks.RunContext(ctx, s.CheckoutDirectory(selected.Skill.RepoID), func() error {
		entry, err := s.Entry(ctx, selected.Skill.RepoID)
		if err != nil {
			return err
		}
		if entry == nil {
			return fs.ErrNotExist
		}
		var current *skill.Record
		for i := range entry.Skills {
			if entry.Skills[i].Skill.ID == id {
				current = &entry.Skills[i]
				break
			}
		}
		if current == nil {
			return fs.ErrNotExist
		}
		if current.Skill.Commit != commit {
			return ErrSkillChanged
		}
		allowed := false
		for _, file := range current.Files {
			if file.Path == filename && file.Size <= skill.MaxFileSize {
				allowed = true
				break
			}
		}
		if !allowed {
			return fs.ErrNotExist
		}
		repository, err := git.PlainOpen(s.CheckoutDirectory(current.Skill.RepoID))
		if err != nil {
			return err
		}
		object, err := repository.CommitObject(plumbing.NewHash(commit))
		if err != nil {
			return err
		}
		tree, err := object.Tree()
		if err != nil {
			return err
		}
		file, err := tree.File(path.Join(current.Skill.Path, filename))
		if err != nil {
			return fs.ErrNotExist
		}
		if file.Mode != filemode.Regular && file.Mode != filemode.Executable {
			return fs.ErrNotExist
		}
		if file.Size > skill.MaxFileSize {
			return fs.ErrPermission
		}
		reader, err := file.Reader()
		if err != nil {
			return err
		}
		defer reader.Close()
		data, err = io.ReadAll(io.LimitReader(reader, skill.MaxFileSize+1))
		return err
	})
	return data, err
}

// SkillSummaries excludes instruction bodies and resource inventories from lists.
func SkillSummaries(records []skill.Record) []contracts.Skill {
	result := make([]contracts.Skill, 0, len(records))
	for _, record := range records {
		result = append(result, record.Skill)
	}
	return result
}
