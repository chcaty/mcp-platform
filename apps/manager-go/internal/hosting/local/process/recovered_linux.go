package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mcp-platform/manager/internal/foundation/ctxwait"
	"golang.org/x/sys/unix"
)

var errGroupUnobserved = errors.New("process group still exists but no live member could be observed")

// A /proc/PID file descriptor identifies one incarnation of the process. Open
// relative metadata through that descriptor and signal it with pidfd_send_signal
// so a reused numeric PID can never redirect a later TERM or KILL.
type procMember struct{ *os.File }

func (p procMember) path(name string) string {
	return "/proc/self/fd/" + strconv.FormatUint(uint64(p.Fd()), 10) + "/" + name
}

func (p procMember) inGroup(group int) (bool, error) {
	stat, err := os.ReadFile(p.path("stat"))
	if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	fields := processStatFields(stat)
	if len(fields) < 3 {
		return false, errors.New("invalid process stat")
	}
	return fields[0] != "Z" && fields[0] != "X" && fields[2] == strconv.Itoa(group), nil
}

func processStatFields(stat []byte) []string {
	// comm is parenthesized and may contain both spaces and parentheses.
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return nil
	}
	return strings.Fields(string(stat[end+1:]))
}

// Linux exposes starttime as clock ticks since boot in field 22 of /proc/PID/stat.
func (p procMember) birthTime() (time.Time, bool) {
	stat, err := os.ReadFile(p.path("stat"))
	fields := processStatFields(stat)
	if err != nil || len(fields) <= 19 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil || ticks < 0 {
		return time.Time{}, false
	}
	auxv, err := unix.Auxv()
	if err != nil {
		return time.Time{}, false
	}
	const atClktck = 17 // AT_CLKTCK from linux/auxvec.h.
	var hz int64
	for _, entry := range auxv {
		if entry[0] == atClktck {
			hz = int64(entry[1])
			break
		}
	}
	if hz <= 0 {
		return time.Time{}, false
	}
	system, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for line := range strings.SplitSeq(string(system), "\n") {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err := strconv.ParseInt(value, 10, 64)
			return time.Unix(boot+ticks/hz, 0), err == nil
		}
	}
	return time.Time{}, false
}

func (p procMember) matches(state localProcessState) bool {
	env, err := os.ReadFile(p.path("environ"))
	if err != nil {
		return false
	}
	fields := bytes.Split(env, []byte{0})
	has := func(key, value string) bool {
		for _, field := range fields {
			if string(field) == key+"="+value {
				return true
			}
		}
		return false
	}
	if state.Owner != "" {
		return has(processOwnerEnv, state.Owner)
	}

	// Legacy records have no nonce. Only the recorded leader, running the
	// same invocation in the same directory with the two supervisor-owned
	// port values, can establish ownership. Ambiguous records stay on disk.
	if state.Port <= 0 || !has("MCP_PORT", strconv.Itoa(state.Port)) || !has("PORT", strconv.Itoa(state.Port)) {
		return false
	}
	cwd, err := os.Readlink(p.path("cwd"))
	if err != nil || cwd != state.Directory {
		return false
	}
	cmdline, err := os.ReadFile(p.path("cmdline"))
	if err != nil || len(state.Command) == 0 || string(cmdline) != strings.Join(state.Command, "\x00")+"\x00" {
		return false
	}
	// The recorded second-resolution interval surrounds exec and the health gate.
	start, err := time.Parse(time.RFC3339, state.StartedAt)
	if err != nil {
		return false
	}
	ready, err := time.Parse(time.RFC3339, state.UpdatedAt)
	if err != nil {
		return false
	}
	birth, ok := p.birthTime()
	return ok && !birth.Before(start.Add(-time.Second)) && !birth.After(ready.Add(time.Second))
}

func groupMembers(group int) ([]procMember, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	return scanGroup(group, entries)
}

