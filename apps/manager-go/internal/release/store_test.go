package release

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/market"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
	"github.com/mcp-platform/manager/internal/testfixture/pgwire"
)

type storeFixture struct {
	store   *Store
	restart func() *Store
}

func releaseBackends() map[string]func(*testing.T) storeFixture {
	return map[string]func(*testing.T) storeFixture{
		"json": func(t *testing.T) storeFixture {
			path := filepath.Join(t.TempDir(), "release-versions.json")
			create := func() *Store { return New(docstore.NewFile(path, CreateDefault, NormalizeDocument)) }
			return storeFixture{store: create(), restart: create}
		},
		"postgres": func(t *testing.T) storeFixture {
			fake := pgwire.New()
			pool := fake.Pool(t)
			create := func() *Store {
				return New(docstore.NewPostgres(pool, []docstore.Table{{Table: "mcp_platform.release_versions", MapKey: "Versions"}}, "", CreateDefault, NormalizeDocument))
			}
			return storeFixture{store: create(), restart: create}
		},
	}
}

func releaseFixture() Record {
	manifest := &contracts.CatalogMcp{
		RepoID: "repo-a", ID: "invoice", Commit: strings.Repeat("a", 40), SourceRevision: "source-revision", ImageRepository: "registry.example.test/mcp/invoice",
		Metadata: &contracts.MCPMetadata{Description: "Review invoices", Categories: []string{"Finance"}, Tags: []string{"read"}},
		Build:    contracts.McpBuildSpec{BuildArgs: map[string]string{"TOKEN": "private-build-value"}},
		Runtime:  contracts.McpRuntimeSpec{Port: 8080, Env: map[string]string{"PASSWORD": "private-runtime-value"}},
	}
	return Record{MarketRelease: contracts.MarketRelease{
		EntryID: market.Key("repository", manifest.RepoID, manifest.ID), RepoID: manifest.RepoID, McpID: manifest.ID, Version: "v1.0.0", Notes: "First tested release",
		Commit: manifest.Commit, SourceRevision: manifest.SourceRevision, ImageRepository: manifest.ImageRepository, Tag: "build-fixed", Digest: "sha256:" + strings.Repeat("b", 64), BuildID: "build-fixed", DeploymentID: "verified-instance",
		Quality: contracts.MarketReleaseQuality{Status: contracts.MarketQualityPassed, CheckedAt: "2026-10-29T10:00:00Z", Kind: "native-read-only", Coverage: "Partial read-only protocol checks", Checks: []contracts.MarketReleaseCheck{{ID: "protocol", Label: "Protocol negotiation succeeded", Status: contracts.MarketReleaseCheckPass, ServerID: "verified-instance"}}},
	}, Manifest: manifest}
}

