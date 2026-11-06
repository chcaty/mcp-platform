package buildkit

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/parser"
)

// injectPipIndexEnv sets pip's standard environment variable in every build
// stage. The source Dockerfile is never modified; BuildKit reads this rendered
// copy through its separate dockerfile mount.
func injectPipIndexEnv(dockerfile, indexURL string) (string, error) {
	if indexURL == "" || strings.ContainsAny(indexURL, "\r\n\x00") {
		return "", fmt.Errorf("PIP_INDEX_URL must be a non-empty single-line value")
	}
	newline := "\n"
	if strings.Contains(dockerfile, "\r\n") {
		newline = "\r\n"
	}
	parsed, err := parser.Parse(strings.NewReader(dockerfile))
	if err != nil {
		return "", fmt.Errorf("parse Dockerfile: %w", err)
	}
	// ENV values use Dockerfile quoting and the file's escape directive.
	// Escape variable references too, so base-image variables cannot alter URLs.
	escape := string(parsed.EscapeToken)
	quotedURL := `"` + strings.NewReplacer(
		escape, escape+escape,
		"$", escape+"$",
		`"`, escape+`"`,
	).Replace(indexURL) + `"`
	fromEnds := make(map[int]bool)
	for _, instruction := range parsed.AST.Children {
		if strings.EqualFold(instruction.Value, "from") {
			fromEnds[instruction.EndLine] = true
		}
	}
	var rendered strings.Builder
	stages := 0
	for index, line := range strings.SplitAfter(dockerfile, "\n") {
		rendered.WriteString(line)
		if !fromEnds[index+1] {
			continue
		}
		if !strings.HasSuffix(line, "\n") {
			rendered.WriteString(newline)
		}
		rendered.WriteString("ENV PIP_INDEX_URL=")
		rendered.WriteString(quotedURL)
		rendered.WriteString(newline)
		stages++
	}
	if stages == 0 {
		return "", fmt.Errorf("Dockerfile has no complete FROM instruction")
	}
	return rendered.String(), nil
}

func preparePipDockerfile(contextDir, dockerfile, indexURL string) (string, func(), error) {
	contents, err := readBuildFile(contextDir, dockerfile)
	if err != nil {
		return "", nil, fmt.Errorf("read Dockerfile: %w", err)
	}
	rendered, err := injectPipIndexEnv(string(contents), indexURL)
	if err != nil {
		return "", nil, err
	}
	root, err := os.MkdirTemp("", "mcp-platform-dockerfile-*")
	if err != nil {
		return "", nil, fmt.Errorf("prepare Dockerfile mount: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(root) }
	target := filepath.Join(root, dockerfile)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("prepare Dockerfile mount: %w", err)
	}
	if err := os.WriteFile(target, []byte(rendered), 0o600); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("write rendered Dockerfile: %w", err)
	}
	// dockerui looks for this file beside the Dockerfile on its own mount
	// before falling back to .dockerignore on the context mount.
	ignore, err := readBuildFile(contextDir, dockerfile+".dockerignore")
	if err == nil {
		err = os.WriteFile(target+".dockerignore", ignore, 0o600)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("prepare Dockerfile-specific .dockerignore: %w", err)
	}
	return root, cleanup, nil
}

// Match the frontend's read limit and keep repository symlinks inside the
// context when copying build inputs into the temporary Dockerfile mount.
func readBuildFile(contextDir, name string) ([]byte, error) {
	f, err := os.OpenInRoot(contextDir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 16 << 20 // BuildKit dockerui.ReadFile's gRPC message limit.
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds maximum allowed size of %d bytes", name, limit)
	}
	return data, err
}
