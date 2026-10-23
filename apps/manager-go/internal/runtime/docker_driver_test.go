package runtime

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/mcp-platform/contracts"
	"github.com/moby/moby/api/types/container"
	mobyclient "github.com/moby/moby/client"
)

// TestDockerContainerName pins the deterministic container name: every MCP
// container must carry the `mcp-` prefix so `docker ps -f name=mcp-` finds it.
func TestDockerContainerName(t *testing.T) {
	cases := map[string]string{
		"abc":        "mcp-abc",
		"mcp-1":      "mcp-mcp-1",
		"repo/mcp-2": "mcp-repo/mcp-2",
	}
	for id, want := range cases {
		if got := dockerContainerName(id); got != want {
			t.Errorf("dockerContainerName(%q) = %q, want %q", id, got, want)
		}
	}
}

// TestInternalURL covers the single- vs multi-endpoint derivation: a
// multi-endpoint manifest publishes the container base URL, while a manifest
// with at most one endpoint appends the Gateway path.
func TestInternalURL(t *testing.T) {
	const base = "http://172.18.0.5:8080"
	cases := []struct {
		name string
		spec contracts.McpRuntimeSpec
		want string
	}{
		{
			name: "no endpoints uses the default gateway path",
			spec: contracts.McpRuntimeSpec{Port: 8080},
			want: base + "/mcp",
		},
		{
			name: "declared mcpPath wins",
			spec: contracts.McpRuntimeSpec{Port: 8080, McpPath: "/sse"},
			want: base + "/sse",
		},
		{
			name: "single endpoint publishes the base URL",
			spec: contracts.McpRuntimeSpec{Port: 8080, Endpoints: []contracts.McpEndpointSpec{{Path: "/one"}}},
			want: base,
		},
		{
			name: "multiple endpoints publish the base URL",
			spec: contracts.McpRuntimeSpec{Port: 8080, Endpoints: []contracts.McpEndpointSpec{{Path: "/one"}, {Path: "/two"}}},
			want: base,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := internalURL(base, testCase.spec); got != testCase.want {
				t.Fatalf("internalURL() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestDockerResourceLimits pins the Engine limit construction, including the
// "unset" encodings the JSON contract uses (omitempty).
//
// 旧测试断言的是 `--cpus/--memory` 旗标；CLI 被删除后，同样的字符串在
// dockerResourceLimits 里被解析成 NanoCPUs 与字节数，因此这里的期望值改为
// container.Resources（2 CPU = 2e9 NanoCPUs，"512m" = 512 MiB）。
func TestDockerResourceLimits(t *testing.T) {
	cases := []struct {
		name      string
		resources *contracts.McpDockerResources
		want      container.Resources
		wantError bool
	}{
		{name: "nil resources are unset", resources: nil},
		{
			name:      "unset fields are unset",
			resources: &contracts.McpDockerResources{},
		},
		{
			name:      "cpu count",
			resources: &contracts.McpDockerResources{CPUs: 2},
			want:      container.Resources{NanoCPUs: 2_000_000_000},
		},
		{
			name:      "fractional cpu",
			resources: &contracts.McpDockerResources{CPUs: 1.5},
			want:      container.Resources{NanoCPUs: 1_500_000_000},
		},
		{
			name:      "memory megabytes",
			resources: &contracts.McpDockerResources{Memory: "512m"},
			want:      container.Resources{Memory: 512 * 1024 * 1024},
		},
		{
			name:      "cpu and memory together",
			resources: &contracts.McpDockerResources{CPUs: 4, Memory: "2g"},
			want:      container.Resources{NanoCPUs: 4_000_000_000, Memory: 2 * 1024 * 1024 * 1024},
		},
		{
			name:      "negative cpu is rejected",
			resources: &contracts.McpDockerResources{CPUs: -1},
			wantError: true,
		},
		{
			name:      "unparseable memory is rejected",
			resources: &contracts.McpDockerResources{Memory: "512 megabytes"},
			wantError: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := dockerResourceLimits(testCase.resources)
			if testCase.wantError {
				if err == nil {
					t.Fatalf("dockerResourceLimits(%+v) = %+v, want an error", testCase.resources, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("dockerResourceLimits(%+v) error = %v", testCase.resources, err)
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("dockerResourceLimits(%+v) = %+v, want %+v", testCase.resources, got, testCase.want)
			}
		})
	}
}

// TestSplitLogLines covers the docker/kubectl log-line splitting, including
// CRLF and blank-line handling.
func TestSplitLogLines(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "empty", input: "", want: nil},
		{name: "single line", input: "hello", want: []string{"hello"}},
		{name: "lf separated", input: "a\nb\nc", want: []string{"a", "b", "c"}},
		{name: "crlf separated", input: "a\r\nb\r\n", want: []string{"a", "b"}},
		{name: "blank lines dropped", input: "a\n\n\nb\n", want: []string{"a", "b"}},
		{name: "trailing newline only", input: "\n", want: nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := splitLogLines(testCase.input)
			if len(got) == 0 && len(testCase.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("splitLogLines(%q) = %#v, want %#v", testCase.input, got, testCase.want)
			}
		})
	}
}

// TestDockerDriverKind pins the driver kind string other packages switch on, and
// that the injected Engine client is what the driver keeps talking to.
//
// `driver.binary` 随 CLI 接缝一起消失，取而代之的可观察状态是注入的 client；
// 生产路径（不注入）必须能凭环境构造出一个非 nil client，且不打开连接。
func TestDockerDriverKind(t *testing.T) {
	fake := &fakeDocker{}
	driver, err := NewDockerDriver(DockerDriverOptions{Network: "mcp", Client: fake})
	if err != nil {
		t.Fatalf("NewDockerDriver: %v", err)
	}
	if got := driver.Kind(); got != "docker" {
		t.Fatalf("Kind() = %q, want %q", got, "docker")
	}
	if got := driver.network; got != "mcp" {
		t.Fatalf("network = %q, want %q", got, "mcp")
	}
	if driver.client != dockerAPI(fake) {
		t.Fatalf("client = %#v, want the injected fake", driver.client)
	}

	custom, err := NewDockerDriver(DockerDriverOptions{})
	if err != nil {
		t.Fatalf("NewDockerDriver without an injected client: %v", err)
	}
	if custom.client == nil {
		t.Fatal("client = nil, want a client built from the environment")
	}
}

// TestDockerStatusReportsAMissingContainer pins the not-found classification on
// the inspect path. 旧测试用 stderr 文本表达"没有这个容器"；现在 Engine 返回的是
// errdefs 哨兵，fakeDocker 注入的正是它，所以这里走的是驱动真实的 IsNotFound 分支。
func TestDockerStatusReportsAMissingContainer(t *testing.T) {
	fake := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{}, cerrdefs.ErrNotFound
	}}
	driver, err := NewDockerDriver(DockerDriverOptions{Client: fake})
	if err != nil {
		t.Fatalf("NewDockerDriver: %v", err)
	}
	status, err := driver.Status(context.Background(), "weather")
	if err != nil {
		t.Fatalf("Status() error = %v, want nil for a missing container", err)
	}
	if status != StatusMissing {
		t.Fatalf("Status() = %q, want %q", status, StatusMissing)
	}
	if !slices.Equal(fake.inspectedContainers, []string{"mcp-weather"}) {
		t.Fatalf("inspected containers = %v, want [mcp-weather]", fake.inspectedContainers)
	}
}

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
