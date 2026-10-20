package runtime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	mobyclient "github.com/moby/moby/client"
)

// The test binary serves as a real child that owns its assigned port.
func TestLocalHTTPChild(t *testing.T) {
	if os.Getenv("MCP_TEST_HTTP_CHILD") != "1" {
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
	if err != nil {
		t.Fatal(err)
	}
	if err := http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})); err != nil {
		t.Fatal(err)
	}
}

func TestLocalReconcileReusesOwnListenerAndRestartsChangedEnvironment(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, fixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "automatic port", true: "fixed port"}[fixed], func(t *testing.T) {
			provider := NewLocalProcessProvider(LocalProcessOptions{Root: t.TempDir(), StartTimeout: 5 * time.Second})
			t.Cleanup(func() { _ = provider.StopAll(context.Background()) })
			port := 0
			if fixed {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				port = listener.Addr().(*net.TCPAddr).Port
				_ = listener.Close()
			}
			spec := LocalProcessSpec{ServiceID: "server", Command: []string{executable, "-test.run=^TestLocalHTTPChild$"},
				Directory: t.TempDir(), Port: port, McpPath: "/mcp", Env: map[string]string{"MCP_TEST_HTTP_CHILD": "1", "MODE": "old"}}
			sources := []LocalProcessSource{{ServiceID: "server", Enabled: true, Spec: spec}}
			if _, err := provider.Reconcile(context.Background(), sources); err != nil {
				t.Fatal(err)
			}
			first := provider.process("server")
			if first == nil {
				t.Fatalf("child did not start: %v", provider.ReconcileError("server"))
			}
			if _, err := provider.Reconcile(context.Background(), sources); err != nil {
				t.Fatal(err)
			}
			if second := provider.process("server"); second != first {
				t.Fatal("identical reconcile replaced its healthy child")
			}
			sources[0].Spec.Env = map[string]string{"MCP_TEST_HTTP_CHILD": "1", "MODE": "new"}
			if _, err := provider.Reconcile(context.Background(), sources); err != nil {
				t.Fatal(err)
			}
			second := provider.process("server")
			if second == nil || second == first || first.alive() {
				t.Fatalf("environment change did not replace the child: %v", provider.ReconcileError("server"))
			}
			if second.port != first.port {
				t.Fatal("replacement did not retain the assigned port")
			}
		})
	}
}

func TestLocalReconcileReusesResolvedPortPlaceholder(t *testing.T) {
	provider := localTestProvider(t)
	sources := []LocalProcessSource{{ServiceID: "placeholder", Enabled: true, Spec: LocalProcessSpec{
		ServiceID: "placeholder", Directory: t.TempDir(), Command: []string{"/bin/sh", "-c", "sleep 300 # ${PORT}"},
	}}}
	_, _ = provider.Reconcile(context.Background(), sources)
	first := provider.process("placeholder")
	if first == nil {
		t.Fatal(provider.ReconcileError("placeholder"))
	}
	_, _ = provider.Reconcile(context.Background(), sources)
	if provider.process("placeholder") != first {
		t.Fatal("resolved port placeholder caused a restart")
	}
	sources[0].Spec.Command = []string{"/bin/sh", "-c", "sleep 299 # ${PORT}"}
	_, _ = provider.Reconcile(context.Background(), sources)
	if next := provider.process("placeholder"); next == nil || next == first {
		t.Fatal("changed command did not replace the child")
	}
}

// TestDockerRemoveDistinguishesMissingContainerAndRuntimeFailure 断言 Remove 的两个
// 语义分界：容器已经不在是正常读数，真正的 Engine 失败要报出来。
//
// 旧版本用 dockerCommandResult 的退出码 + stderr 文本（"No such container"）驱动
// driver.run；CLI 接缝已删除，驱动现在拿到的是 Engine 的类型化错误，因此这里改为
// 用 fakeDocker 注入 cerrdefs 哨兵（not-found）与普通错误，断言的是分类路径本身，
// 而不是字符串匹配。
func TestDockerRemoveDistinguishesMissingContainerAndRuntimeFailure(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		removeErr error
		cancel    bool
		wantError bool
	}{
		{name: "removed"},
		{name: "already absent", removeErr: cerrdefs.ErrNotFound},
		{name: "daemon unavailable", removeErr: errors.New("Cannot connect to Docker daemon"), wantError: true},
		{name: "permission denied", removeErr: cerrdefs.ErrPermissionDenied, wantError: true},
		// 上下文取消优先于 Engine 错误：调用方要拿到 context 错误才能正确重试。
		{name: "cancelled context", removeErr: errors.New("permission denied"), cancel: true, wantError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fake := &fakeDocker{}
			if testCase.removeErr != nil {
				fake.containerRemove = func(_ context.Context, _ string, _ mobyclient.ContainerRemoveOptions) (mobyclient.ContainerRemoveResult, error) {
					return mobyclient.ContainerRemoveResult{}, testCase.removeErr
				}
			}
			driver, err := NewDockerDriver(DockerDriverOptions{Client: fake})
			if err != nil {
				t.Fatalf("NewDockerDriver: %v", err)
			}
			ctx := context.Background()
			if testCase.cancel {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			}
			err = driver.Remove(ctx, "test", RemoveOptions{})
			if (err != nil) != testCase.wantError {
				t.Fatalf("Remove error = %v, wantError = %v", err, testCase.wantError)
			}
			if testCase.cancel && !errors.Is(err, context.Canceled) {
				t.Fatalf("Remove error = %v, want the context error", err)
			}
			if testCase.wantError && !testCase.cancel && !strings.Contains(err.Error(), "mcp-test") {
				t.Fatalf("Remove error = %v, want it to mention the container name", err)
			}
			// 驱动对容器的唯一操作是强制删除 mcp-test：旧测试断言的 {"rm","-f",...}
			// 现在等价于这次 Engine 调用。
			if len(fake.removedContainers) != 1 || fake.removedContainers[0] != "mcp-test" {
				t.Fatalf("container removes = %v, want [mcp-test]", fake.removedContainers)
			}
			if len(fake.removeOptions) != 1 || !fake.removeOptions[0].Force {
				t.Fatalf("remove options = %+v, want Force", fake.removeOptions)
			}
			if len(fake.removedVolumes) != 0 {
				t.Fatalf("a plain remove touched volumes: %v", fake.removedVolumes)
			}
		})
	}
}

// 旧文件里还有两个驱动 `dockerBuildExecutor.run` / `newBuildLogWriter` 的用例
// （TestBuildExecutorFlushesFinalOutputOnSuccessAndFailure、
// TestBuildLogFlushIsIdempotent）：CLI 接缝与那个行缓冲写入器都已删除。它们
// 断言的两件事——输出末尾未换行的残片在成功与失败路径上都会被刷出、flush 可以重复
// 调用——现在由 buildkitexec/logs_test.go 里的 buildLogPump 用例覆盖
// （未终止的尾部由 flush() 写出，且 flush() 幂等）。
