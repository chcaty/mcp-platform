package client

import (
	"encoding/json"

	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
)

// Clone copies both the typed tool fields and the original descriptor used by
// publication hashing. A shallow copy would let a snapshot reader alter either.
func (t Tool) Clone() Tool {
	clone := t
	clone.InputSchema = jsonvalue.CloneMap(t.InputSchema)
	clone.OutputSchema = jsonvalue.CloneMap(t.OutputSchema)
	clone.Annotations = jsonvalue.CloneMap(t.Annotations)
	clone.Meta = jsonvalue.CloneMap(t.Meta)
	clone.descriptor = cloneRawMessages(t.descriptor)
	clone.descriptorValues = cloneRawMessages(t.descriptorValues)
	return clone
}

func cloneRawMessages(source map[string]json.RawMessage) map[string]json.RawMessage {
	if source == nil {
		return nil
	}
	clone := make(map[string]json.RawMessage, len(source))
	for key, value := range source {
		clone[key] = append(json.RawMessage(nil), value...)
	}
	return clone
}