func TestReleaseBackendsRetainEvidenceAfterWithdrawalAndRestart(t *testing.T) {
	for name, create := range releaseBackends() {
		t.Run(name, func(t *testing.T) {
			fixture := create(t)
			input := releaseFixture()
			published, err := fixture.store.Publish(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if published.Status != contracts.MarketReleasePublished || published.Revision != 1 || published.ID == "" {
				t.Fatalf("published = %#v", published)
			}
			encoded, err := json.Marshal(published)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{"manifest", "private-build-value", "private-runtime-value"} {
				if strings.Contains(string(encoded), private) {
					t.Fatalf("public response contains private %s", private)
				}
			}
			originalMetadata := contracts.CloneMCPMetadata(published.Metadata)
			input.Manifest.Metadata.Tags[0] = "caller-changed"
			input.Manifest.Runtime.Env["PASSWORD"] = "caller-changed"
			published.Metadata.Categories[0] = "reader-changed"
			published.Quality.Checks[0].Label = "reader-changed"
			stored, err := fixture.store.GetRecord(t.Context(), input.EntryID, published.ID)
			if err != nil || stored.Manifest.Runtime.Env["PASSWORD"] != "private-runtime-value" || !reflect.DeepEqual(stored.Metadata, originalMetadata) {
				t.Fatalf("evidence aliases callers: %#v, %v", stored, err)
			}
			stored.Manifest.Runtime.Env["PASSWORD"] = "private-reader-changed"
			restarted := fixture.restart()
			current, err := restarted.GetRecord(t.Context(), input.EntryID, published.ID)
			if err != nil || current.Manifest.Runtime.Env["PASSWORD"] != "private-runtime-value" {
				t.Fatalf("restart lost frozen manifest: %#v, %v", current, err)
			}
			before := current.MarketRelease
			withdrawn, err := restarted.Withdraw(t.Context(), input.EntryID, published.ID, 1, "Replaced by a tested version")
			if err != nil || withdrawn.Status != contracts.MarketReleaseWithdrawn || withdrawn.Revision != 2 || withdrawn.WithdrawnAt == "" {
				t.Fatalf("withdrawal = %#v, %v", withdrawn, err)
			}
			if withdrawn.Commit != before.Commit || withdrawn.Digest != before.Digest || withdrawn.PublishedAt != before.PublishedAt || !reflect.DeepEqual(withdrawn.Quality, before.Quality) {
				t.Fatal("withdrawal changed immutable evidence")
			}
			if _, err := restarted.ResolvePublished(t.Context(), input.EntryID, published.ID); !errors.Is(err, ErrWithdrawn) {
				t.Fatalf("withdrawn release resolved: %v", err)
			}
			if _, err := restarted.Publish(t.Context(), releaseFixture()); !errors.Is(err, ErrConflict) {
				t.Fatalf("withdrawn version was reusable: %v", err)
			}
			all, err := fixture.restart().List(t.Context(), input.EntryID)
			if err != nil || len(all) != 1 || all[0].Status != contracts.MarketReleaseWithdrawn {
				t.Fatalf("withdrawal did not survive restart: %#v, %v", all, err)
			}
			other, err := restarted.Get(t.Context(), market.Key("repository", "other", "invoice"), published.ID)
			if err != nil || other != nil {
				t.Fatal("release read crossed source boundary")
			}
		})
	}
}

func TestReleaseVersionReservationAndWithdrawalAreAtomic(t *testing.T) {
	for name, create := range releaseBackends() {
		t.Run(name, func(t *testing.T) {
			store := create(t).store
			const writers = 12
			var published atomic.Int32
			var wait sync.WaitGroup
			errorsFound := make(chan error, writers*2)
			for range writers {
				wait.Add(1)
				go func() {
					defer wait.Done()
					_, err := store.Publish(t.Context(), releaseFixture())
					if err == nil {
						published.Add(1)
					} else if !errors.Is(err, ErrConflict) {
						errorsFound <- err
					}
				}()
			}
			wait.Wait()
			if published.Load() != 1 {
				t.Fatalf("published %d copies of the same version", published.Load())
			}
			input := releaseFixture()
			id := VersionID(input.EntryID, input.Version)
			var withdrawn atomic.Int32
			for range writers {
				wait.Add(1)
				go func() {
					defer wait.Done()
					_, err := store.Withdraw(t.Context(), input.EntryID, id, 1, "Withdraw tested version")
					if err == nil {
						withdrawn.Add(1)
					} else if !errors.Is(err, ErrConflict) {
						errorsFound <- err
					}
				}()
			}
			wait.Wait()
			close(errorsFound)
			for err := range errorsFound {
				t.Error(err)
			}
			if withdrawn.Load() != 1 {
				t.Fatalf("withdrawal CAS allowed %d writers", withdrawn.Load())
			}
			other := releaseFixture()
			other.RepoID = "repo-b"
			other.Manifest.RepoID = other.RepoID
			other.EntryID = market.Key("repository", other.RepoID, other.McpID)
			if _, err := store.Publish(t.Context(), other); err != nil {
				t.Fatalf("independent source cannot use the same label: %v", err)
			}
		})
	}
}

func TestReleaseRejectsUnpinnedOrFailedEvidence(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Record)
	}{
		{"wrong entry", func(record *Record) { record.EntryID = market.Key("repository", "other", record.McpID) }},
		{"moving commit", func(record *Record) { record.Commit = "main"; record.Manifest.Commit = "main" }},
		{"manifest commit mismatch", func(record *Record) { record.Manifest.Commit = strings.Repeat("c", 40) }},
		{"manifest source mismatch", func(record *Record) { record.Manifest.ID = "other" }},
		{"manifest revision mismatch", func(record *Record) { record.SourceRevision = "other-revision" }},
		{"digest missing", func(record *Record) { record.Digest = "" }},
		{"unsafe version", func(record *Record) { record.Version = "../latest" }},
		{"long version", func(record *Record) { record.Version = strings.Repeat("v", 81) }},
		{"long notes", func(record *Record) { record.Notes = strings.Repeat("n", 4001) }},
		{"quality unavailable", func(record *Record) { record.Quality.Status = contracts.MarketQualityUnavailable }},
		{"quality failure", func(record *Record) { record.Quality.Checks[0].Status = contracts.MarketReleaseCheckFail }},
		{"quality timestamp", func(record *Record) { record.Quality.CheckedAt = "not-a-timestamp" }},
		{"unsafe metadata", func(record *Record) { record.Manifest.Metadata.DocumentationURL = "javascript:alert(1)" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := releaseBackends()["json"](t).store
			record := releaseFixture()
			test.change(&record)
			if _, err := store.Publish(t.Context(), record); !errors.Is(err, ErrValidation) {
				t.Fatalf("accepted invalid artifact: %v", err)
			}
			items, err := store.ListAll(t.Context())
			if err != nil || len(items) != 0 {
				t.Fatal("invalid evidence changed release history")
			}
		})
	}
}

