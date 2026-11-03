package tasktoken

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

// TargetID identifies a runtime independently of the Gateway connection. A
// single-address replacement changes its URL or capability revision. A pinned
// replica instead keeps its own URL across rolling changes to the parent route.
// Credentials are included because an endpoint may namespace tasks by tenant.
func TargetID(entry contracts.RouteServerEntry, podID, revision string) string {
	return routetarget.ID(entry, podID, revision)
}
