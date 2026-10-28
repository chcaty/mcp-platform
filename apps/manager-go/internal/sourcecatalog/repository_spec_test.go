package sourcecatalog

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestNormalizeRepositorySpecOwnsAndSortsSelection(t *testing.T) {
	service := New(Options{})
	input := contracts.RepositorySpec{
		ID:      "platform-tools",
		URL:     "https://git.example.test/platform/tools.git",
		Auth:    contracts.RepositoryAuthHTTPSToken,
		Ref:     "main",
		Enabled: true,
		MCPSelection: &contracts.MCPSelection{
			MCPIDs: []string{"weather-mcp", "orders-mcp"},
		},
	}

	normalized, selection, err := service.normalizeRepositorySpec(input)
	if err != nil {
		t.Fatalf("normalizeRepositorySpec: %v", err)
	}
	want := []string{"orders-mcp", "weather-mcp"}
	if !reflect.DeepEqual(normalized.MCPSelection.MCPIDs, want) {
		t.Fatalf("normalized mcp ids = %v, want %v", normalized.MCPSelection.MCPIDs, want)
	}
	if !reflect.DeepEqual(selection.IDs(), want) {
		t.Fatalf("selection ids = %v, want %v", selection.IDs(), want)
	}
	input.MCPSelection.MCPIDs[0] = "mutated"
	if !reflect.DeepEqual(normalized.MCPSelection.MCPIDs, want) {
		t.Fatalf("normalized selection aliases the request: %v", normalized.MCPSelection.MCPIDs)
	}
	if !selection.IncludesSubdir("orders-mcp") || selection.IncludesSubdir("unassigned-mcp") {
		t.Fatalf("selection membership is incorrect: %+v", selection)
	}
	// The match is exact on the first path segment: a sibling whose name merely
	// starts with a selected one is not pulled in, and a manifest nested below a
	// selected directory is (the cone materializes that directory whole).
	if selection.IncludesSubdir("orders-mcp-v2") {
		t.Fatal("a name sharing a prefix with the selection must not match")
	}
	if !selection.IncludesSubdir("orders-mcp/nested") {
		t.Fatal("a manifest below a selected directory belongs to the selection")
	}
	if selection.IncludesSubdir("") {
		t.Fatal("a root-level manifest is outside an active selection")
	}
}

func TestNormalizeRepositorySpecReportsFieldErrors(t *testing.T) {
	valid := contracts.RepositorySpec{
		ID: "repo", URL: "https://git.example.test/repo.git",
		Auth: contracts.RepositoryAuthHTTPSToken, Ref: "main",
	}
	tests := []struct {
		name  string
		edit  func(*contracts.RepositorySpec)
		field string
	}{
		{name: "id", field: "id", edit: func(spec *contracts.RepositorySpec) { spec.ID = "../escape" }},
		{name: "url", field: "url", edit: func(spec *contracts.RepositorySpec) { spec.URL = "-upload-pack=evil" }},
		{name: "auth", field: "auth", edit: func(spec *contracts.RepositorySpec) { spec.Auth = "password" }},
		{name: "ref", field: "ref", edit: func(spec *contracts.RepositorySpec) { spec.Ref = " " }},
		{name: "empty selection", field: "mcpSelection.mcpIds", edit: func(spec *contracts.RepositorySpec) {
			spec.MCPSelection = &contracts.MCPSelection{}
		}},
		{name: "duplicate selection", field: "mcpSelection.mcpIds", edit: func(spec *contracts.RepositorySpec) {
			spec.MCPSelection = &contracts.MCPSelection{MCPIDs: []string{"weather", "weather"}}
		}},
		{name: "unsafe selection", field: "mcpSelection.mcpIds", edit: func(spec *contracts.RepositorySpec) {
			spec.MCPSelection = &contracts.MCPSelection{MCPIDs: []string{"../weather"}}
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			spec := valid
			test.edit(&spec)
			_, _, err := New(Options{}).normalizeRepositorySpec(spec)
			var validation *RepositorySpecError
			if !errors.As(err, &validation) {
				t.Fatalf("error = %v, want RepositorySpecError", err)
			}
			if validation.Field != test.field {
				t.Fatalf("field = %q, want %q", validation.Field, test.field)
			}
		})
	}
}

func TestParseSelectedMCPsIncludesEverythingWhenDisabled(t *testing.T) {
	selection, err := parseSelectedMCPs(nil)
	if err != nil {
		t.Fatalf("parseSelectedMCPs(nil): %v", err)
	}
	if selection.Enabled() || !selection.IncludesSubdir("any-directory") || len(selection.IDs()) != 0 {
		t.Fatalf("disabled selection = %+v", selection)
	}
}
