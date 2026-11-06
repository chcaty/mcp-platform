//go:build !linux

package process

import (
	"context"
	"fmt"
	"syscall"
)

func recoveredAlive(state localProcessState) (bool, error) {
	if !processGroupAlive(state.PID) {
		return false, nil
	}
	return false, fmt.Errorf("cannot verify ownership of recovered process group %d on this operating system", state.PID)
}

func stopRecovered(_ context.Context, state localProcessState) error {
	if state.running != nil && state.running.Signal(syscall.Signal(0)) == nil {
		return terminateProcessGroup(state.PID, localStopGrace)
	}
	_, err := recoveredAlive(state)
	return err
}
