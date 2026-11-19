package skill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var ErrChanged = errors.New("skill has changed; refresh the directory before reading its files")

func pinLocal(directory string, record *Record) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	hash := sha256.New()
	record.Digests = map[string]string{}
	for _, file := range record.Files {
		_, _ = io.WriteString(hash, file.Path+"\x00"+strconv.FormatInt(file.Size, 10)+"\x00")
		if file.Size > MaxFileSize {
			continue
		}
		data, err := readLocal(root, file.Path)
		if err != nil {
			return err
		}
		if file.Path == "SKILL.md" {
			metadata, body, err := Parse(data, ".")
			if err != nil {
				return err
			}
			if metadata.Name != record.Skill.Name || body != record.Body {
				return ErrChanged
			}
			record.Skill = metadata
		}
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		record.Digests[file.Path] = digest
		_, _ = io.WriteString(hash, digest+"\x00")
	}
	record.Skill.Commit = "local-" + hex.EncodeToString(hash.Sum(nil))
	return nil
}

func readLocal(root *os.Root, name string) ([]byte, error) {
	file, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFileSize {
		return nil, fs.ErrPermission
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxFileSize+1))
	if len(data) > MaxFileSize {
		return nil, fs.ErrPermission
	}
	return data, err
}

func ReadLocalFile(ctx context.Context, directory string, record Record, revision, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !fs.ValidPath(name) || strings.Contains(name, "\\") || record.Digests[name] == "" {
		return nil, fs.ErrNotExist
	}
	if record.Skill.Commit != revision {
		return nil, ErrChanged
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := readLocal(root, filepath.ToSlash(filepath.Join(record.Skill.Path, name)))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if record.Digests[name] != hex.EncodeToString(sum[:]) {
		return nil, ErrChanged
	}
	return data, nil
}
