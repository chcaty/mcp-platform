package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"
)

const (
	capabilityMaxPages = 100
	capabilityMaxItems = 10000
	capabilityMaxBytes = 8 << 20
)

// listPages bounds the complete collection, not just each exchange. Once a peer
// has started a paginated listing, any later failure rejects the whole result:
// accepting a prefix would silently publish an incomplete capability catalog.
func (r *Registry) listPages(ctx context.Context, conn *podConn, config RouteConfig, method, key string, advertised, optional bool) ([]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	params := map[string]any{}
	cursors := map[string]bool{}
	seen := map[string]bool{}
	var all []any
	bytes, items := 0, 0
	for page := 0; page < capabilityMaxPages; page++ {
		raw, err := r.exchange(ctx, conn, config, method, params, 2+page)
		if err != nil {
			if !advertised && page == 0 {
				if !optional {
					slog.Warn("cannot discover unadvertised downstream capability", "server", serverIDOf(config), "method", method, "error", err)
				}
				return nil, nil
			}
			return nil, fmt.Errorf("%s page %d: %w", method, page+1, err)
		}
		bytes += len(raw)
		if bytes > capabilityMaxBytes {
			return nil, fmt.Errorf("%s exceeds %d bytes", method, capabilityMaxBytes)
		}
		var result map[string]json.RawMessage
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		var batch []any
		if err := json.Unmarshal(result[key], &batch); err != nil {
			return nil, fmt.Errorf("%s: invalid %s list: %w", method, key, err)
		}
		items += len(batch)
		if items > capabilityMaxItems {
			return nil, fmt.Errorf("%s exceeds %d items", method, capabilityMaxItems)
		}
		for _, item := range batch {
			descriptor, _ := item.(map[string]any)
			identity := "name"
			if key == "resources" {
				identity = "uri"
			} else if key == "resourceTemplates" {
				identity = "uriTemplate"
			}
			id, _ := descriptor[identity].(string)
			// First descriptor wins, deterministically, for overlapping pages. Invalid
			// descriptors are left to the existing capability parsers.
			if id != "" {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			all = append(all, item)
		}
		var cursor string
		if next := result["nextCursor"]; len(next) > 0 && string(next) != "null" {
			if err := json.Unmarshal(next, &cursor); err != nil {
				return nil, fmt.Errorf("%s: invalid nextCursor: %w", method, err)
			}
		}
		if cursor == "" {
			return all, nil
		}
		if cursors[cursor] {
			return nil, fmt.Errorf("%s: repeated pagination cursor", method)
		}
		cursors[cursor] = true
		params["cursor"] = cursor
	}
	return nil, fmt.Errorf("%s exceeds %d pages", method, capabilityMaxPages)
}
