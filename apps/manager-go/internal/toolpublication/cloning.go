package toolpublication

import (
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
)

// clonePublication copies a publication's slices and revisions so callers cannot
// mutate the store's in-memory document through a returned value. The copies are
// always non-nil so an empty draft still marshals as [], like the TypeScript
// record.
func clonePublication(publication contracts.ToolPublication) contracts.ToolPublication {
	cloned := publication
	cloned.Draft = make([]contracts.ToolPublicationDraftBinding, len(publication.Draft))
	copy(cloned.Draft, publication.Draft)
	if publication.ActiveRevision != nil {
		revision := cloneRevision(*publication.ActiveRevision)
		cloned.ActiveRevision = &revision
	}
	if publication.PreviousRevision != nil {
		revision := cloneRevision(*publication.PreviousRevision)
		cloned.PreviousRevision = &revision
	}
	return cloned
}

// cloneRevision returns a revision whose tool descriptors are not aliases of the
// stored document.
//
// It used to copy the slice only, leaving every `Descriptor any` map shared with
// the store (cloneBindings in this file already deep-copied, so the file held two
// notions of "copy"). The store now hands out a deep copy of its document too, so
// this is defence in depth rather than the only guard — but a helper named "copy"
// should not leave half the value aliased.
func cloneRevision(revision contracts.ToolPublicationRevision) contracts.ToolPublicationRevision {
	cloned, err := jsonvalue.Clone(revision)
	if err != nil {
		// A revision is JSON by construction — it is stored as one — so this is
		// unreachable; the slice copy keeps the copy semantics honest anyway.
		cloned = revision
		cloned.Tools = make([]contracts.ToolPublicationBinding, len(revision.Tools))
		copy(cloned.Tools, revision.Tools)
	}
	if cloned.Tools == nil {
		// An empty collection marshals as [], never null — the contract the
		// sibling clonePublication documents for Draft. A revision whose stored
		// document omitted `tools` (or held null) must not serialize as
		// "tools": null: the wire shape is part of what the Gateway reads.
		cloned.Tools = []contracts.ToolPublicationBinding{}
	}
	return cloned
}

// Keep subsecond precision so a recreated ID can be distinguished from the
// publication whose draft was resolved moments earlier.
func publicationTimestamp() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
