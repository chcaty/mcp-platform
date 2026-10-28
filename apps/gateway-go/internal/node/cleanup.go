package node

import (
	"context"
	"errors"
	"sync"
)

// dependencyCleanup owns the final, ordered shutdown of shared services. Its
// zero value is ready to use; a caller's deadline only limits waiting for done.
type dependencyCleanup struct {
	once sync.Once
	done chan struct{}
	err  error // read only after done closes
}

func (c *dependencyCleanup) start(n *Node) {
	c.once.Do(func() {
		c.done = make(chan struct{})
		reg, learned, tasks, writer := n.reg, n.learned, n.tasks, n.auditWriter
		go func() {
			defer close(c.done)
			// A canceled registry wait can leave ownership release running. Join
			// the entire registry shutdown before closing any shared stores.
			if reg != nil {
				c.err = reg.CloseAllContext(context.Background())
			}
			if learned != nil {
				c.err = errors.Join(c.err, learned.Close())
			}
			if tasks != nil {
				c.err = errors.Join(c.err, tasks.Close())
			}
			if writer != nil {
				c.err = errors.Join(c.err, writer.Close())
			}
		}()
	})
}
