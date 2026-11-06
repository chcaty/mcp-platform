package resourcestore

import (
	"math"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestMemoryRememberCannotShortenLiveOwnership(t *testing.T) {
	now := time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC)
	s := NewMemoryWith(MemoryOptions{Now: func() time.Time { return now }})
	entry := contracts.LearnedResourceEntry{Key: "resource", ServerID: "server", TTLMS: 60_000}
	if err := s.Remember(t.Context(), []contracts.LearnedResourceEntry{entry}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	entry.TTLMS = 1_000
	if err := s.Remember(t.Context(), []contracts.LearnedResourceEntry{entry}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	owners, err := s.Targets(t.Context(), entry.Key)
	if err != nil || len(owners) != 1 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "server"}) {
		t.Fatalf("a shorter refresh revoked live ownership: %v %v", owners, err)
	}
}

func TestLearnedResourceDedupUsesEffectiveTTL(t *testing.T) {
	for _, longest := range []int64{0, -1, math.MaxInt64, 2*(math.MaxInt64/int64(time.Millisecond)) + 1_002} {
		t.Run("defaulted TTL", func(t *testing.T) {
			db := &learnedDBStub{}
			now := time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC)
			s := &Postgres{pool: db, table: "mcp_platform.learned_resource", clock: func() time.Time { return now }}
			entries := []contracts.LearnedResourceEntry{
				{Key: "abcd", ServerID: "server", TTLMS: longest},
				{Key: "abcd", ServerID: "server", TTLMS: 1000},
			}
			if err := s.Remember(t.Context(), entries); err != nil {
				t.Fatal(err)
			}
			if len(db.execArgs) != 1 || !db.execArgs[0][2].(time.Time).Equal(now.Add(contracts.LearnedResourceDefaultTTL)) {
				t.Fatalf("dedup lost effective default expiry: %+v", db.execArgs)
			}
			local := NewMemoryWith(MemoryOptions{Now: func() time.Time { return now }})
			if err := local.Remember(t.Context(), entries); err != nil {
				t.Fatal(err)
			}
			now = now.Add(2 * time.Second)
			if owners, _ := local.Targets(t.Context(), "abcd"); len(owners) != 1 {
				t.Fatal("local duplicate lost default expiry")
			}
		})
	}
}

func TestLearnedTTLChecksBoundsBeforeDurationConversion(t *testing.T) {
	wrappedPositive := 2*(int64(math.MaxInt64)/int64(time.Millisecond)) + 1_002
	for _, value := range []int64{0, -1, contracts.LearnedResourceDefaultTTL.Milliseconds() + 1, wrappedPositive} {
		if got := learnedResourceTTL(value); got != contracts.LearnedResourceDefaultTTL {
			t.Fatalf("TTL %d became %s instead of default %s", value, got, contracts.LearnedResourceDefaultTTL)
		}
	}
	if got := learnedResourceTTL(1_000); got != time.Second {
		t.Fatalf("ordinary TTL=%s", got)
	}
}
