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
