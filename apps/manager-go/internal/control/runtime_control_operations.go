package control

import (
	"errors"
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/runtime"
)

// handleDeploy runs one deploy request against the driver.
func (s *RuntimeControlServer) handleDeploy(w http.ResponseWriter, r *http.Request, request map[string]any) {
	if s.driver == nil {
		writeRuntimeControlUnavailable(w, "Runtime driver")
		return
	}
	var input runtimeDeployRequest
	if err := decodeRuntimeControlRequest(request, &input); err != nil {
		writeRuntimeControlBadRequest(w, err)
		return
	}
	if input.ID == "" {
		writeRuntimeControlBadRequest(w, errors.New("id is required"))
		return
	}
	// The configured namespace is the fallback, exactly like the in-process
	// Runtime Control server's `input.namespace || this.namespace`.
	namespace := input.Namespace
	if namespace == "" {
		namespace = s.namespace
	}
	stream := newRuntimeControlStream(w, wantsRuntimeControlStream(r))
	result, err := s.driver.Deploy(r.Context(), runtime.DeployInput{
		ID:             input.ID,
		Image:          input.Image,
		Runtime:        input.Runtime,
		Network:        input.Network,
		Namespace:      namespace,
		OnLog:          stream.log,
		Resume:         input.Resume,
		ConfigRevision: input.ConfigRevision,
	})
	if err != nil {
		stream.fail(err)
		return
	}
	stream.result(map[string]any{"containerId": result.ContainerID, "internalUrl": result.InternalURL})
}

// handleRemove stops and forgets one instance. `purgeStorage` (with the volume
// names of the deployed runtime spec) opts into deleting the instance's PVCs /
// named volumes; leaving it out — the protocol's default — keeps the data.
func (s *RuntimeControlServer) handleRemove(w http.ResponseWriter, r *http.Request, request map[string]any) {
	if s.driver == nil {
		writeRuntimeControlUnavailable(w, "Runtime driver")
		return
	}
	var input runtimeRemoveRequest
	if err := decodeRuntimeControlRequest(request, &input); err != nil {
		writeRuntimeControlBadRequest(w, err)
		return
	}
	if input.ID == "" {
		writeRuntimeControlBadRequest(w, errors.New("id is required"))
		return
	}
	options := runtime.RemoveOptions{PurgeStorage: input.PurgeStorage}
	for _, volumeName := range input.Volumes {
		if volumeName != "" {
			options.Volumes = append(options.Volumes, volumeName)
		}
	}
	if err := s.driver.Remove(r.Context(), input.ID, options); err != nil {
		writeRuntimeControlDriverError(w, runtimeControlOpRemove, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"id": input.ID, "removed": true})
}

// handleStatus reports the observed state of one instance.
func (s *RuntimeControlServer) handleStatus(w http.ResponseWriter, r *http.Request, request map[string]any) {
	if s.driver == nil {
		writeRuntimeControlUnavailable(w, "Runtime driver")
		return
	}
	id := runtimeControlString(request, "id")
	if id == "" {
		writeRuntimeControlBadRequest(w, errors.New("id is required"))
		return
	}
	status, err := s.driver.Status(r.Context(), id)
	if err != nil {
		writeRuntimeControlDriverError(w, runtimeControlOpStatus, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "status": string(status)})
}

// handleLogs reads the log tail of one instance.
func (s *RuntimeControlServer) handleLogs(w http.ResponseWriter, r *http.Request, request map[string]any) {
	if s.driver == nil {
		writeRuntimeControlUnavailable(w, "Runtime driver")
		return
	}
	var input runtimeLogsRequest
	if err := decodeRuntimeControlRequest(request, &input); err != nil {
		writeRuntimeControlBadRequest(w, err)
		return
	}
	if input.ID == "" {
		writeRuntimeControlBadRequest(w, errors.New("id is required"))
		return
	}
	result, err := s.driver.Logs(r.Context(), input.ID, runtime.LogsOptions{Lines: input.Lines, Since: input.Since})
	if err != nil {
		writeRuntimeControlDriverError(w, runtimeControlOpLogs, err)
		return
	}
	lines := result.Lines
	if lines == nil {
		lines = []string{}
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"id": input.ID, "lines": lines, "missing": result.Missing})
}

// handleListPods enumerates the directly addressable replicas of one instance.
func (s *RuntimeControlServer) handleListPods(w http.ResponseWriter, r *http.Request, request map[string]any) {
	if s.driver == nil {
		writeRuntimeControlUnavailable(w, "Runtime driver")
		return
	}
	var input runtimeListPodsRequest
	if err := decodeRuntimeControlRequest(request, &input); err != nil {
		writeRuntimeControlBadRequest(w, err)
		return
	}
	if input.ID == "" {
		writeRuntimeControlBadRequest(w, errors.New("id is required"))
		return
	}
	pods, err := s.driver.ListPods(r.Context(), input.ID, input.Runtime)
	if err != nil {
		writeRuntimeControlDriverError(w, runtimeControlOpListPods, err)
		return
	}
	if pods == nil {
		pods = []contracts.DeploymentPod{}
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"id": input.ID, "pods": pods})
}

// handleBuild executes one image build, streaming its output.
func (s *RuntimeControlServer) handleBuild(w http.ResponseWriter, r *http.Request, request map[string]any) {
	if s.builder == nil {
		writeRuntimeControlUnavailable(w, "Image builder")
		return
	}
	// The dispatch members are not part of the build request.
	delete(request, "op")
	delete(request, "operation")
	stream := newRuntimeControlStream(w, wantsRuntimeControlStream(r))
	result, err := s.builder.Build(r.Context(), request, stream.log)
	if err != nil {
		stream.fail(err)
		return
	}
	stream.result(result)
}

// handleProbeBuilder reports whether the configured builder is usable.
func (s *RuntimeControlServer) handleProbeBuilder(w http.ResponseWriter, r *http.Request) {
	if s.builder == nil {
		writeRuntimeControlUnavailable(w, "Image builder")
		return
	}
	result, err := s.builder.Probe(r.Context())
	if err != nil {
		writeRuntimeControlDriverError(w, runtimeControlOpProbeBuilder, err)
		return
	}
	if result == nil {
		result = map[string]any{}
	}
	platform.WriteJSON(w, http.StatusOK, result)
}

// runtimeDeployRequest is the `deploy` payload. It mirrors RuntimeDeployInput.
type runtimeDeployRequest struct {
	ID             string                   `json:"id"`
	Image          string                   `json:"image"`
	Runtime        contracts.McpRuntimeSpec `json:"runtime"`
	Network        string                   `json:"network"`
	Namespace      string                   `json:"namespace"`
	Resume         bool                     `json:"resume"`
	ConfigRevision string                   `json:"configRevision"`
}

// runtimeRemoveRequest is the `remove` payload. It mirrors RuntimeRemoveOptions:
// the omitted fields are the default teardown, which keeps the volumes.
type runtimeRemoveRequest struct {
	ID           string   `json:"id"`
	PurgeStorage bool     `json:"purgeStorage"`
	Volumes      []string `json:"volumes"`
}

// runtimeLogsRequest is the `logs` payload. It mirrors RuntimeLogsOptions.
type runtimeLogsRequest struct {
	ID    string `json:"id"`
	Lines int    `json:"lines"`
	Since string `json:"since"`
}

// runtimeListPodsRequest is the `listPods` payload.
type runtimeListPodsRequest struct {
	ID      string                   `json:"id"`
	Runtime contracts.McpRuntimeSpec `json:"runtime"`
}
