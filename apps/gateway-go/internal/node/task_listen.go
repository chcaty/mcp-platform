package node

const maxTaskListenStreams = 64

func (n *Node) acquireTaskListen() (func(), bool) {
	active := &n.root().taskListenActive
	for {
		count := active.Load()
		if count >= maxTaskListenStreams {
			n.root().taskListenRejected.Add(1)
			return nil, false
		}
		if active.CompareAndSwap(count, count+1) {
			return func() { active.Add(-1) }, true
		}
	}
}

func (n *Node) recordTaskListenRead(failed bool) {
	root := n.root()
	root.taskListenReads.Add(1)
	if failed {
		root.taskListenReadErrors.Add(1)
	}
}
