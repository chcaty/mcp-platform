package testfixture

import (
	"context"
	"strings"

	"github.com/mcp-platform/manager/internal/build"
)

type BuildExecutor struct{}

func (BuildExecutor) Probe(context.Context) (build.BuildkitStatus, error) {
	return build.BuildkitStatus{Builder: "fake-builder", Status: build.BuildkitOK, Detail: "driver: docker-container · status: running"}, nil
}

func (BuildExecutor) Build(_ context.Context, _ build.ExecutionInput, onLog func(string)) (build.ExecutionResult, error) {
	if onLog != nil {
		onLog("fake build complete")
	}
	return build.ExecutionResult{Digest: "sha256:" + strings.Repeat("0", 64)}, nil
}
