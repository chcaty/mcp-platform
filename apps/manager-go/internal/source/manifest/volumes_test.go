package manifest_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

// The two declaration forms must normalize to the same shape, so the drivers
// only ever deal with one: the bare path and the path/size object.
func TestParseVolumeDeclarationForms(t *testing.T) {
	legacy := mcpmanifest.Parse("id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data: /var/lib/mcp\n")
	if len(legacy.Issues) != 0 {
		t.Fatalf("legacy volumes raised %+v", legacy.Issues)
	}
	sized := mcpmanifest.Parse("id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n        size: 10Gi\n")
	if len(sized.Issues) != 0 {
		t.Fatalf("sized volumes raised %+v", sized.Issues)
	}
	objectWithoutSize := mcpmanifest.Parse("id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n")
	if len(objectWithoutSize.Issues) != 0 {
		t.Fatalf("object form without a size raised %+v", objectWithoutSize.Issues)
	}

	assertVolume := func(name string, result mcpmanifest.Result, wantPath, wantSize string) {
		t.Helper()
		if result.Manifest == nil || result.Manifest.Runtime.Docker == nil {
			t.Fatalf("%s: docker runtime missing", name)
		}
		spec, ok := result.Manifest.Runtime.Docker.Volumes["data"]
		if !ok {
			t.Fatalf("%s: volume not parsed", name)
		}
		if spec.MountPath() != wantPath || spec.StorageSize() != wantSize {
			t.Fatalf("%s: volume = %+v, want path %q size %q", name, spec, wantPath, wantSize)
		}
	}
	assertVolume("legacy", legacy, "/var/lib/mcp", "")
	assertVolume("sized", sized, "/var/lib/mcp", "10Gi")
	assertVolume("object-without-size", objectWithoutSize, "/var/lib/mcp", "")
}

func TestParseRejectsBadVolumeDeclarations(t *testing.T) {
	cases := []struct {
		name      string
		manifest  string
		wantPath  string
		wantInMsg string
	}{
		{
			name:      "relative path",
			manifest:  "id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data: var/lib/mcp\n",
			wantPath:  "$.runtime.docker.volumes.data",
			wantInMsg: "absolute",
		},
		{
			name:      "invalid volume name",
			manifest:  "id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      -data: /var/lib/mcp\n",
			wantPath:  "$.runtime.docker.volumes.-data",
			wantInMsg: "invalid volume name",
		},
		{
			name:      "size is not a quantity",
			manifest:  "id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n        size: huge\n",
			wantPath:  "$.runtime.docker.volumes.data.size",
			wantInMsg: "1Gi",
		},
		{
			name:      "exponent form is rejected",
			manifest:  "id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n        size: 1e3\n",
			wantPath:  "$.runtime.docker.volumes.data.size",
			wantInMsg: "1Gi",
		},
		{
			// `0` matches the quantity pattern, so it has to be rejected by the
			// zero check: a zero PVC request is a size the Kubernetes driver
			// cannot honour, and it would only surface at provisioning.
			name:      "zero plain size",
			manifest:  "id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n        size: \"0\"\n",
			wantPath:  "$.runtime.docker.volumes.data.size",
			wantInMsg: "greater than zero",
		},
		{
			name:      "zero binary size",
			manifest:  "id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n        size: 0Gi\n",
			wantPath:  "$.runtime.docker.volumes.data.size",
			wantInMsg: "greater than zero",
		},
		{
			name:      "zero decimal size",
			manifest:  "id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n        size: \"0.0\"\n",
			wantPath:  "$.runtime.docker.volumes.data.size",
			wantInMsg: "greater than zero",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			result := mcpmanifest.Parse(testCase.manifest)
			for _, issue := range result.Issues {
				if issue.Path == testCase.wantPath && strings.Contains(issue.Message, testCase.wantInMsg) {
					return
				}
			}
			t.Fatalf("issues = %+v, want %s containing %q", result.Issues, testCase.wantPath, testCase.wantInMsg)
		})
	}
}

// A non-zero size keeps working: the zero guard is a value check, not a syntax
// change. `1Gi` is the exact example the surrounding error message advertises.
func TestVolumeSizeOneGiStillAccepted(t *testing.T) {
	result := mcpmanifest.Parse("id: weather\nruntime:\n  port: 8080\n  docker:\n    volumes:\n      data:\n        path: /var/lib/mcp\n        size: 1Gi\n")
	if len(result.Issues) != 0 {
		t.Fatalf("1Gi raised %+v", result.Issues)
	}
	if result.Manifest == nil || result.Manifest.Runtime.Docker == nil {
		t.Fatal("docker runtime missing")
	}
	if spec := result.Manifest.Runtime.Docker.Volumes["data"]; spec.StorageSize() != "1Gi" {
		t.Fatalf("volume = %+v, want size 1Gi", spec)
	}
}

