package process

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/mcp-platform/contracts"
)

// alive reports whether the child process is still running.
func (process *localProcess) alive() bool {
	select {
	case <-process.done:
		return false
	default:
		return process.pid > 0
	}
}

func (process *localProcess) setState(state contracts.DeploymentState) {
	process.stateMu.Lock()
	defer process.stateMu.Unlock()
	process.state = state
}

func (process *localProcess) currentState() contracts.DeploymentState {
	process.stateMu.Lock()
	defer process.stateMu.Unlock()
	return process.state
}

// source describes the running child, including its identity across restarts.
func (process *localProcess) source() Source {
	return Source{
		ServiceID:  process.spec.ServiceID,
		Spec:       process.spec,
		Enabled:    true,
		URL:        process.deployment().InternalURL,
		Generation: fmt.Sprintf("%d:%d", process.pid, process.startedAt.UnixNano()),
	}
}

// deployment renders the supervised process as a Deployment record.
func (process *localProcess) deployment() contracts.Deployment {
	state := process.currentState()
	if !process.alive() {
		state = contracts.DeploymentStopped
	}
	runtimeSpec := contracts.McpRuntimeSpec{
		Port:       process.port,
		HealthPath: process.healthPath,
		McpPath:    process.mcpPath,
	}
	updatedAt := time.Now().UTC().Format(time.RFC3339)
	return contracts.Deployment{
		ID:          process.spec.ServiceID,
		Driver:      "local",
		State:       state,
		InternalURL: fmt.Sprintf("http://127.0.0.1:%d%s", process.port, process.mcpPath),
		ContainerID: strconv.Itoa(process.pid),
		DeployedAt:  process.startedAt.Format(time.RFC3339),
		UpdatedAt:   updatedAt,
		Runtime:     &runtimeSpec,
	}
}

// --- persisted state ---

// localProcessState is the on-disk record of one supervised process. It lets a
// restarted Manager observe and stop a child it no longer has in memory.
type localProcessState struct {
	running     *os.Process               // only available while supervising this launch
	Owner       string                    `json:"owner,omitempty"`
	ServiceID   string                    `json:"serviceId"`
	PID         int                       `json:"pid"`
	Port        int                       `json:"port"`
	Command     []string                  `json:"command,omitempty"`
	Directory   string                    `json:"directory,omitempty"`
	HealthPath  string                    `json:"healthPath,omitempty"`
	MCPPath     string                    `json:"mcpPath,omitempty"`
	State       contracts.DeploymentState `json:"state"`
	InternalURL string                    `json:"internalUrl,omitempty"`
	StartedAt   string                    `json:"startedAt,omitempty"`
	UpdatedAt   string                    `json:"updatedAt,omitempty"`
}

// deployment renders a persisted state as a Deployment record.
func (state localProcessState) deployment() contracts.Deployment {
	runtimeSpec := contracts.McpRuntimeSpec{
		Port:       state.Port,
		HealthPath: state.HealthPath,
		McpPath:    state.MCPPath,
	}
	return contracts.Deployment{
		ID:          state.ServiceID,
		Driver:      "local",
		State:       state.State,
		InternalURL: state.InternalURL,
		ContainerID: strconv.Itoa(state.PID),
		DeployedAt:  state.StartedAt,
		UpdatedAt:   state.UpdatedAt,
		Runtime:     &runtimeSpec,
	}
}

func (p *Supervisor) statePath(serviceID string) string {
	return filepath.Join(p.root, serviceID, "process.json")
}

func (p *Supervisor) writeState(serviceID string, deployment contracts.Deployment, process *localProcess) error {
	state := localProcessState{
		Owner:       process.owner,
		ServiceID:   serviceID,
		PID:         process.pid,
		Port:        process.port,
		Command:     append(append([]string{}, process.command), process.args...),
		Directory:   process.directory,
		HealthPath:  process.healthPath,
		MCPPath:     process.mcpPath,
		State:       deployment.State,
		InternalURL: deployment.InternalURL,
		StartedAt:   deployment.DeployedAt,
		UpdatedAt:   deployment.UpdatedAt,
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := p.statePath(serviceID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".process-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (p *Supervisor) readState(serviceID string) (localProcessState, error) {
	var state localProcessState
	data, err := os.ReadFile(p.statePath(serviceID))
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if state.ServiceID != serviceID || state.PID <= 1 {
		return state, fmt.Errorf("invalid process record for %s", serviceID)
	}
	return state, nil
}

func (p *Supervisor) removeState(serviceID string) error {
	err := os.Remove(p.statePath(serviceID))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// sortDeployments orders deployments by id for deterministic output.
func sortDeployments(deployments []contracts.Deployment) []contracts.Deployment {
	sort.Slice(deployments, func(left, right int) bool { return deployments[left].ID < deployments[right].ID })
	return deployments
}
