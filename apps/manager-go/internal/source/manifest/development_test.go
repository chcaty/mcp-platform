package manifest_test

import (
	"testing"

	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

func TestParseDevelopmentRejectsNonBooleanAutoRestart(t *testing.T) {
	for _, value := range []string{`"false"`, "null", "0", "[]", "{}"} {
		t.Run(value, func(t *testing.T) {
			result := mcpmanifest.Parse("development:\n  startCommand: [run]\n  autoRestart: " + value + "\n")
			for _, issue := range result.Issues {
				if issue.Path == "$.development.autoRestart" {
					return
				}
			}
			t.Fatalf("autoRestart %s was accepted: %+v", value, result)
		})
	}
}

func TestParseDevelopmentPreservesAutoRestartChoice(t *testing.T) {
	for _, value := range []string{"", "true", "false"} {
		t.Run(value, func(t *testing.T) {
			input := "development:\n  startCommand: [run]\n"
			if value != "" {
				input += "  autoRestart: " + value + "\n"
			}
			result := mcpmanifest.Parse(input)
			if len(result.Issues) != 0 || result.Manifest == nil || result.Manifest.Development == nil {
				t.Fatalf("Parse = %+v", result)
			}
			got := result.Manifest.Development.AutoRestart
			if value == "" {
				if got != nil {
					t.Fatal("an omitted autoRestart must remain absent in the manifest")
				}
			} else if got == nil || *got != (value == "true") {
				t.Fatalf("autoRestart=%q: got %v", value, got)
			}
		})
	}
}
