package runtime

import (
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/testfixture"
)

// TestVolumeNamesAreInjective pins the data-loss regression: `mcp-<id>-<volume>`
// is ambiguous because both components may contain `-`, so ("a", "b-c") and
// ("a-b", "c") used to compose one name and share one storage volume. The two
// drivers must agree on the composition and it must be deterministic.
func TestVolumeNamesAreInjective(t *testing.T) {
	split := VolumeName("a", "b-c")
	shifted := VolumeName("a-b", "c")
	if split == shifted {
		t.Fatalf("ambiguous composition: both %q and %q render %q", "a/b-c", "a-b/c", split)
	}
	if repeat := VolumeName("a", "b-c"); repeat != split {
		t.Fatalf("dockerVolumeName is not deterministic: %q then %q", split, repeat)
	}
	// The suffix is 8 lowercase hex digits of sha256(volumeName).
	for _, testCase := range []struct{ id, volume string }{{"a", "b-c"}, {"a-b", "c"}, {"weather", "data"}} {
		name := VolumeName(testCase.id, testCase.volume)
		suffix := name[strings.LastIndex(name, "-")+1:]
		if len(suffix) != 8 || !testfixture.IsLowerHex(suffix) {
			t.Fatalf("dockerVolumeName(%q, %q) = %q, want an 8-digit lowercase hex suffix", testCase.id, testCase.volume, name)
		}
	}
}
