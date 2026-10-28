package runtime

import (
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestApplyDeployVolumeSizeOverride covers the deploy-time override: only the
// volumes the operator named are touched, and a legacy bare-path declaration
// picks the size up through the accessor.
func TestApplyDeployVolumeSizeOverride(t *testing.T) {
	base := contracts.McpRuntimeSpec{
		Port: 8080,
		Docker: &contracts.McpDockerRuntime{
			Volumes: map[string]contracts.McpVolumeSpec{
				"data":  contracts.NewVolumeSpec("/data"),
				"cache": {Path: "/cache", Size: "1Gi"},
			},
		},
	}

	t.Run("no override is a no-op", func(t *testing.T) {
		for _, sizes := range []contracts.DeploymentVolumeSizes{nil, {}} {
			got := applyDeployVolumeSizeOverride(base, sizes)
			if !reflect.DeepEqual(got, base) {
				t.Fatalf("result = %+v, want the input spec", got)
			}
		}
	})

	t.Run("named volumes are overridden and others keep their size", func(t *testing.T) {
		got := applyDeployVolumeSizeOverride(base, contracts.DeploymentVolumeSizes{"data": "20Gi"})
		data := got.Docker.Volumes["data"]
		if data.MountPath() != "/data" || data.StorageSize() != "20Gi" {
			t.Fatalf("data = %+v, want path /data size 20Gi", data)
		}
		if cache := got.Docker.Volumes["cache"]; cache.StorageSize() != "1Gi" {
			t.Fatalf("cache = %+v, want its declared 1Gi kept", cache)
		}
		// The declaration itself must not be mutated: the same spec is reused by
		// later deploys that pass no override.
		if base.Docker.Volumes["data"].StorageSize() != "" {
			t.Fatalf("the input spec was mutated: %+v", base.Docker.Volumes["data"])
		}
	})

	t.Run("undeclared names are ignored", func(t *testing.T) {
		got := applyDeployVolumeSizeOverride(base, contracts.DeploymentVolumeSizes{"absent": "20Gi"})
		if _, present := got.Docker.Volumes["absent"]; present {
			t.Fatalf("an undeclared volume was invented: %+v", got.Docker.Volumes)
		}
		if len(got.Docker.Volumes) != 2 {
			t.Fatalf("volumes = %+v, want the two declared ones", got.Docker.Volumes)
		}
	})

	t.Run("a spec without docker volumes is untouched", func(t *testing.T) {
		plain := contracts.McpRuntimeSpec{Port: 8080}
		if got := applyDeployVolumeSizeOverride(plain, contracts.DeploymentVolumeSizes{"data": "20Gi"}); !reflect.DeepEqual(got, plain) {
			t.Fatalf("result = %+v, want the input spec", got)
		}
	})
}
