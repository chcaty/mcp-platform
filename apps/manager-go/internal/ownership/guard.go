// Package ownership prevents Managers from concurrently writing shared state.
package ownership

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/gofrs/flock"
)

// ErrInUse means another Manager holds one of the required resources.
var ErrInUse = errors.New("manager state is already in use by another process")

// ErrLost means a previously acquired database ownership session is no longer valid.
var ErrLost = errors.New("manager state ownership lost")

// Options names the lock files for this Manager's mutable state resources.
type Options struct {
	Files       []string
	DatabaseURL string
}

// Guard owns the resources until Close. The kernel releases file locks if the
// process exits; lock files must remain in place so contenders use one inode.
type Guard struct {
	ctx         context.Context
	cancel      context.CancelCauseFunc
	files       []*flock.Flock
	session     ownershipSession
	stopCheck   context.CancelFunc
	monitorDone chan struct{}
	closeOnce   sync.Once
	closeErr    error
}

// Acquire fails immediately when a resource is in use. Partial acquisitions are
// rolled back, so a failed startup never prevents an independent writer starting.
func Acquire(ctx context.Context, options Options) (*Guard, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	paths, err := lockPaths(options.Files)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancelCause(context.Background())
	guard := &Guard{ctx: lifetime, cancel: cancel}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(err, guard.Close())
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, errors.Join(fmt.Errorf("prepare manager lock %q: %w", path, err), guard.Close())
		}
		file := flock.New(path, flock.SetPermissions(0o600))
		guard.files = append(guard.files, file)
		locked, err := file.TryLock()
		if err != nil {
			return nil, errors.Join(fmt.Errorf("acquire manager lock %q: %w", path, err), guard.Close())
		}
		if !locked {
			return nil, errors.Join(fmt.Errorf("%w: %s", ErrInUse, path), guard.Close())
		}
	}
	if options.DatabaseURL != "" {
		session, err := acquirePostgres(ctx, options.DatabaseURL)
		if err != nil {
			return nil, errors.Join(err, guard.Close())
		}
		guard.session = session
		guard.startMonitor(5*time.Second, 2*time.Second)
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, guard.Close())
	}
	return guard, nil
}

func lockPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.New("manager ownership requires at least one lock file")
	}
	cleaned := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" {
			return nil, errors.New("manager lock path must not be empty")
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve manager lock path: %w", err)
		}
		cleaned = append(cleaned, absolute)
	}
	slices.Sort(cleaned)
	return slices.Compact(cleaned), nil
}

// Context is canceled when this process no longer owns its state resources.
func (g *Guard) Context() context.Context { return g.ctx }

// Close releases ownership once. Repeated calls cannot unlock a later owner.
func (g *Guard) Close() error {
	g.closeOnce.Do(func() {
		g.cancel(context.Canceled)
		if g.stopCheck != nil {
			g.stopCheck()
			<-g.monitorDone
		}
		if g.session != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			g.closeErr = g.session.Close(ctx)
			cancel()
		}
		for _, file := range slices.Backward(g.files) {
			g.closeErr = errors.Join(g.closeErr, file.Close())
		}
	})
	return g.closeErr
}
