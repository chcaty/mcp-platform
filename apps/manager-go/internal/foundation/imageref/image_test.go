package imageref

import (
	"strings"
	"testing"
)

func TestImageDigestReferences(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	if got := WithDigest("registry.local:5000/team/weather:v1", d); got != "registry.local:5000/team/weather@"+d {
		t.Fatalf("pinned image = %s", got)
	}
	if got := WithDigest("registry.local/weather:v1", "sha256:invalid"); got != "registry.local/weather:v1" {
		t.Fatalf("invalid digest was used: %s", got)
	}
	for _, tc := range []struct {
		id   string
		want string
	}{
		{"docker-pullable://registry.local/weather@" + d, d},
		{"registry.local/weather@" + d, d},
		{"docker://" + d, ""},
		{d, ""},
		{"registry.local/other@" + d, ""},
		{"registry.local/weather:v1", ""},
	} {
		if got := RegistryDigest(tc.id, "registry.local/weather:v1"); got != tc.want {
			t.Errorf("digest(%s) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

func TestValidDigestSupportsOCIAlgorithms(t *testing.T) {
	for _, test := range []struct {
		algorithm string
		length    int
	}{
		{"sha256", 64}, {"sha384", 96}, {"sha512", 128},
	} {
		t.Run(test.algorithm, func(t *testing.T) {
			if value := test.algorithm + ":" + strings.Repeat("a", test.length); !ValidDigest(value) {
				t.Fatalf("valid OCI digest rejected: %s", value)
			}
		})
	}
}
