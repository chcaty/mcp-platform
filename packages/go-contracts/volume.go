package contracts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// DeploymentVolumeSizes are deploy-time storage-size overrides keyed by the
// mcp.yaml volume name. It mirrors DeploymentEnvOverrides: an operator pins a
// size for the volumes they care about, and every other volume keeps its
// declared size or the platform-wide default (MCP_PVC_STORAGE).
type DeploymentVolumeSizes map[string]string

// McpVolumeSpec is one declared persistent volume: either the bare in-container
// absolute path (the original declaration form) or that path plus the requested
// storage size.
//
// Both forms stay accepted on purpose. A parsed runtime spec is persisted as a
// JSON document, so rows written before sizes existed still hold the string
// form; rewriting those on read would mean migrating live deployment records for
// no behavioural gain. MarshalJSON therefore re-emits the bare path for a volume
// that declares no size, which also keeps the deployment config-revision
// checksum of a legacy spec byte-identical.
type McpVolumeSpec struct {
	// Path is the in-container absolute mount path.
	Path string
	// Size is the requested storage quantity; empty means the volume declares
	// none and the platform default applies.
	Size string
}

// NewVolumeSpec builds a spec from a bare mount path (the legacy form).
func NewVolumeSpec(path string) McpVolumeSpec { return McpVolumeSpec{Path: path} }

// MountPath returns the in-container mount path of a declared volume.
func (v McpVolumeSpec) MountPath() string { return v.Path }

// StorageSize returns the requested size, or "" when the volume declares none.
func (v McpVolumeSpec) StorageSize() string { return v.Size }

// UnmarshalJSON accepts either declaration form.
func (v *McpVolumeSpec) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return errors.New("volume spec is empty")
	}
	if trimmed[0] == '"' {
		var path string
		if err := json.Unmarshal(trimmed, &path); err != nil {
			return err
		}
		*v = McpVolumeSpec{Path: path}
		return nil
	}
	var object struct {
		Path string `json:"path"`
		Size string `json:"size"`
	}
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return err
	}
	if object.Path == "" {
		return fmt.Errorf("volume spec object requires a path")
	}
	*v = McpVolumeSpec{Path: object.Path, Size: object.Size}
	return nil
}

// MarshalJSON re-emits the form the volume was declared in: the bare path for a
// volume without a size, otherwise the path/size object.
func (v McpVolumeSpec) MarshalJSON() ([]byte, error) {
	if v.Size == "" {
		return json.Marshal(v.Path)
	}
	return json.Marshal(struct {
		Path string `json:"path"`
		Size string `json:"size"`
	}{Path: v.Path, Size: v.Size})
}
