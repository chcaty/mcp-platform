package docker

import (
	"context"
	"errors"
	"strings"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/mcp-platform/manager/internal/runtime"
	mobyclient "github.com/moby/moby/client"
)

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
			driver, err := New(Options{Client: fake})
			if err != nil {
				t.Fatalf("NewDockerDriver: %v", err)
			}
			ctx := context.Background()
			if testCase.cancel {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			}
			err = driver.Remove(ctx, "test", runtime.RemoveOptions{})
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
