package source

import (
	"encoding/json"

	"gopkg.in/yaml.v3"
)

// localManifestRuntimeContent keeps public catalog edits out of the process
// restart fingerprint. Every other declared field remains significant. Invalid
// input falls back to its original bytes so discovery still notices the error.
func localManifestRuntimeContent(content []byte) []byte {
	var record map[string]any
	if err := yaml.Unmarshal(content, &record); err != nil || record == nil {
		return content
	}
	delete(record, "metadata")
	encoded, err := json.Marshal(record)
	if err != nil {
		return content
	}
	return encoded
}
