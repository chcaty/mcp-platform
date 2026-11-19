// Package skill discovers and validates Agent Skills without executing their contents.
package skill

import (
	"bytes"
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mcp-platform/contracts"
	"gopkg.in/yaml.v3"
)

const MaxFileSize = 1 << 20

func Parse(data []byte, directory string) (contracts.Skill, string, error) {
	var metadata struct {
		Name          string            `yaml:"name"`
		Description   string            `yaml:"description"`
		License       string            `yaml:"license"`
		Compatibility string            `yaml:"compatibility"`
		AllowedTools  string            `yaml:"allowed-tools"`
		Metadata      map[string]string `yaml:"metadata"`
	}
	if len(data) > MaxFileSize || !utf8.Valid(data) {
		return contracts.Skill{}, "", errors.New("SKILL.md must be UTF-8 and at most 1 MiB")
	}
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || lines[0] != "---" {
		return contracts.Skill{}, "", errors.New("SKILL.md requires YAML frontmatter")
	}
	end := 1
	for end < len(lines) && lines[end] != "---" {
		end++
	}
	if end == len(lines) {
		return contracts.Skill{}, "", errors.New("SKILL.md frontmatter is not closed")
	}
	if err := yaml.NewDecoder(bytes.NewBufferString(strings.Join(lines[1:end], "\n"))).Decode(&metadata); err != nil {
		return contracts.Skill{}, "", err
	}
	name := metadata.Name
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 64 ||
		strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") || strings.Contains(name, "--") ||
		strings.ContainsFunc(name, func(r rune) bool { return r != '-' && !unicode.IsLower(r) && !unicode.IsDigit(r) }) {
		return contracts.Skill{}, "", errors.New("name must contain 1–64 lowercase letters, digits or single hyphens")
	}
	if directory != "." && name != path.Base(directory) {
		return contracts.Skill{}, "", errors.New("name must match the skill directory")
	}
	if strings.TrimSpace(metadata.Description) == "" || utf8.RuneCountInString(metadata.Description) > 1024 {
		return contracts.Skill{}, "", errors.New("description must contain 1–1024 characters")
	}
	if utf8.RuneCountInString(metadata.Compatibility) > 500 {
		return contracts.Skill{}, "", errors.New("compatibility must be at most 500 characters")
	}
	return contracts.Skill{Name: name, Description: metadata.Description, License: metadata.License,
			Compatibility: metadata.Compatibility, AllowedTools: metadata.AllowedTools, Metadata: metadata.Metadata},
		strings.Join(lines[end+1:], "\n"), nil
}
