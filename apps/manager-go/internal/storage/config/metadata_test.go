package config

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestFileConfigStoreMetadataSurvivesReloadAndCopies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.json")
	store := NewFile(path)
	if _, err := store.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	metadata := &contracts.MCPMetadata{
		Description: "Forecast", Categories: []string{"Utilities"}, Tags: []string{"weather"},
		Maintainer: "Operations", DocumentationURL: "https://docs.example.test/weather", SetupInstructions: "Configure WEATHER_KEY.",
	}
	server := testServer("Weather")
	server.Metadata = metadata
	if err := store.SetServer(t.Context(), "weather", server); err != nil {
		t.Fatal(err)
	}
	want := contracts.CloneMCPMetadata(metadata)
	metadata.Tags[0] = "caller-mutated"
	if got := store.Get().MCPServers["weather"].Metadata; !reflect.DeepEqual(got, want) {
		t.Fatalf("caller changed committed metadata: %#v", got)
	}
	config, err := NewFile(path).Load(t.Context())
	if err != nil || !reflect.DeepEqual(config.MCPServers["weather"].Metadata, want) {
		t.Fatalf("reloaded metadata = %#v, error = %v", config, err)
	}
	store.Get().MCPServers["weather"].Metadata.Categories[0] = "reader-mutated"
	if !reflect.DeepEqual(store.Get().MCPServers["weather"].Metadata, want) {
		t.Fatal("reader changed committed metadata")
	}
}
