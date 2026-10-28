package server

import (
	"bytes"
	"errors"
	"net/http"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestSnapshotPollConfirmationDescribesActualCurrentPolicy(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	for _, tc := range []struct {
		name     string
		current  *contracts.GatewaySnapshot
		since    string
		status   int
		revision string
		checksum string
	}{
		{"new snapshot", &contracts.GatewaySnapshot{Revision: 5, ChecksumSHA256: "policy-five"}, "0", http.StatusOK, "5", "policy-five"},
		{"matching revision", &contracts.GatewaySnapshot{Revision: 5, ChecksumSHA256: "policy-five"}, "5", http.StatusNotModified, "5", "policy-five"},
		{"older manager", &contracts.GatewaySnapshot{Revision: 3, ChecksumSHA256: "policy-three"}, "5", http.StatusNotModified, "3", "policy-three"},
		{"missing manager policy", nil, "5", http.StatusNotModified, "", ""},
		{"same revision different policy", &contracts.GatewaySnapshot{Revision: 5, ChecksumSHA256: "different-policy"}, "5", http.StatusNotModified, "5", "different-policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway.current = tc.current
			response := do(t, server, http.MethodGet, "/internal/snapshot?since="+tc.since, "", bearer(testControlToken))
			if response.Code != tc.status || response.Header().Get(snapshotRevisionHeader) != tc.revision || response.Header().Get(snapshotChecksumHeader) != tc.checksum {
				t.Fatalf("status=%d revision=%q checksum=%q", response.Code, response.Header().Get(snapshotRevisionHeader), response.Header().Get(snapshotChecksumHeader))
			}
			if tc.status == http.StatusNotModified && response.Body.Len() != 0 {
				t.Fatalf("304 body=%q", response.Body.String())
			}
		})
	}
}

func TestSnapshotConfirmationStillRequiresControlAuthorization(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 5, ChecksumSHA256: "policy-five"}
	response := do(t, server, http.MethodGet, "/internal/snapshot?since=5", "", nil)
	if response.Code != http.StatusUnauthorized || response.Header().Get(snapshotRevisionHeader) != "" || response.Header().Get(snapshotChecksumHeader) != "" {
		t.Fatalf("unauthorized response=%d %v", response.Code, response.Header())
	}
}

func TestSnapshotPingCarriesExactPolicyOrNoConfirmation(t *testing.T) {
	for _, tc := range []struct {
		snapshot *contracts.GatewaySnapshot
		want     string
	}{
		{nil, "event: ping\ndata: {}\n\n"},
		{&contracts.GatewaySnapshot{Revision: 9, ChecksumSHA256: "policy-nine"}, "event: ping\ndata: {\"revision\":9,\"checksumSha256\":\"policy-nine\"}\n\n"},
	} {
		var out bytes.Buffer
		if err := writeSnapshotPing(&out, tc.snapshot); err != nil || out.String() != tc.want {
			t.Fatalf("ping=%q err=%v; want %q", out.String(), err, tc.want)
		}
	}
	errWrite := errors.New("client disconnected")
	if err := writeSnapshotPing(failedSnapshotWriter{errWrite}, nil); !errors.Is(err, errWrite) {
		t.Fatalf("write failure=%v", err)
	}
}

type failedSnapshotWriter struct{ err error }

func (w failedSnapshotWriter) Write([]byte) (int, error) { return 0, w.err }
