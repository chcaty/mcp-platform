package registry

import (
	"testing"
)

// TestConnectionStatusDistinguishesRoutableFromAlive pins the two questions the
// connection state answers, which used to be anonymous string comparisons that
// read as contradictions (`status == "ready" || status == ""` at four sites and
// `status != "error"` at four others).
//
// They are genuinely different: a draining replica is alive (it still holds a
// negotiated session and is finishing accepted work) but must not receive new
// calls. Merging them either routes new work to a retiring replica or drops a
// server whose only replica is draining.
func TestConnectionStatusDistinguishesRoutableFromAlive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status   ConnectionStatus
		routable bool
		alive    bool
	}{
		{ConnectionReady, true, true},
		// A connection created without a probe (the default connection and test
		// fixtures) is routable.
		{"", true, true},
		{ConnectionDraining, false, true},
		{ConnectionTerminating, false, true},
		{ConnectionError, false, false},
	}
	for _, testCase := range cases {
		if got := testCase.status.Routable(); got != testCase.routable {
			t.Errorf("%q.Routable() = %v, want %v", testCase.status, got, testCase.routable)
		}
		if got := testCase.status.Alive(); got != testCase.alive {
			t.Errorf("%q.Alive() = %v, want %v", testCase.status, got, testCase.alive)
		}
	}
}
