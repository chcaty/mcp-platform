package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// localSourceRevision identifies selected source content, independently of file
// timestamps and other services. Generated files follow the watcher exclusions.
func localSourceRevision(ctx context.Context, directory, envFile string, options LocalWatchOptions) (string, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	digest := sha256.New()
	extraFile := localEnvFilePath(directory, envFile)
	if err := walkLocalSource(root, options, func(name string, entry fs.DirEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if filepath.FromSlash(name) == extraFile {
			extraFile = ""
		}
		return hashLocalFile(ctx, digest, root, name)
	}); err != nil {
		return "", fmt.Errorf("fingerprint local source %s: %w", directory, err)
	}
	// Explicit env files participate even with a custom extension or under an
	// ignored directory. Invalid/missing files remain the runtime's concern.
	if localEnvFileInfo(root, extraFile) != nil {
		if err := hashLocalFile(ctx, digest, root, filepath.ToSlash(extraFile)); err != nil {
			return "", fmt.Errorf("fingerprint local environment %s: %w", directory, err)
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func hashLocalFile(ctx context.Context, digest hash.Hash, root *os.Root, name string) error {
	file, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	// Hash each file separately to frame binary content unambiguously, while
	// streaming the bytes rather than allocating the entire source file.
	content := sha256.New()
	var reader io.Reader = file
	if name == "mcp.yaml" || name == "mcp.json" {
		// Manifests have already passed source validation. Bound this special
		// read anyway; oversized files retain ordinary streaming semantics.
		const maxManifestBytes = 1 << 20
		prefix, err := io.ReadAll(io.LimitReader(localSourceReader{ctx: ctx, reader: file}, maxManifestBytes+1))
		if err != nil {
			_ = file.Close()
			return err
		}
		if len(prefix) <= maxManifestBytes {
			reader = bytes.NewReader(localManifestRuntimeContent(prefix))
		} else {
			reader = io.MultiReader(bytes.NewReader(prefix), file)
		}
	}
	_, readErr := io.Copy(content, localSourceReader{ctx: ctx, reader: reader})
	closeErr := file.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Fprintf(digest, "%s\x00%x\x00", name, content.Sum(nil))
	return nil
}

// Checking cancellation at each read bounds shutdown latency without loading
// the file into memory or spawning a goroutine for every file.
type localSourceReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader localSourceReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}