func scanGroup(group int, entries []os.DirEntry) ([]procMember, error) {
	var members []procMember
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		if pgid, err := syscall.Getpgid(pid); err != nil || pgid != group {
			continue
		}
		file, err := os.Open(filepath.Join("/proc", entry.Name()))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			closeMembers(members)
			return nil, err
		}
		member := procMember{file}
		live, err := member.inGroup(group)
		if err != nil || !live {
			file.Close()
			if err != nil {
				closeMembers(members)
				return nil, err
			}
			continue
		}
		members = append(members, member)
	}
	if len(members) == 0 && processGroupAlive(group) {
		return nil, fmt.Errorf("group %d: %w", group, errGroupUnobserved)
	}
	return members, nil
}

func closeMembers(members []procMember) {
	for _, member := range members {
		member.Close()
	}
}

// Verify a witness before and after capturing the group. A surviving child
// can identify a launcher that has already exited via its inherited nonce.
func recoveredMembers(state localProcessState, witnesses ...procMember) ([]procMember, error) {
	if !processGroupAlive(state.PID) {
		return nil, nil
	}
	candidates, err := groupMembers(state.PID)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	// A member from an earlier verified scan also proves continuity if it
	// remains in this group after the new descriptors have been captured.
	for _, witness := range witnesses {
		if live, _ := witness.inGroup(state.PID); live {
			return candidates, nil
		}
	}
	// If the original child is still our group leader after collecting the
	// descriptors, that group could not have been recycled during the scan.
	// This proof also works for children that clear their environment.
	if state.running != nil {
		live := false
		err := state.running.WithHandle(func(fd uintptr) {
			group, err := syscall.Getpgid(state.PID)
			live = err == nil && group == state.PID && unix.PidfdSendSignal(int(fd), 0, nil, 0) == nil
		})
		if err == nil && live {
			return candidates, nil
		}
	}
	defer closeMembers(candidates)
	for _, candidate := range candidates {
		if state.Owner == "" && filepath.Base(candidate.Name()) != strconv.Itoa(state.PID) {
			continue
		}
		if !candidate.matches(state) {
			continue
		}
		members, err := groupMembers(state.PID)
		if err != nil {
			return nil, err
		}
		stillOwned, err := candidate.inGroup(state.PID)
		if err != nil || !stillOwned {
			closeMembers(members)
			if err != nil {
				return nil, err
			}
			continue
		}
		return members, nil
	}
	if !processGroupAlive(state.PID) {
		return nil, nil
	}
	return nil, fmt.Errorf("cannot verify ownership of live process group %d; inspect the local process record before restarting", state.PID)
}

func recoveredAlive(state localProcessState) (bool, error) {
	members, err := recoveredMembers(state)
	defer closeMembers(members)
	return len(members) > 0, err
}

func signalMembers(members []procMember, signal unix.Signal) error {
	var failures []error
	for _, member := range members {
		err := unix.PidfdSendSignal(int(member.Fd()), signal, nil, 0)
		if err != nil && !errors.Is(err, unix.ESRCH) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func stopRecovered(ctx context.Context, state localProcessState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	members, err := recoveredMembers(state)
	if err != nil || len(members) == 0 {
		return err
	}
	defer closeMembers(members)
	if err := signalMembers(members, unix.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(localStopGrace)
	// TERM handlers can fork. Once the grace period expires, recapture and
	// verify the whole group before signalling any successor.
	for processGroupAlive(state.PID) {
		if !time.Now().Before(deadline) {
			current, err := recoveredMembers(state, members...)
			if err == nil {
				err = signalMembers(current, unix.SIGKILL)
			}
			closeMembers(current)
			if err != nil && !errors.Is(err, errGroupUnobserved) {
				return err
			}
			if time.Since(deadline) >= time.Second && processGroupAlive(state.PID) {
				return fmt.Errorf("local process group %d still exists; retry cleanup", state.PID)
			}
		}
		if !ctxwait.Sleep(ctx, 50*time.Millisecond) {
			return ctx.Err()
		}
	}
	return nil
}
