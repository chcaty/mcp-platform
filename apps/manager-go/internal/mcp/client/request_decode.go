package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

// call sends a request and decodes its result into out. A nil out skips
// decoding. A JSON-RPC error becomes an [RPCError]; a non-2xx HTTP status
// becomes an [HTTPError].
func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	raw, err := c.roundTrip(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if err := json.Unmarshal(trimmed, out); err != nil {
		return fmt.Errorf("mcpclient: %s: decode result: %w", method, err)
	}
	return nil
}

// callObject sends a request and returns its result as an object. A null result
// yields an empty, non-nil map.
func (c *Client) callObject(ctx context.Context, method string, params any) (map[string]any, error) {
	raw, err := c.roundTrip(ctx, method, params)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return out, nil
	}
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return nil, fmt.Errorf("mcpclient: %s: decode result: %w", method, err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}
