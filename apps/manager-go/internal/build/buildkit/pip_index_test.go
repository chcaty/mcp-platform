package buildkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestPreparePipDockerfileKeepsCheckoutUnchanged(t *testing.T) {
	contextDir := t.TempDir()
	path := filepath.Join(contextDir, "docker", "Dockerfile")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := []byte("FROM python:3.12\nRUN pip install package\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	root, cleanup, err := preparePipDockerfile(contextDir, "docker/Dockerfile", "https://pypi.org/simple")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	modified, err := os.ReadFile(filepath.Join(root, "docker", "Dockerfile"))
	if err != nil || !strings.Contains(string(modified), "FROM python:3.12\nENV PIP_INDEX_URL=") {
		t.Fatalf("temporary Dockerfile = %q, %v", modified, err)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || string(unchanged) != string(original) {
		t.Fatalf("checkout Dockerfile changed: %q, %v", unchanged, err)
	}
}
