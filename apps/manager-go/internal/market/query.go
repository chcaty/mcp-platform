package market

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mcp-platform/contracts"
)

const DefaultLimit = 24

type Query struct {
	Text, Category, Source string
	Offset, Limit          int
}

func ParseQuery(values url.Values) (Query, error) {
	query := Query{Text: strings.TrimSpace(values.Get("q")), Category: strings.TrimSpace(values.Get("category")), Source: values.Get("source"), Limit: DefaultLimit}
	for _, field := range []struct {
		name, value string
		max         int
	}{{"q", query.Text, 200}, {"category", query.Category, 80}, {"source", query.Source, 24}} {
		if len(values[field.name]) > 1 || !utf8.ValidString(field.value) || utf8.RuneCountInString(field.value) > field.max || strings.ContainsFunc(field.value, unicode.IsControl) {
			return query, fmt.Errorf("invalid %s parameter", field.name)
		}
	}
	if query.Source != "" && !slices.Contains([]string{"repository", "local", "external", "deployment", "release", "unknown"}, query.Source) {
		return query, fmt.Errorf("invalid source parameter")
	}
	for _, field := range []struct {
		name     string
		target   *int
		min, max int
	}{{"offset", &query.Offset, 0, 100000}, {"limit", &query.Limit, 1, 100}} {
		if values.Has(field.name) {
			value, err := strconv.Atoi(values.Get(field.name))
			if err != nil || len(values[field.name]) != 1 || value < field.min || value > field.max {
				return query, fmt.Errorf("%s must be an integer between %d and %d", field.name, field.min, field.max)
			}
			*field.target = value
		}
	}
	return query, nil
}

func List(entries []contracts.MarketEntry, query Query) contracts.MarketList {
	if query.Limit <= 0 {
		query.Limit = DefaultLimit
	}
	result := contracts.MarketList{Items: []contracts.MarketEntry{}, Offset: query.Offset, Limit: query.Limit, Categories: []string{}, Sources: []string{}}
	matched := []contracts.MarketEntry{}
	for _, entry := range entries {
		if entry.Metadata != nil {
			for _, category := range entry.Metadata.Categories {
				result.Categories = appendUnique(result.Categories, category)
			}
		}
		for _, origin := range entry.Origins {
			result.Sources = appendUnique(result.Sources, origin.Type)
		}
		if matches(entry, query) {
			matched = append(matched, entry)
		}
	}
	sort.Strings(result.Categories)
	sort.Strings(result.Sources)
	result.Total = len(matched)
	if query.Offset >= 0 && query.Offset < len(matched) {
		result.Items = matched[query.Offset:min(len(matched), query.Offset+query.Limit)]
	}
	return result
}

func matches(entry contracts.MarketEntry, query Query) bool {
	if query.Category != "" && (entry.Metadata == nil || !slices.Contains(entry.Metadata.Categories, query.Category)) {
		return false
	}
	if query.Source != "" {
		found := false
		for _, origin := range entry.Origins {
			if origin.Type == query.Source {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	parts := []string{entry.McpID, entry.DisplayName}
	if info := entry.Metadata; info != nil {
		parts = append(parts, info.Description, info.Maintainer, info.SetupInstructions)
		parts = append(parts, info.Categories...)
		parts = append(parts, info.Tags...)
	}
	for _, origin := range entry.Origins {
		parts = append(parts, origin.RepoID, origin.McpID)
	}
	text := strings.ToLower(strings.Join(parts, "\n"))
	for _, term := range strings.Fields(strings.ToLower(query.Text)) {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}
