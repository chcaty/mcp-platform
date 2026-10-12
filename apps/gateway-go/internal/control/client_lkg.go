package control

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mcp-platform/contracts"
)

func (c *Client) loadLKG() (*contracts.GatewaySnapshot, error) {
	data, err := os.ReadFile(c.lkgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var source struct {
		Checksum string `json:"sourceChecksumSha256"`
	}
	_ = json.Unmarshal(data, &source)
	c.loadedSourceChecksum = source.Checksum
	var snap contracts.GatewaySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		slog.Warn("ignoring invalid LKG file", "error", err)
		return nil, nil
	}

	// Legacy LKG files may lack version fields, but nothing else may be skipped:
	// the document shape and the checksum over its received bytes are still
	// enforced, and the snapshot is normalised onto the current envelope.
	if snap.APIVersion == "" || snap.Kind == "" {
		if err := contracts.ValidateLegacySnapshot(&snap); err != nil {
			slog.Warn("ignoring invalid legacy LKG snapshot", "error", err)
			return nil, nil
		}
		return &snap, nil
	}

	if err := contracts.ValidateReceivedSnapshot(&snap); err != nil {
		slog.Warn("ignoring invalid LKG snapshot", "error", err)
		return nil, nil
	}
	return &snap, nil
}

func (c *Client) persistLKG(snap *contracts.GatewaySnapshot) error {
	return c.persistLKGSource(snap, snap.ChecksumSHA256)
}

func (c *Client) persistLKGSource(snap *contracts.GatewaySnapshot, sourceChecksum string) error {
	dir := filepath.Dir(c.lkgPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return err
	}
	envelope["sourceChecksumSha256"], _ = json.Marshal(sourceChecksum)
	data, err = json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp := c.lkgPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.lkgPath)
}
