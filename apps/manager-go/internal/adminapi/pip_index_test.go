package adminapi

import (
	"testing"
)

func TestAPIPipIndexPreset(t *testing.T) {
	for _, input := range []struct {
		object map[string]any
		want   string
		valid  bool
	}{
		{map[string]any{}, "", true},
		{map[string]any{"pipIndexPreset": "official"}, "official", true},
		{map[string]any{"pipIndexPreset": "https://untrusted.example/simple"}, "https://untrusted.example/simple", false},
		{map[string]any{"pipIndexPreset": 1}, "", false},
	} {
		got, valid := apiPipIndexPreset(input.object)
		if got != input.want || valid != input.valid {
			t.Errorf("apiPipIndexPreset(%v) = (%q, %v), want (%q, %v)", input.object, got, valid, input.want, input.valid)
		}
	}
}
