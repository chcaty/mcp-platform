package process

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestRecoveredGroupDoesNotClaimOrStopAnotherProcess(t *testing.T) {
	supervisor := NewSupervisor(Options{Root: t.TempDir()})
	other := exec.Command("sleep", "300")
	setProcessGroup(other)
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = other.Wait(); close(done) }()
	t.Cleanup(func() { _ = other.Process.Kill(); <-done })
	state := localProcessState{ServiceID: "alpha", PID: other.Process.Pid, Directory: t.TempDir(), Command: []string{"sleep", "300"}, Port: 8080}
	path := supervisor.statePath("alpha")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got, _ := supervisor.Status(t.Context(), "alpha"); got == contracts.DeploymentHealthy {
		t.Error("unrelated process reported healthy")
	}
	if got := supervisor.List(); len(got) != 0 {
		t.Errorf("unrelated process listed: %v", got)
	}
	if err := supervisor.Stop(t.Context(), "alpha"); err == nil {
		t.Error("unverified live group was treated as owned")
	}
	if err := other.Process.Signal(syscall.Signal(0)); err != nil {
		t.Errorf("unrelated process was signalled: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("lost the unverified state: %v", err)
	}
}

func TestRecoveredGroupStopsRecordedService(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "current"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			first := localTestSupervisor(t)
			// A direct executable keeps the legacy launch command reproducible.
			sources := []Source{{ServiceID: "alpha", Enabled: true, Spec: Spec{ServiceID: "alpha", Directory: t.TempDir(), Command: []string{"sleep", "300"}}}}
			if active, err := first.Reconcile(t.Context(), sources); err != nil || len(active) != 1 {
				t.Fatalf("start: %v %v", active, err)
			}
			state, err := first.readState("alpha")
			if err != nil {
				t.Fatal(err)
			}
			if legacy {
				// The Manager runtime image has no ps or other userland utilities.
				t.Setenv("PATH", t.TempDir())
				path := first.statePath("alpha")
				state.Owner = ""
				raw, err := json.Marshal(state)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			restarted := NewSupervisor(Options{Root: first.root})
			restarted.probe = func(context.Context, string, time.Duration) bool { return true }
			if got, err := restarted.Status(t.Context(), "alpha"); err != nil || got != contracts.DeploymentHealthy {
				t.Fatalf("owned process status: %v %v", got, err)
			}
			if err := restarted.Stop(t.Context(), "alpha"); err != nil {
				t.Fatal(err)
			}
			if processGroupAlive(state.PID) {
				t.Error("owned group still live")
			}
		})
	}
}

func TestRecoveredGroupRejectsEmptyScanOfLiveGroup(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	// Simulate a child forked after /proc was listed and a parent that exited
	// before its stat could be read. The kernel still reports a live group.
	if _, err := scanGroup(cmd.Process.Pid, nil); !errors.Is(err, errGroupUnobserved) {
		t.Fatalf("empty sample of existing group: %v", err)
	}
}

func TestRecoveredGroupStopsChildForkedDuringTerm(t *testing.T) {
	first := localTestSupervisor(t)
	dir := t.TempDir()
	script := `trap 'sleep 8 </dev/null >/dev/null 2>&1 & touch spawned; exit 0' TERM; while :; do sleep 0.1; done`
	spec := Spec{ServiceID: "alpha", Directory: dir, Command: []string{"sh", "-c", script}}
	if active, err := first.Reconcile(t.Context(), []Source{{ServiceID: "alpha", Enabled: true, Spec: spec}}); err != nil || len(active) != 1 {
		t.Fatalf("start: %v %v", active, err)
	}
	restarted := NewSupervisor(Options{Root: first.root})
	if err := restarted.Stop(t.Context(), "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "spawned")); err != nil {
		t.Fatalf("TERM handler did not fork a successor: %v", err)
	}
	if _, err := os.Stat(first.statePath("alpha")); !os.IsNotExist(err) {
		t.Fatalf("completed shutdown retained state: %v", err)
	}
}

func TestRecoveredGroupFindsSurvivorAfterLauncherExits(t *testing.T) {
	first := localTestSupervisor(t)
	// The launcher outlives the health check, then exits on demand. Its child
	// retains the group but redirects stdio so exec.Wait can reap the leader.
	dir := t.TempDir()
	script := `sleep 300 </dev/null >/dev/null 2>&1 & while [ ! -f exit ]; do sleep 0.05; done`
	spec := Spec{ServiceID: "alpha", Directory: dir, Command: []string{"sh", "-c", script}}
	if active, err := first.Reconcile(t.Context(), []Source{{ServiceID: "alpha", Enabled: true, Spec: spec}}); err != nil || len(active) != 1 {
		t.Fatalf("start: %v %v", active, err)
	}
	proc := first.process("alpha")
	if err := os.WriteFile(filepath.Join(dir, "exit"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-proc.done:
	case <-time.After(5 * time.Second):
		t.Fatal("launcher did not exit")
	}
	restarted := NewSupervisor(Options{Root: first.root})
	if got := restarted.List(); len(got) != 1 {
		t.Fatalf("lost surviving child: %v", got)
	}
	if err := restarted.Stop(t.Context(), "alpha"); err != nil {
		t.Fatal(err)
	}
	if got := restarted.List(); len(got) != 0 {
		t.Fatalf("surviving child after stop: %v", got)
	}
}

func TestRecoveredGroupRejectsStaleLaunchIdentity(t *testing.T) {
	first := localTestSupervisor(t)
	spec := Spec{ServiceID: "alpha", Directory: t.TempDir(), Command: []string{"sleep", "300"}}
	if active, err := first.Reconcile(t.Context(), []Source{{ServiceID: "alpha", Enabled: true, Spec: spec}}); err != nil || len(active) != 1 {
		t.Fatalf("start: %v %v", active, err)
	}
	original, err := first.readState("alpha")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*localProcessState)
	}{
		{"different nonce", func(state *localProcessState) { state.Owner = "previous generation" }},
		{"legacy pid reused for same command", func(state *localProcessState) {
			state.Owner = ""
			state.StartedAt = "2000-01-01T00:00:00Z"
			state.UpdatedAt = state.StartedAt
		}},
		{"wrong service", func(state *localProcessState) { state.ServiceID = "other" }},
		{"reserved process group", func(state *localProcessState) { state.PID = 1 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := original
			test.change(&state)
			raw, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(first.statePath("alpha"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			restarted := NewSupervisor(Options{Root: first.root})
			if got, err := restarted.Status(t.Context(), "alpha"); err == nil || got != contracts.DeploymentError {
				t.Fatalf("stale record: status %v, error %v", got, err)
			}
			// For the reserved pgid verify read rejection without issuing any
			// destructive syscall even if the validation regresses.
			if state.PID > 1 {
				if err := restarted.Stop(t.Context(), "alpha"); err == nil {
					t.Fatal("stopped unverified group")
				}
			}
			if !first.process("alpha").alive() {
				t.Fatal("unverified process exited")
			}
		})
	}
}
