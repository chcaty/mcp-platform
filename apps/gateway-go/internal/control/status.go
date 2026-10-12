package control

import "time"

// DesiredRevision is the latest validated revision received, including one
// whose application failed. CurrentRevision remains the applied revision.
func (c *Client) DesiredRevision() int64 { return c.desiredRevision.Load() }

// LastSuccessfulContact excludes loading an on-disk LKG: serving restored
// routes does not prove that the Manager is reachable.
func (c *Client) LastSuccessfulContact() time.Time {
	value := c.lastContact.Load()
	if value == 0 {
		return time.Time{}
	}
	return time.Unix(0, value).UTC()
}

// AppliedPolicyConfirmedAt excludes LKG loads and control contact while a newer
// desired policy has not applied successfully.
func (c *Client) AppliedPolicyConfirmedAt() time.Time {
	value := c.policyConfirmed.Load()
	if value == 0 {
		return time.Time{}
	}
	return time.Unix(0, value).UTC()
}
func (c *Client) confirmAppliedPolicy(revision int64, checksum string) {
	applied := c.revision.Load()
	expected, _ := c.appliedWireChecksum.Load().(string)
	if applied > 0 && revision == applied && c.desiredRevision.Load() <= applied && expected != "" && checksum == expected {
		confirmed := time.Now() // Preserve monotonic time for the authorization age bound.
		c.policyConfirmed.Store(confirmed.UnixNano())
		typed, _ := c.appliedTypedChecksum.Load().(string)
		c.confirmation.Store(&policyEvidence{PolicyIdentity: PolicyIdentity{Revision: applied, ChecksumSHA256: expected, DocumentChecksumSHA256: typed}, ConfirmedAt: confirmed})
	}
}
