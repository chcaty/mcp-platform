package control

import "github.com/mcp-platform/manager/internal/gatewaystate"

// The control plane still uses these names while consumers adopt gatewaystate.
type (
	ServerStatus   = gatewaystate.ServerStatus
	ServerSnapshot = gatewaystate.ServerSnapshot
)

const (
	ServerConnected             = gatewaystate.ServerConnected
	ServerError                 = gatewaystate.ServerError
	ServerDisabled              = gatewaystate.ServerDisabled
	PlatformCurrentUserToolName = gatewaystate.PlatformCurrentUserToolName
)

func SafeSnapshot(snapshot ServerSnapshot) ServerSnapshot {
	return gatewaystate.SafeSnapshot(snapshot)
}
