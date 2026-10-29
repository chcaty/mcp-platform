package source

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// LocalWatchOptions selects the source files that trigger a local restart.
// Nonempty lists replace their respective defaults; zero values retain them.
// Manifests and their explicit envFile always participate. Dockerfile and the
// .env.* prefix are ordinary defaults and can be excluded by custom Files.
type LocalWatchOptions struct {
	Ignore     []string
	Extensions []string
	Files      []string
}

// Local change detection and content revisions share the same file selection.
var sourceWatchIgnoredDirectories = map[string]bool{
	".git": true, ".venv": true, ".pnpm-store": true, "node_modules": true,
	"__pycache__": true, ".pytest_cache": true, ".mypy_cache": true,
	".ruff_cache": true, ".next": true, "coverage": true, "data": true,
	"var": true, "outputs": true, "tests": true, "docs": true,
	".cache": true, ".venv-app": true,
}

var sourceWatchIncludeExtensions = map[string]bool{
	".py": true, ".pyi": true, ".js": true, ".jsx": true, ".mjs": true,
	".cjs": true, ".ts": true, ".tsx": true, ".json": true, ".toml": true,
	".yaml": true, ".yml": true, ".html": true, ".css": true, ".sql": true,
	".graphql": true, ".gql": true, ".go": true,
}

var sourceWatchIncludeFiles = map[string]bool{
	"mcp.yaml": true, ".env": true, "Dockerfile": true, ".dockerignore": true,
	"go.mod": true, "go.sum": true, "go.work": true, "go.work.sum": true,
	"requirements.txt": true, "constraints.txt": true,
	"uv.lock": true, "poetry.lock": true, "yarn.lock": true,
}

type localFileSelection struct {
	ignored, extensions, files map[string]bool
	envPrefix                  bool
}

func newLocalFileSelection(options LocalWatchOptions) localFileSelection {
	return localFileSelection{
		ignored:    localWatchSet(options.Ignore, sourceWatchIgnoredDirectories, false),
		extensions: localWatchSet(options.Extensions, sourceWatchIncludeExtensions, true),
		files:      localWatchSet(options.Files, sourceWatchIncludeFiles, false),
		envPrefix:  len(options.Files) == 0,
	}
}

func localWatchSet(values []string, defaults map[string]bool, extensions bool) map[string]bool {
	if len(values) == 0 {
		return defaults
	}
	selected := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if extensions {
			value = "." + strings.TrimPrefix(strings.ToLower(value), ".")
		}
		selected[value] = true
	}
	return selected
}

func (selection localFileSelection) tracks(name string) bool {
	return name == "mcp.yaml" || name == "mcp.json" || selection.files[name] ||
		(selection.envPrefix && strings.HasPrefix(name, ".env.")) ||
		selection.extensions[strings.ToLower(filepath.Ext(name))]
}

// walkLocalSource visits selected files and directories in name order. Root
// confines later reads even if a directory is replaced with a symlink mid-scan.
func walkLocalSource(root *os.Root, options LocalWatchOptions, visit func(string, fs.DirEntry) error) error {
	selection := newLocalFileSelection(options)
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 || selection.ignored[entry.Name()] {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() || (entry.Type().IsRegular() && selection.tracks(entry.Name())) {
			return visit(name, entry)
		}
		return nil
	})
}

// localEnvFilePath allows explicitly selected files in ignored directories, but
// never adds files outside the service directory to the watch/read boundary.
func localEnvFilePath(directory, envFile string) string {
	if envFile == "" {
		return ""
	}
	file := filepath.FromSlash(envFile)
	if filepath.IsAbs(file) {
		var err error
		file, err = filepath.Rel(directory, file)
		if err != nil {
			return ""
		}
	}
	if !filepath.IsLocal(file) {
		return ""
	}
	return filepath.Clean(file)
}

// localEnvFileInfo checks each component on every poll. Broken or replaced
// symlinks cannot keep a stale cached env file active or escape the service.
// Optional missing, unreadable and non-regular files do not block other MCPs.
func localEnvFileInfo(root *os.Root, relative string) fs.FileInfo {
	if relative == "" {
		return nil
	}
	parts := strings.Split(filepath.ToSlash(relative), "/")
	var info fs.FileInfo
	for index := range parts {
		var err error
		info, err = root.Lstat(filepath.Join(parts[:index+1]...))
		if err != nil || info.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	return info
}