// NormalizeVolumeSizes guards the deploy-time API field: it is checked with the
// same syntax the manifest parser accepts, because the Kubernetes driver turns
// each value straight into a PVC storage request.
func TestNormalizeVolumeSizes(t *testing.T) {
	t.Run("accepts quantities and trims them", func(t *testing.T) {
		sizes, message := mcpmanifest.NormalizeVolumeSizes(map[string]any{"data": " 10Gi ", "cache": "500Mi", "session": "1Gi"})
		if message != "" {
			t.Fatalf("unexpected error %q", message)
		}
		if sizes["data"] != "10Gi" || sizes["cache"] != "500Mi" || sizes["session"] != "1Gi" {
			t.Fatalf("sizes = %+v", sizes)
		}
	})

	t.Run("an absent field is not an override", func(t *testing.T) {
		for _, value := range []any{nil, map[string]any{}} {
			sizes, message := mcpmanifest.NormalizeVolumeSizes(value)
			if message != "" || len(sizes) != 0 {
				t.Fatalf("NormalizeVolumeSizes(%#v) = %+v, %q", value, sizes, message)
			}
		}
	})

	t.Run("rejects unusable values", func(t *testing.T) {
		cases := []struct {
			name  string
			value any
			want  string
		}{
			{name: "not an object", value: "10Gi", want: "volumeSizes must be an object"},
			{name: "array", value: []any{"10Gi"}, want: "volumeSizes must be an object"},
			{name: "bad volume name", value: map[string]any{"-data": "10Gi"}, want: "invalid volume name"},
			{name: "non-quantity size", value: map[string]any{"data": "10GBq"}, want: "volumeSizes.data"},
			{name: "non-string size", value: map[string]any{"data": 10}, want: "volumeSizes.data"},
			{name: "zero size", value: map[string]any{"data": "0"}, want: "greater than zero"},
			{name: "zero binary size", value: map[string]any{"data": "0Gi"}, want: "greater than zero"},
			{name: "zero after trimming", value: map[string]any{"data": " 0.0 "}, want: "greater than zero"},
		}
		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				sizes, message := mcpmanifest.NormalizeVolumeSizes(testCase.value)
				if message == "" || !strings.Contains(message, testCase.want) {
					t.Fatalf("message = %q, want it to contain %q", message, testCase.want)
				}
				if len(sizes) != 0 {
					t.Fatalf("a rejected override must not return sizes: %+v", sizes)
				}
			})
		}
	})
}

// A legacy row written before sizes existed still decodes: deployments and
// pipelines are persisted JSON documents, so the string form has to keep
// working without a migration.
func TestVolumeSpecJSONRoundTrip(t *testing.T) {
	t.Run("legacy string form", func(t *testing.T) {
		var runtime contracts.McpRuntimeSpec
		if err := json.Unmarshal([]byte(`{"docker":{"volumes":{"data":"/var/lib/mcp"}}}`), &runtime); err != nil {
			t.Fatalf("decode: %v", err)
		}
		spec := runtime.Docker.Volumes["data"]
		if spec.MountPath() != "/var/lib/mcp" || spec.StorageSize() != "" {
			t.Fatalf("decoded = %+v", spec)
		}
		// The checksum of a legacy spec must not move: re-encoding it has to
		// produce the same bare string it arrived as.
		if got := contracts.CanonicalJSON(runtime); !strings.Contains(got, `"data":"/var/lib/mcp"`) {
			t.Fatalf("canonical JSON = %s, want the bare path form preserved", got)
		}
	})

	t.Run("sized object form", func(t *testing.T) {
		var runtime contracts.McpRuntimeSpec
		if err := json.Unmarshal([]byte(`{"docker":{"volumes":{"data":{"path":"/var/lib/mcp","size":"10Gi"}}}}`), &runtime); err != nil {
			t.Fatalf("decode: %v", err)
		}
		spec := runtime.Docker.Volumes["data"]
		if spec.MountPath() != "/var/lib/mcp" || spec.StorageSize() != "10Gi" {
			t.Fatalf("decoded = %+v", spec)
		}
		if got := contracts.CanonicalJSON(runtime); !strings.Contains(got, `"size":"10Gi"`) {
			t.Fatalf("canonical JSON = %s, want the path/size object", got)
		}
	})
}
