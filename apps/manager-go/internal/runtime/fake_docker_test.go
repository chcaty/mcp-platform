package runtime

import (
	"context"
	"io"
	"iter"
	"strings"

	"github.com/moby/moby/api/types/jsonstream"
	mobyclient "github.com/moby/moby/client"
)

// fakeDocker is a dockerAPI backed by function fields, so a driver test can
// assert on the Engine calls the driver makes without a daemon.
//
// 每个方法对应一个可选的函数字段：字段非 nil 时由它给出结果（测试用它注入真实
// 结果或错误，例如 ContainerInspect 的 not-found、ImageInspect 的 error、
// NetworkCreate 的名字冲突）；字段为 nil 时方法记录调用并返回零值与 nil error。
// 两个例外在各自的方法上写明了理由：ImagePull 返回一个已完成的响应（真 Engine
// 不会给出 nil,nil，驱动会立刻调用 Wait），ContainerCreate 用请求里的名字当 ID
// （真 Engine 不会返回空 ID）。
//
// 记录的是 Engine 调用的实参——容器名、ContainerRemoveOptions、卷名、
// ContainerCreateOptions——而不是命令行切片：CLI 那层接缝（参数拼接）已经不存在，
// 现在能观察到的行为就是这些 API 调用本身。测试按顺序单 goroutine 使用，记录切片
// 没有加锁。
//
// 错误必须用 cerrdefs 的哨兵值注入：驱动用 cerrdefs.IsNotFound / IsConflict 分类，
// 靠字符串匹配的假客户端不会走到真实分支。
type fakeDocker struct {
	networkInspect   func(context.Context, string, mobyclient.NetworkInspectOptions) (mobyclient.NetworkInspectResult, error)
	networkCreate    func(context.Context, string, mobyclient.NetworkCreateOptions) (mobyclient.NetworkCreateResult, error)
	imageInspect     func(context.Context, string, ...mobyclient.ImageInspectOption) (mobyclient.ImageInspectResult, error)
	imagePull        func(context.Context, string, mobyclient.ImagePullOptions) (mobyclient.ImagePullResponse, error)
	containerInspect func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error)
	containerCreate  func(context.Context, mobyclient.ContainerCreateOptions) (mobyclient.ContainerCreateResult, error)
	containerStart   func(context.Context, string, mobyclient.ContainerStartOptions) (mobyclient.ContainerStartResult, error)
	containerRemove  func(context.Context, string, mobyclient.ContainerRemoveOptions) (mobyclient.ContainerRemoveResult, error)
	containerLogs    func(context.Context, string, mobyclient.ContainerLogsOptions) (mobyclient.ContainerLogsResult, error)
	volumeRemove     func(context.Context, string, mobyclient.VolumeRemoveOptions) (mobyclient.VolumeRemoveResult, error)
	close            func() error

	// 以下切片按调用顺序记录实参，供测试断言。
	removedContainers   []string
	removeOptions       []mobyclient.ContainerRemoveOptions
	removedVolumes      []string
	createdContainers   []mobyclient.ContainerCreateOptions
	startedContainers   []string
	inspectedNetworks   []string
	createdNetworks     []string
	pulledImages        []string
	inspectedImages     []string
	inspectedContainers []string
}

// Interface assertion: the fake satisfies the same seam the real client does.
var _ dockerAPI = (*fakeDocker)(nil)

func (f *fakeDocker) NetworkInspect(ctx context.Context, networkID string, options mobyclient.NetworkInspectOptions) (mobyclient.NetworkInspectResult, error) {
	f.inspectedNetworks = append(f.inspectedNetworks, networkID)
	if f.networkInspect != nil {
		return f.networkInspect(ctx, networkID, options)
	}
	return mobyclient.NetworkInspectResult{}, nil
}

func (f *fakeDocker) NetworkCreate(ctx context.Context, name string, options mobyclient.NetworkCreateOptions) (mobyclient.NetworkCreateResult, error) {
	f.createdNetworks = append(f.createdNetworks, name)
	if f.networkCreate != nil {
		return f.networkCreate(ctx, name, options)
	}
	return mobyclient.NetworkCreateResult{}, nil
}

