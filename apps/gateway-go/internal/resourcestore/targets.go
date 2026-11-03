package resourcestore

import (
	"context"

	"github.com/mcp-platform/contracts"
)

// LookupTargets preserves compatibility with server-only stores. A precise
// local binding must supersede that fallback when layered with an older peer.
func LookupTargets(ctx context.Context, store Store, key string) ([]contracts.LearnedResourceOwner, error) {
	if precise, ok := store.(interface {
		Targets(context.Context, string) ([]contracts.LearnedResourceOwner, error)
	}); ok {
		return precise.Targets(ctx, key)
	}
	ids, err := store.Owners(ctx, key)
	if err != nil {
		return nil, err
	}
	owners := make([]contracts.LearnedResourceOwner, 0, len(ids))
	for _, id := range ids {
		owners = append(owners, contracts.LearnedResourceOwner{ServerID: id})
	}
	return owners, nil
}
