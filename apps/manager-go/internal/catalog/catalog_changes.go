package catalog

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	"github.com/mcp-platform/manager/internal/database"
)

type repositoryRecord struct {
	Spec  contracts.RepositorySpec
	Entry CatalogEntry
}

func trackCatalogChanges(store database.StateStore[CatalogDocument]) *changes.Index {
	return changes.Track(store, "", func(d CatalogDocument) map[string]repositoryRecord {
		records := make(map[string]repositoryRecord, len(d.Repositories))
		for id, spec := range d.Repositories {
			records[id] = repositoryRecord{Spec: spec, Entry: d.Checkouts[id]}
		}
		for id, entry := range d.Checkouts {
			if _, ok := records[id]; !ok {
				records[id] = repositoryRecord{Entry: entry}
			}
		}
		return records
	}, func(id string, _ repositoryRecord) changes.Scope { return changes.Scope{Repository: id} })
}

// Watch wakes collection readers; its version must not be exposed to clients.
func (s *Service) Watch() changes.Revision { return s.changes.WatchAll() }
