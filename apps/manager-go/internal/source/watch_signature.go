package source

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"

	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

type cachedSourceManifest struct {
	size    int64
	modTime time.Time
	envFile string
}

// Each watcher caches only the explicit env file selection. Ordinary polling
// remains metadata-only; manifest parsing happens when its metadata changes.
type sourceManifestCache map[string]cachedSourceManifest

func sourceTreeSignature(directory string) (string, error) {
	return make(sourceManifestCache).signature(directory)
}

func (manifests sourceManifestCache) signature(directory string) (string, error) {
	return manifests.signatureWithOptions(directory, LocalWatchOptions{})
}

func (manifests sourceManifestCache) signatureWithOptions(directory string, options LocalWatchOptions) (string, error) {
	directory, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(directory)
	if errors.Is(err, fs.ErrNotExist) {
		clear(manifests)
		digest := sha256.Sum256(nil)
		return hex.EncodeToString(digest[:]), nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	digest := sha256.New()
	seen := make(map[string]bool)
	if err := walkLocalSource(root, options, func(name string, entry fs.DirEntry) error {
		if entry.IsDir() {
			// Only presence matters: ignored children can update directory mtime.
			fmt.Fprintf(digest, "%s\x00d\x00", name)
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		writeSourceFileMetadata(digest, name, info)
		if entry.Name() != "mcp.yaml" && entry.Name() != "mcp.json" {
			return nil
		}
		seen[name] = true
		cached, found := manifests[name]
		if !found || cached.size != info.Size() || !cached.modTime.Equal(info.ModTime()) {
			text, err := root.ReadFile(filepath.FromSlash(name))
			if err != nil {
				return err
			}
			cached = cachedSourceManifest{size: info.Size(), modTime: info.ModTime()}
			parsed := mcpmanifest.Parse(string(text))
			if parsed.Manifest != nil && len(parsed.Issues) == 0 && parsed.Manifest.Development != nil {
				cached.envFile = parsed.Manifest.Development.EnvFile
			}
			manifests[name] = cached
		}
		if cached.envFile != "" {
			writeEnvFileMetadata(digest, root, directory, name, cached.envFile)
		}
		return nil
	}); err != nil {
		return "", err
	}
	for name := range manifests {
		if !seen[name] {
			delete(manifests, name)
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func writeSourceFileMetadata(digest hash.Hash, name string, info fs.FileInfo) {
	fmt.Fprintf(digest, "%s\x00f\x00%d\x00%d\x00", name, info.Size(), info.ModTime().UnixNano())
}

func writeEnvFileMetadata(digest hash.Hash, root *os.Root, directory, manifestName, envFile string) {
	subdir := path.Dir(manifestName)
	relative := localEnvFilePath(filepath.Join(directory, filepath.FromSlash(subdir)), envFile)
	if relative == "" {
		return
	}
	service, err := root.OpenRoot(filepath.FromSlash(subdir))
	if err != nil {
		return
	}
	defer service.Close()
	name := path.Join(subdir, filepath.ToSlash(relative))
	if info := localEnvFileInfo(service, relative); info != nil {
		writeSourceFileMetadata(digest, name, info)
	} else {
		// Track deletion and invalidation without blocking unrelated services.
		fmt.Fprintf(digest, "%s\x00missing\x00", name)
	}
}
