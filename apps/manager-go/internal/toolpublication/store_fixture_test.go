package toolpublication

import (
	"context"
)

// staticPublicationStore is a StateStore that hands out the very document it was
// built with — no defensive copy — so a test can see whether a projection aliases
// the stored document. The production DocStore deep-copies, so this stub is
// stricter than the real store: it is what makes a missing copy in the projection
// observable.
type staticPublicationStore struct {
	document Document
}

func (s staticPublicationStore) Load(context.Context) (Document, error) {
	return s.document, nil
}

func (s staticPublicationStore) Get() Document { return s.document }

func (s staticPublicationStore) Mutate(context.Context, func(*Document) error) (Document, error) {
	return s.document, nil
}

func (s staticPublicationStore) Loaded() bool { return true }
