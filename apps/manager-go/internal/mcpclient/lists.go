package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

// --- list aggregation ---

// listPage is one decoded page of a paginated list method.
type listPage[T any] struct {
	Items      []T
	NextCursor string
	TTLMs      *int64
	CacheScope string
}

// listAll follows nextCursor until the server stops returning one and
// concatenates the items of every page. The cache hint is taken from the first
// page that carries one.
func listAll[T any](ctx context.Context, c *Client, method, key string) (ListResult[T], error) {
	result := ListResult[T]{Items: []T{}}
	cursor := ""
	for page := 0; ; page++ {
		if page >= maxListPages {
			return result, fmt.Errorf("mcpclient: %s: exceeded %d pages", method, maxListPages)
		}

		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}

		raw, err := c.roundTrip(ctx, method, params)
		if err != nil {
			return result, err
		}
		decoded, err := decodeListPage[T](raw, key, method)
		if err != nil {
			return result, err
		}

		result.Items = append(result.Items, decoded.Items...)
		result.Cache = mergeCacheHint(result.Cache, decoded.TTLMs, decoded.CacheScope)

		if decoded.NextCursor == "" {
			return result, nil
		}
		if decoded.NextCursor == cursor {
			return result, fmt.Errorf("mcpclient: %s: server repeated cursor %q", method, cursor)
		}
		cursor = decoded.NextCursor
	}
}

// decodeListPage decodes one page of a list result. The item array key varies by
// method (tools/resources/prompts), so the page is decoded field by field.
func decodeListPage[T any](raw json.RawMessage, key, method string) (listPage[T], error) {
	var page listPage[T]
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return page, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return page, fmt.Errorf("mcpclient: %s: decode result: %w", method, err)
	}

	if rawItems, ok := fields[key]; ok {
		if err := json.Unmarshal(rawItems, &page.Items); err != nil {
			return page, fmt.Errorf("mcpclient: %s: decode %q: %w", method, key, err)
		}
	}
	if rawCursor, ok := fields["nextCursor"]; ok {
		_ = json.Unmarshal(rawCursor, &page.NextCursor)
	}
	if rawTTL, ok := fields["ttlMs"]; ok {
		var ttl float64
		if err := json.Unmarshal(rawTTL, &ttl); err == nil {
			ms := int64(ttl)
			page.TTLMs = &ms
		}
	}
	if rawScope, ok := fields["cacheScope"]; ok {
		var scope string
		if err := json.Unmarshal(rawScope, &scope); err == nil {
			page.CacheScope = scope
		}
	}
	return page, nil
}

// mergeCacheHint folds a page's cache hint into dst, creating dst on first use
// and never overwriting a value that is already set.
func mergeCacheHint(dst *CacheHint, ttl *int64, scope string) *CacheHint {
	if ttl == nil && scope == "" {
		return dst
	}
	if dst == nil {
		dst = &CacheHint{}
	}
	if dst.TTLMs == nil && ttl != nil {
		ms := *ttl
		dst.TTLMs = &ms
	}
	if dst.CacheScope == "" {
		dst.CacheScope = scope
	}
	return dst
}