type failingStore struct {
	statestore.Store[Document]
	failure error
}

func (store *failingStore) Mutate(ctx context.Context, mutate func(*Document) error) (Document, error) {
	if store.failure != nil {
		return Document{}, store.failure
	}
	return store.Store.Mutate(ctx, mutate)
}

func TestReleasePersistenceFailureDoesNotPublishOrWithdraw(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-versions.json")
	backend := &failingStore{Store: docstore.NewFile(path, CreateDefault, NormalizeDocument), failure: errors.New("injected write outage")}
	store := New(backend)
	input := releaseFixture()
	if _, err := store.Publish(t.Context(), input); err == nil {
		t.Fatal("write failure returned success")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed publication wrote a document: %v", err)
	}
	backend.failure = nil
	current, err := store.Publish(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	backend.failure = errors.New("injected withdrawal outage")
	if _, err := store.Withdraw(t.Context(), input.EntryID, current.ID, 1, "Withdraw version"); err == nil {
		t.Fatal("withdrawal write failure returned success")
	}
	read, err := store.Get(t.Context(), input.EntryID, current.ID)
	if err != nil || read.Status != contracts.MarketReleasePublished || read.Revision != 1 {
		t.Fatal("failed withdrawal changed in-memory state")
	}
	reloaded, err := New(docstore.NewFile(path, CreateDefault, NormalizeDocument)).ResolvePublished(t.Context(), input.EntryID, current.ID)
	if err != nil || reloaded.Revision != 1 {
		t.Fatalf("failed withdrawal changed persistent state: %#v, %v", reloaded, err)
	}
}

func TestReleaseLoadFailsClosedOnCorruptEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-versions.json")
	store := New(docstore.NewFile(path, CreateDefault, NormalizeDocument))
	input := releaseFixture()
	current, err := store.Publish(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document Document
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	corrupt := document.Versions[current.ID]
	corrupt.Manifest.Commit = strings.Repeat("c", 40)
	document.Versions[current.ID] = corrupt
	data, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	restarted := New(docstore.NewFile(path, CreateDefault, NormalizeDocument))
	for range 2 {
		if _, err := restarted.ListAll(t.Context()); !errors.Is(err, ErrValidation) {
			t.Fatalf("corrupt release history became usable: %v", err)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatal("invalid release history was silently rewritten")
	}
}
