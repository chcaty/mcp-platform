package process

import (
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// setProcessGroup puts cmd in its own process group so the whole tree can be
// signalled at once.
//
// Mirrors the `detached: true` spawn option of spawnManagedProcess: a launcher
// such as `uv`, `npm` or a shell wrapper can exit while a descendant keeps the
// port bound, so the supervisor has to be able to signal every descendant
// rather than just the direct child.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killProcessGroup sends signal to the process group of pid.
//
// The negative pid is what addresses the group: the child was started with
// Setpgid, so its pgid equals its pid. A group that no longer exists is not an
// error — that is exactly the state the caller wanted.
func killProcessGroup(pid int, signal syscall.Signal) error {
	if pid <= 1 {
		return fmt.Errorf("invalid process group pid %d", pid)
	}
	err := syscall.Kill(-pid, signal)
	if err == syscall.ESRCH {
		return nil
	}
	if err != nil {
		return fmt.Errorf("signal %s to process group %d: %w", signal, pid, err)
	}
	return nil
}

// terminateProcessGroup sends SIGTERM to the process group, waits for
// gracePeriod, then sends SIGKILL.
//
// Mirrors stopProcessTree: it polls with signal 0 until the group is gone (or
// the grace period expires), so a cooperative child is given the whole window
// to drain while a wedged one is still reaped deterministically.
func terminateProcessGroup(pid int, gracePeriod time.Duration) error {
	if pid <= 1 {
		return fmt.Errorf("invalid process group pid %d", pid)
	}
	if err := killProcessGroup(pid, syscall.SIGTERM); err != nil {
		return err
	}
	if gracePeriod < 0 {
		gracePeriod = 0
	}
	deadline := time.Now().Add(gracePeriod)
	for processGroupAlive(pid) {
		if !time.Now().Before(deadline) {
			// SIGKILL cannot be caught, so the group is gone once it is
			// delivered; the polling loop is not needed afterwards.
			return killProcessGroup(pid, syscall.SIGKILL)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// processGroupAlive reports whether any member of the process group still
// exists. Signal 0 performs the permission and existence checks without
// delivering anything.
func processGroupAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	err := syscall.Kill(-pid, 0)
	return err == nil || err == syscall.EPERM
}
