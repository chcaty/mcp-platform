package database

import (
	"encoding/json"
	"testing"
)

func TestCollectionEntitiesUsesFieldName(t *testing.T) {
	document := testDoc{Version: 1, Items: map[string]testItem{"a": {Name: "A"}}}
	entities, err := collectionEntities(&document, "Items")
	if err != nil {
		t.Fatalf("collectionEntities failed: %v", err)
	}
	if len(entities) != 1 || string(entities["a"]) != `{"name":"A"}` {
		t.Fatalf("unexpected entities: %v", entities)
	}
	if _, err := collectionEntities(&document, "Missing"); err == nil {
		t.Fatal("expected an unknown field to error")
	}
}

func TestSetCollectionEntitiesRoundTrips(t *testing.T) {
	var document testDoc
	if err := setCollectionEntities(&document, "Items", map[string]json.RawMessage{
		"a": json.RawMessage(`{"name":"A"}`),
	}); err != nil {
		t.Fatalf("setCollectionEntities failed: %v", err)
	}
	if document.Items["a"].Name != "A" {
		t.Fatalf("unexpected document: %+v", document)
	}
}

func TestCollectionEntitiesRejectsNonStringKeys(t *testing.T) {
	type invalidDocument struct {
		Items map[int]testItem
	}
	document := invalidDocument{Items: map[int]testItem{1: {Name: "A"}}}
	if _, err := collectionEntities(&document, "Items"); err == nil {
		t.Fatal("collection with non-string keys must be rejected")
	}
	if err := setCollectionEntities(&document, "Items", map[string]json.RawMessage{"1": json.RawMessage(`{"name":"A"}`)}); err == nil {
		t.Fatal("loading into non-string map must return an error instead of panicking")
	}
}

func TestCollectionEntitiesRejectsPrivateField(t *testing.T) {
	document := struct {
		items map[string]testItem
	}{items: map[string]testItem{"a": {Name: "A"}}}
	if _, err := collectionEntities(&document, "items"); err == nil {
		t.Fatal("private collection field must return an error instead of panicking")
	}
	if err := setCollectionEntities(&document, "items", nil); err == nil {
		t.Fatal("private collection field must not be mutated")
	}
}

// ---------------------------------------------------------------------------
// PgStateTable mapping
// ---------------------------------------------------------------------------

// TestPgStateTableFieldMapping pins how a PgStateTable maps a collection onto a
// table.
//
// PgStateTable.MapKey is the **Go field name** (state_store.go:32-38), not the
// JSON property name: collectionEntities/setCollectionEntities resolve it with
// reflect's FieldByName. The TypeScript original uses the JSON property name
// instead (pg-state-store.ts:12-15, `document[mapKey]`), so a migration must
// translate the value (e.g. "deployments" -> "Deployments"); the two names
// coincide only when the Go field happens to be lowercase, which it never is for
// exported fields. The struct documents this, so it is a difference to be aware
// of rather than a bug.
