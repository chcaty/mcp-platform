package adminapi

import (
	"github.com/mcp-platform/contracts"
)

func apiPipIndexPreset(object map[string]any) (string, bool) {
	value, present := object["pipIndexPreset"]
	if !present {
		return "", true
	}
	preset, ok := value.(string)
	if !ok {
		return "", false
	}
	_, ok = contracts.PipIndexPresetURL(preset)
	return preset, ok
}
