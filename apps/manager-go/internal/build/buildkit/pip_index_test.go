package buildkit

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
)

func TestInjectPipIndexEnvAfterEveryFrom(t *testing.T) {
	input := "# syntax=docker/dockerfile:1\nFROM python:3.12 AS build\nRUN pip install a\nFROM python:3.12\nRUN pip install b\n"
	want := "# syntax=docker/dockerfile:1\nFROM python:3.12 AS build\nENV PIP_INDEX_URL=\"https://pypi.org/simple\"\nRUN pip install a\nFROM python:3.12\nENV PIP_INDEX_URL=\"https://pypi.org/simple\"\nRUN pip install b\n"
	got, err := injectPipIndexEnv(input, "https://pypi.org/simple")
	if err != nil || got != want {
		t.Fatalf("rendered Dockerfile = %q, %v; want %q", got, err, want)
	}
}

func TestInjectPipIndexEnvPreservesContinuationAndLineEndings(t *testing.T) {
	input := "FROM --platform=$BUILDPLATFORM \\\r\n  python:3.12 AS build\r\nRUN pip install package\r\n"
	got, err := injectPipIndexEnv(input, "https://example.test/simple")
	if err != nil || !strings.Contains(got, "python:3.12 AS build\r\nENV PIP_INDEX_URL=\"https://example.test/simple\"\r\nRUN") {
		t.Fatalf("continued FROM was not followed by ENV: %q, %v", got, err)
	}
	if _, err := injectPipIndexEnv("RUN echo no-base\n", "https://example.test/simple"); err == nil {
		t.Fatal("Dockerfile without FROM was accepted")
	}
	if _, err := injectPipIndexEnv("FROM python:3.12\n", "https://example.test/simple\nRUN evil"); err == nil {
		t.Fatal("multiline index URL was accepted")
	}
}

func TestInjectPipIndexEnvIgnoresFromInsideHeredoc(t *testing.T) {
	input := "FROM python:3.12\nRUN <<EOF\nFROM bogus\nEOF\n"
	got, err := injectPipIndexEnv(input, "https://pypi.org/simple")
	if err != nil || strings.Count(got, "ENV PIP_INDEX_URL=") != 1 {
		t.Fatalf("heredoc content was treated as another stage: %q, %v", got, err)
	}
}

func TestInjectPipIndexEnvPreservesLiteralValue(t *testing.T) {
	tests := []struct {
		name      string
		directive string
		indexURL  string
	}{
		{name: "plain", indexURL: "https://pypi.org/simple"},
		{name: "dollar", indexURL: "https://user:pa$TOKEN@packages.example.test/simple"},
		{name: "braced variable", indexURL: "https://user:${TOKEN}@packages.example.test/simple"},
		{name: "unset variable", indexURL: "https://packages.example.test/$UNSET/simple"},
		{name: "quotes and backslashes", indexURL: "https://packages.example.test/a\"b\\c/simple"},
		{name: "backtick escape", directive: "# escape=`\n", indexURL: "https://pypi.org/simple"},
		{name: "backtick dollar", directive: "# escape=`\n", indexURL: "https://user:pa$TOKEN@packages.example.test/simple"},
		{name: "backtick quotes and backslashes", directive: "# escape=`\n", indexURL: "https://packages.example.test/a\"b\\c/simple"},
		{name: "literal backticks", directive: "# escape=`\n", indexURL: "https://packages.example.test/a``b/simple"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.directive + "FROM python:3.12 AS build\nRUN pip install package\nFROM build AS final\nRUN pip list\n"
			rendered, err := injectPipIndexEnv(input, tt.indexURL)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := parser.Parse(strings.NewReader(rendered))
			if err != nil {
				t.Fatalf("parse rendered Dockerfile: %v", err)
			}
			lex := shell.NewLex(parsed.EscapeToken)
			env := shell.EnvsFromSlice([]string{"TOKEN=expanded-from-base-image"})
			count := 0
			for _, node := range parsed.AST.Children {
				if !strings.EqualFold(node.Value, "env") {
					continue
				}
				key := node.Next
				if key == nil || key.Value != "PIP_INDEX_URL" || key.Next == nil || key.Next.Next == nil || key.Next.Next.Next != nil {
					t.Fatalf("unexpected rendered ENV: %s", node.Original)
				}
				// BuildKit's ENV instruction expands these parser values through
				// this lexer, including inherited variables from the base image.
				value, _, err := lex.ProcessWord(key.Next.Value, env)
				if err != nil {
					t.Fatalf("expand rendered ENV: %v", err)
				}
				if value != tt.indexURL {
					t.Errorf("expanded PIP_INDEX_URL = %q, want literal %q", value, tt.indexURL)
				}
				count++
			}
			if count != 2 {
				t.Errorf("injected ENV instructions = %d, want 2 stages", count)
			}
		})
	}
}

func TestPreparePipDockerfileKeepsCheckoutUnchanged(t *testing.T) {
	tests := []struct {
		name      string
		directive string
	}{
		{name: "default escape"},
		{name: "backtick escape", directive: "# escape=`\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			contextDir := t.TempDir()
			path := filepath.Join(contextDir, "docker", "Dockerfile")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			original := []byte(tt.directive + "FROM python:3.12 AS build\nRUN pip install package\nFROM build AS final\n")
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Fatal(err)
			}
			root, cleanup, err := preparePipDockerfile(contextDir, "docker/Dockerfile", "https://packages.example.test/$TOKEN/simple")
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			modified, err := os.ReadFile(filepath.Join(root, "docker", "Dockerfile"))
			if err != nil || strings.Count(string(modified), "ENV PIP_INDEX_URL=") != 2 {
				t.Fatalf("temporary Dockerfile = %q, %v", modified, err)
			}
			unchanged, err := os.ReadFile(path)
			if err != nil || string(unchanged) != string(original) {
				t.Fatalf("checkout Dockerfile changed: %q, %v", unchanged, err)
			}
		})
	}
}

func TestPipDockerfileMountPreservesDockerfileSpecificIgnore(t *testing.T) {
	dir := t.TempDir()
	const filename = "docker/build.Dockerfile"
	if err := os.Mkdir(filepath.Join(dir, "docker"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{filename: "FROM scratch\n", filename + ".dockerignore": "private/\n", ".dockerignore": "unrelated/\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rendered, cleanup, err := preparePipDockerfile(dir, filename, "https://packages.example.test/simple")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	opts, err := solveOptions(Input{Image: "example.test/demo:1"}, dir, rendered, filename)
	if err != nil {
		t.Fatal(err)
	}
	file, err := opts.LocalMounts["dockerfile"].Open(filename + ".dockerignore")
	if err != nil {
		t.Fatalf("Dockerfile frontend cannot read its ignore rules: %v", err)
	}
	defer file.Close()
	contents, err := io.ReadAll(file)
	if err != nil || string(contents) != "private/\n" {
		t.Fatalf("Dockerfile-specific ignore rules = %q, %v", contents, err)
	}
}

func TestPipDockerfileRejectsIgnoreLinkOutsideTheBuildContext(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "other-file")
	if err := os.WriteFile(outside, []byte("private contents"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "Dockerfile.dockerignore")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	_, cleanup, err := preparePipDockerfile(dir, "Dockerfile", "https://packages.example.test/simple")
	if err == nil {
		cleanup()
		t.Fatal("staged a Dockerfile-specific ignore file from outside the build context")
	}
}
