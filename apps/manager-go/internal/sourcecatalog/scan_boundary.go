package sourcecatalog

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

func scanPathInside(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	return err == nil && (relative == "." || filepath.IsLocal(relative))
}

// scanResolvedPath checks the real target, so a committed symlink cannot lead
// a checkout scan to read a file or build context outside its boundary.
func scanResolvedPath(filePath, boundary string) (string, string, error) {
	resolved, err := filepath.EvalSymlinks(filePath)
	if errors.Is(err, fs.ErrNotExist) {
		if info, linkErr := os.Lstat(filePath); linkErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", "is a broken link", nil
		}
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if !scanPathInside(boundary, resolved) {
		return "", "resolves outside the checkout or build context", nil
	}
	return resolved, "", nil
}

func scanOptionalText(filePath, boundary string) (string, bool, string, error) {
	resolved, invalid, err := scanResolvedPath(filePath, boundary)
	if err != nil || invalid != "" || resolved == "" {
		return "", false, invalid, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", false, "", err
	}
	if !info.Mode().IsRegular() {
		return "", false, "is not a file", nil
	}
	content, err := os.ReadFile(resolved)
	return string(content), err == nil, "", err
}
