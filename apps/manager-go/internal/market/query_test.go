package market

import (
	"net/url"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestListFiltersBeforePagingAndPreservesFacets(t *testing.T) {
	entries := Build([]Source{
		{ID: "a", Owner: "a", DisplayName: "Alpha", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "a"}, Metadata: &contracts.MCPMetadata{Description: "Invoice search", Categories: []string{"Finance"}, Tags: []string{"Read"}}},
		{ID: "b", Owner: "b", DisplayName: "Beta", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "b"}, Metadata: &contracts.MCPMetadata{Description: "Invoice search", Categories: []string{"Finance"}}},
		{ID: "c", Owner: "c", DisplayName: "Gamma", Origin: contracts.MarketOrigin{Type: "external"}, Metadata: &contracts.MCPMetadata{Categories: []string{"Documents"}}},
	}, nil)
	query, err := ParseQuery(url.Values{"q": {"INVOICE search"}, "category": {"Finance"}, "source": {"repository"}, "offset": {"1"}, "limit": {"1"}})
	if err != nil {
		t.Fatal(err)
	}
	result := List(entries, query)
	if result.Total != 2 || len(result.Items) != 1 || result.Items[0].McpID != "b" || len(result.Categories) != 2 || len(result.Sources) != 2 {
		t.Fatalf("invalid page/facets: %+v", result)
	}
	query.Offset = 10
	if page := List(entries, query); page.Total != 2 || len(page.Items) != 0 || page.Items == nil {
		t.Fatalf("offset outside result: %+v", page)
	}
}

func TestListAcceptsMaximumLengthMetadataCategory(t *testing.T) {
	category := strings.Repeat("分", 80)
	entries := Build([]Source{{ID: "long", Owner: "long", Origin: contracts.MarketOrigin{Type: "external"}, Metadata: &contracts.MCPMetadata{Categories: []string{category}}}}, nil)
	query, err := ParseQuery(url.Values{"category": {category}})
	if err != nil {
		t.Fatal(err)
	}
	if page := List(entries, query); page.Total != 1 {
		t.Fatalf("valid category cannot be filtered: %+v", page)
	}
}

func TestParseQueryRejectsAmbiguousAndInvalidParameters(t *testing.T) {
	for _, raw := range []string{"limit=0", "limit=101", "limit=x", "offset=-1", "offset=100001", "source=bogus", "source=release", "source=local&source=repository", "q=a&q=b", "q=%00"} {
		t.Run(raw, func(t *testing.T) {
			values, err := url.ParseQuery(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = ParseQuery(values); err == nil {
				t.Fatal("invalid query accepted")
			}
		})
	}
	if query, err := ParseQuery(nil); err != nil || query.Limit != DefaultLimit || query.Offset != 0 {
		t.Fatalf("defaults: %+v %v", query, err)
	}
}
