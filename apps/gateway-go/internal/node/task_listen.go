package node

const maxTaskListenStreams = 64

func (n *Node) acquireTaskListen() (func(), bool) {
	active := &n.root().taskListenActive
	for {
		count := active.Load()
		if count >= maxTaskListenStreams {
			return nil, false
		}
		if active.CompareAndSwap(count, count+1) {
			return func() { active.Add(-1) }, true
		}
	}
}