func (f *fakeDocker) ImageInspect(ctx context.Context, imageID string, inspectOpts ...mobyclient.ImageInspectOption) (mobyclient.ImageInspectResult, error) {
	f.inspectedImages = append(f.inspectedImages, imageID)
	if f.imageInspect != nil {
		return f.imageInspect(ctx, imageID, inspectOpts...)
	}
	return mobyclient.ImageInspectResult{}, nil
}

func (f *fakeDocker) ImagePull(ctx context.Context, refStr string, options mobyclient.ImagePullOptions) (mobyclient.ImagePullResponse, error) {
	f.pulledImages = append(f.pulledImages, refStr)
	if f.imagePull != nil {
		return f.imagePull(ctx, refStr, options)
	}
	// 真 Engine 不会返回 (nil, nil)：驱动紧接着会调用 response.Wait，返回零值会让
	// 一个没有覆盖 ImagePull 的测试 panic 而不是失败。所以默认给一个立即完成的
	// 响应，与"已完成的匿名拉取"同义。
	return &fakeImagePullResponse{}, nil
}

func (f *fakeDocker) ContainerInspect(ctx context.Context, containerID string, options mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
	f.inspectedContainers = append(f.inspectedContainers, containerID)
	if f.containerInspect != nil {
		return f.containerInspect(ctx, containerID, options)
	}
	return mobyclient.ContainerInspectResult{}, nil
}

func (f *fakeDocker) ContainerCreate(ctx context.Context, options mobyclient.ContainerCreateOptions) (mobyclient.ContainerCreateResult, error) {
	f.createdContainers = append(f.createdContainers, options)
	if f.containerCreate != nil {
		return f.containerCreate(ctx, options)
	}
	// 默认复述请求里的名字作为 ID：调用方需要用创建结果去 Start。
	return mobyclient.ContainerCreateResult{ID: options.Name}, nil
}

func (f *fakeDocker) ContainerStart(ctx context.Context, containerID string, options mobyclient.ContainerStartOptions) (mobyclient.ContainerStartResult, error) {
	f.startedContainers = append(f.startedContainers, containerID)
	if f.containerStart != nil {
		return f.containerStart(ctx, containerID, options)
	}
	return mobyclient.ContainerStartResult{}, nil
}

func (f *fakeDocker) ContainerRemove(ctx context.Context, containerID string, options mobyclient.ContainerRemoveOptions) (mobyclient.ContainerRemoveResult, error) {
	f.removedContainers = append(f.removedContainers, containerID)
	f.removeOptions = append(f.removeOptions, options)
	if f.containerRemove != nil {
		return f.containerRemove(ctx, containerID, options)
	}
	return mobyclient.ContainerRemoveResult{}, nil
}

func (f *fakeDocker) ContainerLogs(ctx context.Context, containerID string, options mobyclient.ContainerLogsOptions) (mobyclient.ContainerLogsResult, error) {
	if f.containerLogs != nil {
		return f.containerLogs(ctx, containerID, options)
	}
	return io.NopCloser(strings.NewReader("")), nil
}

func (f *fakeDocker) VolumeRemove(ctx context.Context, volumeID string, options mobyclient.VolumeRemoveOptions) (mobyclient.VolumeRemoveResult, error) {
	f.removedVolumes = append(f.removedVolumes, volumeID)
	if f.volumeRemove != nil {
		return f.volumeRemove(ctx, volumeID, options)
	}
	return mobyclient.VolumeRemoveResult{}, nil
}

func (f *fakeDocker) Close() error {
	if f.close != nil {
		return f.close()
	}
	return nil
}

// fakeImagePullResponse is a completed pull: the body is empty and Wait returns
// immediately, which is all the driver reads.
type fakeImagePullResponse struct{}

func (r *fakeImagePullResponse) Read([]byte) (int, error) { return 0, io.EOF }
func (r *fakeImagePullResponse) Close() error             { return nil }
func (r *fakeImagePullResponse) Wait(context.Context) error {
	return nil
}
func (r *fakeImagePullResponse) JSONMessages(context.Context) iter.Seq2[jsonstream.Message, error] {
	return func(func(jsonstream.Message, error) bool) {}
}
