package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func applyPolicyFixture(t *testing.T, c *Client, revision int64) contracts.GatewaySnapshot {
	t.Helper()
	snapshot := snapshotFor(t, revision)
	raw, _ := json.Marshal(snapshot)
	if err := c.handleSnapshotData(string(raw), func(*contracts.RoutesDocument) error { return nil }); err != nil {
		t.Fatal(err)
	}
	return snapshot
}
func TestPolicyConfirmationRequiresExactRevisionAndChecksum(t *testing.T) {
	c := NewClient("", filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	snap := applyPolicyFixture(t, c, 4)
	confirmed := c.AppliedPolicyConfirmedAt()
	for _, pair := range []struct {
		rev      int64
		checksum string
	}{{0, ""}, {3, snap.ChecksumSHA256}, {4, "different"}, {5, snap.ChecksumSHA256}} {
		c.confirmAppliedPolicy(pair.rev, pair.checksum)
		if !c.AppliedPolicyConfirmedAt().Equal(confirmed) {
			t.Fatal("unproven contact renewed policy")
		}
	}
	newer := snapshotFor(t, 5)
	raw, _ := json.Marshal(newer)
	if err := c.handleSnapshotData(string(raw), func(*contracts.RoutesDocument) error { return errors.New("apply failed") }); err == nil {
		t.Fatal("failed apply accepted")
	}
	c.confirmAppliedPolicy(4, snap.ChecksumSHA256)
	if !c.AppliedPolicyConfirmedAt().Equal(confirmed) {
		t.Fatal("pending unapplied revocation refreshed old policy")
	}
}

func TestSameRevisionDifferentDocumentDoesNotRenew(t *testing.T) {
	c := NewClient("", filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	applyPolicyFixture(t, c, 4)
	confirmed := c.AppliedPolicyConfirmedAt()
	different := snapshotFor(t, 4, "different-server")
	raw, _ := json.Marshal(different)
	if err := c.handleSnapshotData(string(raw), func(*contracts.RoutesDocument) error { t.Fatal("same revision reapplied"); return nil }); err == nil {
		t.Fatal("revision reuse not diagnosed")
	}
	if !c.AppliedPolicyConfirmedAt().Equal(confirmed) {
		t.Fatal("different document renewed policy")
	}
}

func TestLKGDoesNotGainFreshnessFromUnproven304(t *testing.T) {
	for _, revision := range []string{"", "3"} {
		t.Run("manager-revision-"+revision, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-MCP-Snapshot-Revision", revision)
				w.Header().Set("X-MCP-Snapshot-Checksum-SHA256", "unrelated")
				w.WriteHeader(304)
			}))
			defer server.Close()
			c := NewClient(server.URL, filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
			snap := snapshotFor(t, 4)
			if err := c.persistLKG(&snap); err != nil {
				t.Fatal(err)
			}
			lkg, err := c.loadLKG()
			if err != nil {
				t.Fatal(err)
			}
			c.revision.Store(lkg.Revision)
			c.desiredRevision.Store(lkg.Revision)
			c.appliedTypedChecksum.Store(lkg.ChecksumSHA256)
			c.appliedWireChecksum.Store(c.loadedSourceChecksum)
			if err := c.pollOnce(t.Context(), func(*contracts.RoutesDocument) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if !c.AppliedPolicyConfirmedAt().IsZero() {
				t.Fatal("missing/older Manager revived stale LKG")
			}
		})
	}
}

func TestConfirmationIsBoundToPinnedPolicy(t *testing.T) {
	c := NewClient("", filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	old := applyPolicyFixture(t, c, 1)
	pinned := c.IdentityForDocument(old.ChecksumSHA256)
	applyPolicyFixture(t, c, 2)
	if !c.ConfirmedAtFor(pinned).IsZero() {
		t.Fatal("new generation freshness authorized an old pinned policy")
	}
}

func TestLKGSourceProofSurvivesRestartWithoutFreshnessReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lkg.json")
	first := NewClient("", path, "test", "", time.Second)
	snapshot := applyPolicyFixture(t, first, 1)
	restored := NewClient("", path, "test", "", time.Second)
	lkg, err := restored.loadLKG()
	if err != nil || lkg == nil {
		t.Fatalf("load: %v", err)
	}
	if restored.loadedSourceChecksum != snapshot.ChecksumSHA256 {
		t.Fatal("source proof lost on persistence")
	}
	if !restored.AppliedPolicyConfirmedAt().IsZero() {
		t.Fatal("restart reset policy age to fresh")
	}
}

