package release

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePublicationInput(t *testing.T) {
	for _, test := range []struct {
		name, version, notes string
		valid                bool
	}{
		{name: "ordinary label", version: "v1.2.3", valid: true},
		{name: "trimmed input", version: " v1.2.3-rc.1+tested ", notes: " Release notes\nfor users. ", valid: true},
		{name: "maximum label", version: strings.Repeat("v", 80), valid: true},
		{name: "Unicode note boundary", version: "v1", notes: strings.Repeat("备", 4000), valid: true},
		{name: "empty label"},
		{name: "unsafe label", version: "../latest"},
		{name: "oversized label", version: strings.Repeat("v", 81)},
		{name: "oversized notes", version: "v1", notes: strings.Repeat("备", 4001)},
		{name: "unsupported note control", version: "v1", notes: "Notes\x00secret"},
		{name: "invalid note UTF-8", version: "v1", notes: string([]byte{0xff})},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidatePublicationInput(test.version, test.notes)
			if test.valid && err != nil {
				t.Fatalf("valid input rejected: %v", err)
			}
			if !test.valid && !errors.Is(err, ErrValidation) {
				t.Fatalf("invalid input error = %v, want ErrValidation", err)
			}
		})
	}
}
