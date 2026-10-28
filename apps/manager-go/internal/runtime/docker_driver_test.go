package runtime

import (
	"testing"
)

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