func TestLegacyLKGRequiresValidatedFullMatchingSnapshot(t *testing.T) {
	c := NewClient("", filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	snapshot := snapshotFor(t, 4)
	c.revision.Store(4)
	c.desiredRevision.Store(4)
	c.appliedTypedChecksum.Store(snapshot.ChecksumSHA256)
	c.confirmAppliedPolicy(4, snapshot.ChecksumSHA256)
	if !c.AppliedPolicyConfirmedAt().IsZero() {
		t.Fatal("legacy LKG trusted heartbeat without source proof")
	}
	raw, _ := json.Marshal(snapshot)
	if err := c.handleSnapshotData(string(raw), func(*contracts.RoutesDocument) error { t.Fatal("unchanged LKG unnecessarily reapplied"); return nil }); err != nil {
		t.Fatal(err)
	}
	if c.AppliedPolicyConfirmedAt().IsZero() {
		t.Fatal("validated full matching snapshot did not establish proof")
	}
}

func wirePolicyFixture(t *testing.T) ([]byte, contracts.GatewaySnapshot, string) {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/gateway-snapshot-ts-explicit-null.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot contracts.GatewaySnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	source := snapshot.ChecksumSHA256
	if err := contracts.ValidateReceivedSnapshot(&snapshot); err != nil {
		t.Fatal(err)
	}
	if source == snapshot.ChecksumSHA256 {
		t.Fatal("fixture no longer exercises wire/typed checksum distinction")
	}
	return raw, snapshot, source
}

func TestWireChecksumConfirmationSurvivesLKGRestart(t *testing.T) {
	raw, normalized, source := wirePolicyFixture(t)
	path := filepath.Join(t.TempDir(), "lkg.json")
	first := NewClient("", path, "test", "", time.Second)
	if err := first.handleSnapshotData(string(raw), func(*contracts.RoutesDocument) error { return nil }); err != nil {
		t.Fatal(err)
	}
	previous := first.AppliedPolicyConfirmedAt()
	first.confirmAppliedPolicy(normalized.Revision, normalized.ChecksumSHA256)
	if !first.AppliedPolicyConfirmedAt().Equal(previous) {
		t.Fatal("typed-only checksum renewed wire policy")
	}
	time.Sleep(time.Millisecond)
	first.confirmAppliedPolicy(normalized.Revision, source)
	if !first.AppliedPolicyConfirmedAt().After(previous) {
		t.Fatal("exact source checksum did not renew")
	}
	var proof atomic.Value
	proof.Store(normalized.ChecksumSHA256)
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/snapshot/stream" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("X-MCP-Snapshot-Revision", strconv.FormatInt(normalized.Revision, 10))
		w.Header().Set("X-MCP-Snapshot-Checksum-SHA256", proof.Load().(string))
		w.WriteHeader(304)
	}))
	defer manager.Close()
	restored := NewClient(manager.URL, path, "test", "", 5*time.Millisecond)
	var restoredIdentity PolicyIdentity
	if err := restored.Start(t.Context(), func(doc *contracts.RoutesDocument) error {
		restoredIdentity = restored.IdentityForDocument(contracts.RoutesChecksum(doc))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if restoredIdentity.ChecksumSHA256 != source || restoredIdentity.DocumentChecksumSHA256 != normalized.ChecksumSHA256 {
		t.Fatalf("restored identity lost exact source: %+v", restoredIdentity)
	}
	time.Sleep(30 * time.Millisecond)
	if !restored.ConfirmedAtFor(restoredIdentity).IsZero() {
		t.Fatal("restart or typed-only Manager proof revived policy")
	}
	proof.Store(source)
	waitFor(t, func() bool { return !restored.ConfirmedAtFor(restoredIdentity).IsZero() })
}

func TestLegacyLKGFetchesFullSnapshotSinceZeroBeforeSSE(t *testing.T) {
	raw, normalized, source := wirePolicyFixture(t)
	path := filepath.Join(t.TempDir(), "lkg.json")
	// Older Gateway files contain only the typed/rebased envelope.
	legacy, err := json.Marshal(normalized)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	var fullFetches, streamAfterFull atomic.Int32
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/snapshot/stream" {
			if fullFetches.Load() > 0 {
				streamAfterFull.Add(1)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: ping\ndata: {\"revision\":%d,\"checksumSha256\":%q}\n\n", normalized.Revision, source)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if r.URL.Query().Get("since") == "0" {
			fullFetches.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(raw)
			return
		}
		w.WriteHeader(304)
	}))
	defer manager.Close()
	client := NewClient(manager.URL, path, "test", "", time.Second)
	var calls atomic.Int32
	var identity PolicyIdentity
	if err := client.Start(t.Context(), func(doc *contracts.RoutesDocument) error {
		calls.Add(1)
		identity = client.IdentityForDocument(contracts.RoutesChecksum(doc))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	waitFor(t, func() bool { return !client.ConfirmedAtFor(identity).IsZero() && streamAfterFull.Load() > 0 })
	if fullFetches.Load() != 1 || calls.Load() != 1 {
		t.Fatalf("full fetches=%d, policy applies=%d", fullFetches.Load(), calls.Load())
	}
	loaded := NewClient("", path, "test", "", time.Second)
	if _, err := loaded.loadLKG(); err != nil {
		t.Fatal(err)
	}
	if loaded.loadedSourceChecksum != source {
		t.Fatal("legacy recovery did not persist exact source proof")
	}
}

func TestFailedNewRevisionCannotReplaceAppliedIdentity(t *testing.T) {
	client := NewClient("", filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	snapshot := applyPolicyFixture(t, client, 1)
	applied := client.IdentityForDocument(snapshot.ChecksumSHA256)
	snapshot.Revision = 2
	raw, _ := json.Marshal(snapshot)
	if err := client.handleSnapshotData(string(raw), func(doc *contracts.RoutesDocument) error {
		if client.IdentityForDocument(snapshot.ChecksumSHA256).Revision != 2 {
			t.Fatal("candidate identity unavailable during callback")
		}
		return errors.New("preparation cancelled")
	}); err == nil {
		t.Fatal("failed preparation accepted")
	}
	if client.pendingPolicy.Load() != nil || client.IdentityForDocument(snapshot.ChecksumSHA256) != applied {
		t.Fatal("failed candidate identity leaked into active policy")
	}
}

func TestLegacyProofRecoversThroughSSEAfterInitialFullFetchFails(t *testing.T) {
	raw, normalized, source := wirePolicyFixture(t)
	path := filepath.Join(t.TempDir(), "lkg.json")
	legacy, _ := json.Marshal(normalized)
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	var pollFailed, streamSinceZero atomic.Bool
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/snapshot/stream" {
			pollFailed.Store(true)
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if r.URL.Query().Get("since") == "0" {
			streamSinceZero.Store(true)
			var compact bytes.Buffer
			if err := json.Compact(&compact, raw); err != nil {
				panic(err)
			}
			fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", compact.String())
		}
		fmt.Fprintf(w, "event: ping\ndata: {\"revision\":%d,\"checksumSha256\":%q}\n\n", normalized.Revision, source)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer manager.Close()
	client := NewClient(manager.URL, path, "test", "", time.Second)
	var calls atomic.Int32
	if err := client.Start(t.Context(), func(*contracts.RoutesDocument) error { calls.Add(1); return nil }); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	waitFor(t, func() bool { return !client.AppliedPolicyConfirmedAt().IsZero() })
	if !pollFailed.Load() || !streamSinceZero.Load() || calls.Load() != 1 {
		t.Fatal("legacy proof failed to recover from transient full-fetch error through SSE")
	}
}
