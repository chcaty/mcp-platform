package contracts

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeMCPMetadata(t *testing.T) {
	input := &MCPMetadata{
		Description: "  Query weather\nwith a city.  ", Categories: []string{" Utilities ", "Utilities", "Weather"},
		Tags: []string{" forecast ", "forecast"}, Maintainer: " Operations ",
		DocumentationURL: " https://docs.example.test/weather#setup ", SetupInstructions: " Set WEATHER_KEY. ",
	}
	got, err := NormalizeMCPMetadata(input)
	if err != nil {
		t.Fatal(err)
	}
	want := &MCPMetadata{
		Description: "Query weather\nwith a city.", Categories: []string{"Utilities", "Weather"}, Tags: []string{"forecast"},
		Maintainer: "Operations", DocumentationURL: "https://docs.example.test/weather#setup", SetupInstructions: "Set WEATHER_KEY.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalized metadata = %#v, want %#v", got, want)
	}
	got.Categories[0], got.Tags[0] = "changed", "changed"
	if input.Categories[0] != " Utilities " || input.Tags[0] != " forecast " {
		t.Fatal("normalization aliased input collections")
	}
	if empty, err := NormalizeMCPMetadata(nil); err != nil || empty != nil {
		t.Fatalf("absent metadata = %#v, %v", empty, err)
	}
}

func TestNormalizeMCPMetadataRejectsUnsafeOrUnboundedValues(t *testing.T) {
	for _, test := range []struct {
		name  string
		value MCPMetadata
	}{
		{"URL scheme", MCPMetadata{DocumentationURL: "javascript:alert(1)"}},
		{"relative URL", MCPMetadata{DocumentationURL: "/weather"}},
		{"URL authority", MCPMetadata{DocumentationURL: "https:///weather"}},
		{"URL credentials", MCPMetadata{DocumentationURL: "https://user:password@docs.example.test"}},
		{"long description", MCPMetadata{Description: strings.Repeat("a", 4001)}},
		{"long setup", MCPMetadata{SetupInstructions: strings.Repeat("a", 8001)}},
		{"long maintainer", MCPMetadata{Maintainer: strings.Repeat("a", 121)}},
		{"long tag", MCPMetadata{Tags: []string{strings.Repeat("a", 81)}}},
		{"empty category", MCPMetadata{Categories: []string{" "}}},
		{"many categories", MCPMetadata{Categories: strings.Split(strings.Repeat("a,", 10)+"a", ",")}},
		{"many tags", MCPMetadata{Tags: strings.Split(strings.Repeat("a,", 20)+"a", ",")}},
		{"control character", MCPMetadata{Maintainer: "Operations\nOther"}},
		{"invalid UTF-8", MCPMetadata{Description: string([]byte{0xff})}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got, err := NormalizeMCPMetadata(&test.value); err == nil {
				t.Fatalf("accepted invalid metadata: %#v", got)
			}
		})
	}
}

func TestParseMCPMetadataRejectsRuntimeAndWronglyTypedFields(t *testing.T) {
	for _, value := range []any{
		nil, "description", []any{},
		map[string]any{"env": map[string]any{"TOKEN": "not-public"}},
		map[string]any{"description": nil}, map[string]any{"categories": nil},
		map[string]any{"categories": "Utilities"}, map[string]any{"tags": []any{nil}},
	} {
		if _, err := ParseMCPMetadata(value); err == nil {
			t.Fatalf("accepted invalid metadata type %T", value)
		}
	}
	got, err := ParseMCPMetadata(map[string]any{"description": " Weather ", "categories": []any{"Utilities", "Utilities"}})
	if err != nil || got.Description != "Weather" || len(got.Categories) != 1 {
		t.Fatalf("parsed metadata = %#v, error = %v", got, err)
	}
}
