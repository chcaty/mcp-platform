package ownership

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestFilesRejectAnotherWriterAndReleaseOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", ".manager.lock")
	first, err := Acquire(context.Background(), Options{Files: []string{path, path}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if other, err := Acquire(context.Background(), Options{Files: []string{path}}); !errors.Is(err, ErrInUse) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("second writer = %v, want ErrInUse", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("release must retain the lock inode: %v", err)
	}
	next, err := Acquire(context.Background(), Options{Files: []string{path}})
	if err != nil {
		t.Fatalf("acquire after close: %v", err)
	}
	t.Cleanup(func() { _ = next.Close() })
	if err := first.Close(); err != nil {
		t.Fatalf("repeat close: %v", err)
	}
	if other, err := Acquire(context.Background(), Options{Files: []string{path}}); !errors.Is(err, ErrInUse) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("old owner's repeat close released the next writer: %v", err)
	}
}

func TestFailedAcquisitionReleasesEarlierFiles(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.lock"), filepath.Join(dir, "b.lock")
	owner, err := Acquire(context.Background(), Options{Files: []string{second}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	if guard, err := Acquire(context.Background(), Options{Files: []string{first, second}}); !errors.Is(err, ErrInUse) {
		if guard != nil {
			_ = guard.Close()
		}
		t.Fatalf("acquisition = %v, want ErrInUse", err)
	}
	independent, err := Acquire(context.Background(), Options{Files: []string{first}})
	if err != nil {
		t.Fatalf("failed acquisition leaked a file lock: %v", err)
	}
	t.Cleanup(func() { _ = independent.Close() })
}

func TestFilesRespectStartupCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	guard, err := Acquire(ctx, Options{Files: []string{filepath.Join(t.TempDir(), "writer.lock")}})
	if guard != nil {
		_ = guard.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("acquisition = %v, want context.Canceled", err)
	}
}

func TestFileLockSurvivesAcrossProcessesAndReleasesAfterCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "writer.lock")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFileLockHelperProcess$")
	cmd.Env = append(os.Environ(), "MCP_TEST_WRITER_LOCK="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	reader := bufio.NewScanner(out)
	if !reader.Scan() || reader.Text() != "locked" {
		t.Fatalf("child did not acquire the lock: %q, %v", reader.Text(), reader.Err())
	}
	if other, err := Acquire(ctx, Options{Files: []string{path}}); !errors.Is(err, ErrInUse) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("acquisition while child holds lock = %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	waited = true
	guard, err := Acquire(ctx, Options{Files: []string{path}})
	if err != nil {
		t.Fatalf("OS did not release the terminated writer's lock: %v", err)
	}
	t.Cleanup(func() { _ = guard.Close() })
}

func TestFileLockHelperProcess(t *testing.T) {
	path := os.Getenv("MCP_TEST_WRITER_LOCK")
	if path == "" {
		return
	}
	guard, err := Acquire(context.Background(), Options{Files: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = guard.Close() }()
	fmt.Println("locked")
	time.Sleep(time.Hour)
}
