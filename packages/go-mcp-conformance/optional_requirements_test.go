package mcpconformance

import "testing"

func TestFrozenUnscoredCoverageRemainsVisible(t *testing.T) {
	server, ok := ServerCoverage("2026-07-28")
	if !ok || len(server.NotScored) != 13 {
		t.Fatalf("server unscored = %+v", server.NotScored)
	}
	client, ok := ClientCoverage("2026-07-28")
	if !ok || len(client.NotScored) != 7 {
		t.Fatalf("client unscored = %+v", client.NotScored)
	}
	for _, item := range append(server.NotScored, client.NotScored...) {
		if !item.Implemented {
			t.Errorf("unexpected extension coverage: %+v", item)
		}
	}
}
