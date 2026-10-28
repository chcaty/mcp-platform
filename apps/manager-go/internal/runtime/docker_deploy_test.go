package runtime

import (
	"context"
	"errors"
	"slices"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	mobyclient "github.com/moby/moby/client"
)

// TestDockerEnsureNetwork pins the network bootstrap: an existing network is left
// alone, a missing one is created, and losing a creation race surfaces as the
// Engine's conflict sentinel — treated as success, because the other deploy did
// the work. 这里的三个分支都依赖错误分类，只有哨兵值能走到。
func TestDockerEnsureNetwork(t *testing.T) {
	cases := []struct {
		name        string
		network     string
		inspectErr  error
		createErr   error
		wantError   bool
		wantCreated []string
	}{
		{name: "no network configured inspects nothing"},
		{name: "existing network is left alone", network: "mcp"},
		{
			name:        "missing network is created",
			network:     "mcp",
			inspectErr:  cerrdefs.ErrNotFound,
			wantCreated: []string{"mcp"},
		},
		{
			name:        "a concurrent creation is not a failure",
			network:     "mcp",
			inspectErr:  cerrdefs.ErrNotFound,
			createErr:   cerrdefs.ErrConflict,
			wantCreated: []string{"mcp"},
		},
		{
			name:       "another inspect failure is reported",
			network:    "mcp",
			inspectErr: errors.New("Cannot connect to Docker daemon"),
			wantError:  true,
		},
		{
			name:       "another create failure is reported",
			network:    "mcp",
			inspectErr: cerrdefs.ErrNotFound,
			createErr:  cerrdefs.ErrPermissionDenied,
			wantError:  true,
			// 创建被尝试过（记录会先追加），但失败要报出来。
			wantCreated: []string{"mcp"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := &fakeDocker{}
			if testCase.inspectErr != nil {
				fake.networkInspect = func(context.Context, string, mobyclient.NetworkInspectOptions) (mobyclient.NetworkInspectResult, error) {
					return mobyclient.NetworkInspectResult{}, testCase.inspectErr
				}
			}
			if testCase.createErr != nil {
				fake.networkCreate = func(context.Context, string, mobyclient.NetworkCreateOptions) (mobyclient.NetworkCreateResult, error) {
					return mobyclient.NetworkCreateResult{}, testCase.createErr
				}
			}
			driver, err := NewDockerDriver(DockerDriverOptions{Client: fake})
			if err != nil {
				t.Fatalf("NewDockerDriver: %v", err)
			}
			err = driver.ensureNetwork(context.Background(), testCase.network, func(string) {})
			if (err != nil) != testCase.wantError {
				t.Fatalf("ensureNetwork error = %v, wantError = %v", err, testCase.wantError)
			}
			if testCase.network == "" {
				if len(fake.inspectedNetworks) != 0 || len(fake.createdNetworks) != 0 {
					t.Fatalf("an empty network name touched the Engine: %v / %v", fake.inspectedNetworks, fake.createdNetworks)
				}
				return
			}
			if !slices.Equal(fake.inspectedNetworks, []string{testCase.network}) {
				t.Fatalf("inspected networks = %v, want [%s]", fake.inspectedNetworks, testCase.network)
			}
			if !slices.Equal(fake.createdNetworks, testCase.wantCreated) {
				t.Fatalf("created networks = %v, want %v", fake.createdNetworks, testCase.wantCreated)
			}
		})
	}
}
