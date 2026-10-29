package contracts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MCPMetadata describes a service for people browsing the internal catalog.
// It is public presentation data, not runtime configuration or credentials.
type MCPMetadata struct {
	Description       string   `json:"description,omitempty"`
	Categories        []string `json:"categories,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	Maintainer        string   `json:"maintainer,omitempty"`
	DocumentationURL  string   `json:"documentationUrl,omitempty"`
	SetupInstructions string   `json:"setupInstructions,omitempty"`
}

// NormalizeMCPMetadata validates public catalog data and returns a private copy.
func NormalizeMCPMetadata(metadata *MCPMetadata) (*MCPMetadata, error) {
	if metadata == nil {
		return nil, nil
	}
	result := *metadata
	for _, field := range []struct {
		name      string
		value     *string
		max       int
		multiline bool
	}{
		{"description", &result.Description, 4000, true},
		{"maintainer", &result.Maintainer, 120, false},
		{"documentationUrl", &result.DocumentationURL, 2048, false},
		{"setupInstructions", &result.SetupInstructions, 8000, true},
	} {
		value, err := metadataText(*field.value, field.name, field.max, field.multiline)
		if err != nil {
			return nil, err
		}
		*field.value = value
	}
	var err error
	result.Categories, err = metadataLabels(metadata.Categories, "categories", 10)
	if err != nil {
		return nil, err
	}
	result.Tags, err = metadataLabels(metadata.Tags, "tags", 20)
	if err != nil {
		return nil, err
	}
	if result.DocumentationURL != "" {
		parsed, err := url.Parse(result.DocumentationURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
			return nil, fmt.Errorf("metadata.documentationUrl must be an absolute HTTP(S) URL without credentials")
		}
	}
	return &result, nil
}

// ParseMCPMetadata validates an object decoded from a manifest or API request.
// Unknown fields are rejected so runtime settings cannot silently become public
// catalog data. It uses the same normalization as typed configuration records.
func ParseMCPMetadata(value any) (*MCPMetadata, error) {
	object, ok := value.(map[string]any)
	if !ok || object == nil {
		return nil, fmt.Errorf("metadata must be an object")
	}
	for _, name := range []string{"description", "maintainer", "documentationUrl", "setupInstructions"} {
		if item, present := object[name]; present {
			if _, ok := item.(string); !ok {
				return nil, fmt.Errorf("metadata.%s must be a string", name)
			}
		}
	}
	for _, name := range []string{"categories", "tags"} {
		if item, present := object[name]; present {
			switch items := item.(type) {
			case []string:
				if items == nil {
					return nil, fmt.Errorf("metadata.%s must be an array of strings", name)
				}
			case []any:
				for _, label := range items {
					if _, ok := label.(string); !ok {
						return nil, fmt.Errorf("metadata.%s must be an array of strings", name)
					}
				}
			default:
				return nil, fmt.Errorf("metadata.%s must be an array of strings", name)
			}
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("metadata must be a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var metadata MCPMetadata
	if err := decoder.Decode(&metadata); err != nil {
		return nil, fmt.Errorf("invalid metadata: %w", err)
	}
	return NormalizeMCPMetadata(&metadata)
}

// CloneMCPMetadata separates catalog records and live read-only snapshots.
func CloneMCPMetadata(metadata *MCPMetadata) *MCPMetadata {
	if metadata == nil {
		return nil
	}
	clone := *metadata
	clone.Categories = slices.Clone(metadata.Categories)
	clone.Tags = slices.Clone(metadata.Tags)
	return &clone
}

func metadataText(value, name string, maximum int, multiline bool) (string, error) {
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("metadata.%s must contain valid UTF-8", name)
	}
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > maximum || strings.ContainsFunc(value, func(character rune) bool {
		return unicode.IsControl(character) && (!multiline || (character != '\n' && character != '\r' && character != '\t'))
	}) {
		return "", fmt.Errorf("metadata.%s must contain at most %d characters without unsupported control characters", name, maximum)
	}
	return value, nil
}

func metadataLabels(values []string, name string, maximum int) ([]string, error) {
	if len(values) > maximum {
		return nil, fmt.Errorf("metadata.%s must contain at most %d labels", name, maximum)
	}
	if len(values) == 0 {
		return nil, nil
	}
	result := make([]string, 0, len(values))
	for _, label := range values {
		value, err := metadataText(label, name, 80, false)
		if err != nil {
			return nil, err
		}
		if value == "" {
			return nil, fmt.Errorf("metadata.%s labels must not be empty", name)
		}
		if !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result, nil
}
