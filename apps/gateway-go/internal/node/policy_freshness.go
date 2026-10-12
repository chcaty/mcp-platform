package node

import "time"

// A positive bound is an explicit operator choice. Zero preserves indefinite
// LKG serving, including anonymous/debug identities. Restored disk state is not
// fresh until the Manager confirms the applied policy in this process.
func (n *Node) authorizationStale(now time.Time) bool {
	if n.cfg.AuthorizationMaxStale <= 0 {
		return false
	}
	n.mu.RLock()
	policy := n.policyIdentity
	n.mu.RUnlock()
	confirmed := n.controlClient.ConfirmedAtFor(policy)
	return confirmed.IsZero() || now.Sub(confirmed) > n.cfg.AuthorizationMaxStale
}
