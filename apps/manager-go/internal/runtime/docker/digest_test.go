package docker

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/testfixture"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	mobyclient "github.com/moby/moby/client"
	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

func TestDockerDigestUsesActualManifestNotConfigID(t *testing.T) {
	a, b := testfixture.Digest("a"), testfixture.Digest("b")
	for _, tc := range []struct {
		name       string
		descriptor string
		refs       []string
		want       string
	}{
		{"manifest descriptor", a, nil, a},
		{"matching repo digest", "", []string{"registry.local/weather@" + a, "registry.local/other@" + b}, a},
		{"ambiguous repo digests", "", []string{"registry.local/weather@" + a, "registry.local/weather@" + b}, ""},
		{"only config ID", "", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := container.InspectResponse{ID: "actual-container", Image: b}
			if tc.descriptor != "" {
				info.ImageManifestDescriptor = &ocispec.Descriptor{Digest: digest.Digest(tc.descriptor)}
			}
			f := &fakeDocker{
				containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
					return mobyclient.ContainerInspectResult{Container: info}, nil
				},
				imageInspect: func(_ context.Context, ref string, _ ...mobyclient.ImageInspectOption) (mobyclient.ImageInspectResult, error) {
					if ref != b {
						t.Fatalf("inspected mutable tag %s", ref)
					}
					return mobyclient.ImageInspectResult{InspectResponse: image.InspectResponse{ID: b, RepoDigests: tc.refs}}, nil
				},
			}
			driver := &Driver{client: f}
			if got := driver.deployedImageDigest(t.Context(), "mcp-weather", "registry.local/weather:v1"); got != tc.want {
				t.Fatalf("digest = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDockerResumeRecognizesSameManifestBehindTag(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(map[bool]string{true: "same manifest", false: "different manifest"}[same], func(t *testing.T) {
			actual := testfixture.Digest("a")
			if !same {
				actual = testfixture.Digest("b")
			}
			replacement := errors.New("replacement required")
			info := container.InspectResponse{
				ID: "existing-container", Config: &container.Config{Image: "registry.local/weather:v1", Labels: map[string]string{"mcp-platform.config-revision": "revision"}},
				State: &container.State{Running: true, Status: container.StateRunning}, ImageManifestDescriptor: &ocispec.Descriptor{Digest: digest.Digest(actual)},
				NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"mcp": {IPAddress: netip.MustParseAddr("10.0.0.4")}}},
			}
			f := &fakeDocker{
				containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
					return mobyclient.ContainerInspectResult{Container: info}, nil
				},
				containerCreate: func(context.Context, mobyclient.ContainerCreateOptions) (mobyclient.ContainerCreateResult, error) {
					return mobyclient.ContainerCreateResult{}, replacement
				},
			}
			driver := &Driver{client: f, healthTimeout: time.Second, probe: func(context.Context, string, time.Duration) bool { return true }}
			result, err := driver.Deploy(t.Context(), runtime.DeployInput{ID: "weather", Image: "registry.local/weather@" + testfixture.Digest("a"), ConfigRevision: "revision", Resume: true, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
			if same {
				if err != nil || result.ContainerID != info.ID || len(f.removedContainers) != 0 || len(f.createdContainers) != 0 {
					t.Fatalf("same manifest restarted: %+v, %v; removals %v", result, err, f.removedContainers)
				}
			} else if !errors.Is(err, replacement) {
				t.Fatalf("different manifest was reused: %+v, %v", result, err)
			}
		})
	}
}

func TestDockerResumeKnownInstanceWithLegacyConfigLabel(t *testing.T) {
	info := container.InspectResponse{
		ID:              "known-container",
		Config:          &container.Config{Image: "registry.local/weather:v1", Labels: map[string]string{"mcp-platform.config-revision": "legacy-revision"}},
		State:           &container.State{Running: true, Status: container.StateRunning},
		NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"mcp": {IPAddress: netip.MustParseAddr("10.0.0.4")}}},
	}
	f := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{Container: info}, nil
	}}
	driver := &Driver{client: f, healthTimeout: time.Second, probe: func(context.Context, string, time.Duration) bool { return true }}
	result, err := driver.Deploy(t.Context(), runtime.DeployInput{ID: "weather", Image: info.Config.Image, ConfigRevision: "new-revision", Resume: true,
		ResumeContainerID: info.ID, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
	if err != nil || result.ContainerID != info.ID || len(f.removedContainers) != 0 {
		t.Fatalf("known container was replaced: %+v, %v; removals %v", result, err, f.removedContainers)
	}
}

func TestDockerResumeInspectFailureDoesNotReplaceContainer(t *testing.T) {
	failure := errors.New("Docker API unavailable")
	f := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{}, failure
	}}
	driver := &Driver{client: f}
	_, err := driver.Deploy(t.Context(), runtime.DeployInput{ID: "weather", Image: "registry.local/weather:v1", Resume: true})
	if !errors.Is(err, failure) || len(f.removedContainers) != 0 {
		t.Fatalf("inspect failure removed container: %v; removals %v", err, f.removedContainers)
	}
}
