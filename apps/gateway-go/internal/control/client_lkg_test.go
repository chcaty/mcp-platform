package control

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// --- LKG ------------------------------------------------------------------

func TestLKGIsPersistedAndResumed(t *testing.T) {
	mgr := newFakeManager(t)
	mgr.publish(snapshotFor(t, 5, "srv-a"))
	snap6 := snapshotFor(t, 6, "srv-b") // precomputed: no checksum work mid-test
	lkgPath := filepath.Join(t.TempDir(), "lkg.json")

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, lkgPath, 50*time.Millisecond)
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, func() bool { return c.CurrentRevision() == 5 })
	// Stop the first client before doing any checksum work below
	// (see the concurrency note at the top of this file).
	c.Close()

	// The LKG file must hold a valid, checksummed snapshot.
	data, err := os.ReadFile(lkgPath)
	if err != nil {
		t.Fatalf("LKG not written: %v", err)
	}
	var stored contracts.GatewaySnapshot
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("LKG not JSON: %v", err)
	}
	if stored.Revision != 5 {
		t.Fatalf("LKG revision = %d, want 5", stored.Revision)
	}
	if err := contracts.ValidateSnapshot(&stored); err != nil {
		t.Fatalf("persisted LKG fails validation: %v", err)
	}

	// A fresh client with the same LKG must resume with since=5.
	mgr2 := newFakeManager(t)
	mgr2.publish(snap6)
	log2 := &appliedLog{}
	c2 := newTestClient(t, mgr2.srv.URL, lkgPath, 50*time.Millisecond)
	if err := c2.Start(context.Background(), log2.onSnapshot); err != nil {
		t.Fatalf("Start 2: %v", err)
	}
	waitFor(t, func() bool { return c2.CurrentRevision() == 6 })

	versions := log2.versions()
	if len(versions) == 0 || versions[0] != 5 {
		t.Fatalf("LKG document must be applied first, got %v", versions)
	}
	if c2.CurrentRevision() != 6 {
		t.Fatalf("revision = %d, want 6", c2.CurrentRevision())
	}
	for _, req := range mgr2.requestLog() {
		if req.Since < 5 {
			t.Fatalf("client with LKG revision 5 must start at since>=5, got %+v", req)
		}
	}
}

func TestLoadLKG(t *testing.T) {
	dir := t.TempDir()

	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Missing file: no LKG, no error.
	c := NewClient("http://127.0.0.1:1", filepath.Join(dir, "absent.json"), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("missing LKG = %+v, %v; want nil, nil", lkg, err)
	}

	// Garbage file: ignored.
	c = NewClient("http://127.0.0.1:1", write("garbage.json", "{not json"), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("garbage LKG = %+v, %v; want nil, nil", lkg, err)
	}

	// Valid modern LKG.
	valid := snapshotFor(t, 12, "srv-a")
	data, _ := json.Marshal(valid)
	c = NewClient("http://127.0.0.1:1", write("valid.json", string(data)), "i", "", time.Second)
	lkg, err := c.loadLKG()
	if err != nil || lkg == nil || lkg.Revision != 12 {
		t.Fatalf("valid LKG = %+v, %v", lkg, err)
	}

	// Tampered checksum: ignored.
	tampered := valid
	tampered.ChecksumSHA256 = strings.Repeat("f", 64)
	data, _ = json.Marshal(tampered)
	c = NewClient("http://127.0.0.1:1", write("tampered.json", string(data)), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("tampered LKG = %+v, %v; want nil, nil", lkg, err)
	}

	// Legacy LKG without envelope fields: accepted once the routes-document
	// shape and the checksum over its received bytes verify, and normalised onto
	// the current envelope.
	legacyDoc := `{"version":1,"generatedAt":"2026-01-01T00:00:00.000Z","grants":[],"claimMapping":{},` +
		`"servers":{"srv-a":{"displayName":"A","url":"http://127.0.0.1:1","transport":"http","expose":true}},"publications":{}}`
	legacySum, err := contracts.DocumentChecksumJSON(json.RawMessage(legacyDoc))
	if err != nil {
		t.Fatalf("checksum the legacy document: %v", err)
	}
	legacyOK := fmt.Sprintf(`{"revision":5,"document":%s,"checksumSha256":%q}`, legacyDoc, legacySum)
	c = NewClient("http://127.0.0.1:1", write("legacy-ok.json", legacyOK), "i", "", time.Second)
	lkg, err = c.loadLKG()
	if err != nil || lkg == nil || lkg.Revision != 5 {
		t.Fatalf("legacy LKG = %+v, %v; want revision 5", lkg, err)
	}
	if lkg.APIVersion != contracts.GatewayControlAPIVersion || lkg.Kind != contracts.GatewaySnapshotKind {
		t.Errorf("legacy LKG envelope = %q/%q, want it normalised onto the current one", lkg.APIVersion, lkg.Kind)
	}

	// The checksum has to cover the bytes on disk. A hand-edited legacy file
	// used to be adopted unverified; it must now be ignored.
	legacyTampered := fmt.Sprintf(`{"revision":5,"document":%s,"checksumSha256":%q}`,
		strings.Replace(legacyDoc, "http://127.0.0.1:1", "http://attacker.invalid", 1), legacySum)
	c = NewClient("http://127.0.0.1:1", write("legacy-tampered.json", legacyTampered), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("tampered legacy LKG = %+v, %v; want nil, nil", lkg, err)
	}
	legacyBad := `{"revision":5,"document":{"version":2,"grants":[],"servers":{}},"checksumSha256":"x"}`
	c = NewClient("http://127.0.0.1:1", write("legacy-bad.json", legacyBad), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("legacy v2 LKG = %+v, %v; want nil, nil", lkg, err)
	}
}
