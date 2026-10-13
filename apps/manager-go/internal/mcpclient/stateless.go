package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *sdkSession) setClientFrame(name, version string, capabilities map[string]any) error {
	// Copy through JSON so caller-owned maps cannot race with later requests.
	data, err := json.Marshal(map[string]any{
		mcp.MetaKeyClientInfo:         map[string]string{"name": name, "version": version},
		mcp.MetaKeyClientCapabilities: capabilities,
	})
	if err != nil {
		return fmt.Errorf("mcpclient: encode client capabilities: %w", err)
	}
	return json.Unmarshal(data, &s.clientFrame)
}

func (s *sdkSession) frameRequest(method string, raw json.RawMessage) (json.RawMessage, error) {
	version, _ := s.http.version.Load().(string)
	if method == "server/discover" {
		version = statelessProtocolVersion
	}
	if version < statelessProtocolVersion {
		return raw, nil
	}
	params := make(map[string]json.RawMessage)
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &params); err != nil || params == nil {
			return nil, fmt.Errorf("stateless params must be an object")
		}
	}
	meta := make(map[string]json.RawMessage)
	if original, ok := params["_meta"]; ok {
		if err := json.Unmarshal(original, &meta); err != nil || meta == nil {
			return nil, fmt.Errorf("stateless _meta must be an object")
		}
	}
	for key, value := range s.clientFrame {
		if _, present := meta[key]; !present {
			meta[key] = value
		}
	}
	// The connection owns the negotiated revision. A caller cannot send a
	// conflicting header/meta pair by reusing metadata from an older request.
	meta[mcp.MetaKeyProtocolVersion], _ = json.Marshal(version)
	encoded, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	params["_meta"] = encoded
	return json.Marshal(params)
}

func (c *Client) discoverStateless(ctx context.Context) bool {
	var discovery struct {
		ResultType        string                     `json:"resultType"`
		SupportedVersions []string                   `json:"supportedVersions"`
		Capabilities      map[string]any             `json:"capabilities"`
		Instructions      string                     `json:"instructions"`
		Meta              map[string]json.RawMessage `json:"_meta"`
	}
	if err := c.call(ctx, "server/discover", nil, &discovery); err != nil {
		return false
	}
	if discovery.ResultType != "complete" || discovery.Capabilities == nil || !slices.Contains(discovery.SupportedVersions, statelessProtocolVersion) {
		return false
	}
	c.negotiated = statelessProtocolVersion
	c.supportedVersions = append([]string(nil), discovery.SupportedVersions...)
	c.wire.setProtocolVersion(statelessProtocolVersion)
	c.capabilities = discovery.Capabilities
	c.instructions = discovery.Instructions
	c.serverInfo = &ServerInfo{}
	if info := discovery.Meta[mcp.MetaKeyServerInfo]; len(info) > 0 {
		_ = json.Unmarshal(info, c.serverInfo)
	}
	return true
}
