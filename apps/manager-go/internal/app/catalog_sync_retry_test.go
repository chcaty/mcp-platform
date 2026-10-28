package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestCatalogSyncRetriesWithoutAnotherRegistryChange(t *testing.T) {
	registry := newSyncRegistry(t)
	var attempts atomic.Int32
	recovered := make(chan struct{}, 1)
	stop := startCatalogSync(t.Context(), func(context.Context) error {
		if attempts.Add(1) == 1 {
			return errors.New("temporary storage failure")
		}
		select {
		case recovered <- struct{}{}:
		default:
		}
		return nil
	}, registry, discardLogger())
	t.Cleanup(stop)
	triggerChange(t, registry)
	select {
	case <-recovered:
	case <-time.After(3 * time.Second):
		t.Fatal("a failed catalog sync was abandoned without another registry event")
	}
}
