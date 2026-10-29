package architecture

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type composeService struct {
	Volumes  []string `yaml:"volumes"`
	GroupAdd []string `yaml:"group_add"`
}

func loadCompose(t *testing.T) map[string]composeService {
	t.Helper()
	var document struct {
		Services map[string]composeService `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, repoRoot(t), "deploy/docker/compose.yaml")), &document); err != nil {
		t.Fatal(err)
	}
	return document.Services
}

func TestComposeDefaultDockerRuntimeCanReachEngine(t *testing.T) {
	services := loadCompose(t)
	manager := services["manager-go"]
	socket := false
	for _, mount := range manager.Volumes {
		if mount == "/var/run/docker.sock:/var/run/docker.sock" {
			socket = true
		}
	}
	if !socket {
		t.Error("default Docker driver has no Engine socket mounted in Manager")
	}
	group := false
	for _, value := range manager.GroupAdd {
		group = group || strings.Contains(value, "DOCKER_GID")
	}
	if !group {
		t.Error("nonroot Manager cannot select the host Docker socket group")
	}
	for _, mount := range services["gateway-go"].Volumes {
		if strings.Contains(mount, "docker.sock") {
			t.Error("Gateway does not use the Engine and must not inherit its socket")
		}
	}
}
