package control

import (
	"time"

	"github.com/mcp-platform/contracts"
)

// PolicyIdentity names a validated policy, retaining the original wire checksum
// separately from the normalized typed document used by the Gateway.
type PolicyIdentity struct {
	Revision               int64
	ChecksumSHA256         string
	DocumentChecksumSHA256 string
}
type policyEvidence struct {
	PolicyIdentity
	ConfirmedAt time.Time
}

// IdentityForDocument is used only while constructing a routing generation.
func (c *Client) IdentityForDocument(checksum string) PolicyIdentity {
	if pending := c.pendingPolicy.Load(); pending != nil && pending.DocumentChecksumSHA256 == checksum {
		return *pending
	}
	if applied := c.appliedPolicy.Load(); applied != nil && applied.DocumentChecksumSHA256 == checksum {
		return *applied
	}
	return PolicyIdentity{DocumentChecksumSHA256: checksum}
}

// ConfirmedAtFor returns one immutable observation, avoiding a race in which an
// old pinned request reads the new generation's freshness timestamp.
func (c *Client) ConfirmedAtFor(policy PolicyIdentity) time.Time {
	evidence := c.confirmation.Load()
	if evidence == nil || policy.Revision <= 0 || evidence.Revision != policy.Revision || evidence.DocumentChecksumSHA256 != policy.DocumentChecksumSHA256 {
		return time.Time{}
	}
	if policy.ChecksumSHA256 != "" && policy.ChecksumSHA256 != evidence.ChecksumSHA256 {
		return time.Time{}
	}
	return evidence.ConfirmedAt
}

// applyPolicy scopes construction identity to the callback. A failed preparation
// must not become the identity used by later maintenance of the applied policy.
func (c *Client) applyPolicy(policy PolicyIdentity, doc *contracts.RoutesDocument, apply func(*contracts.RoutesDocument) error) error {
	c.pendingPolicy.Store(&policy)
	defer c.pendingPolicy.CompareAndSwap(&policy, nil)
	if err := apply(doc); err != nil {
		return err
	}
	c.appliedPolicy.Store(&policy)
	return nil
}
