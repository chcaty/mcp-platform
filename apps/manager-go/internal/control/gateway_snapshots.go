package control

import (
	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/manager/internal/mcpclient"
)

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

func DownstreamCapabilityTools(tools []mcpclient.Tool) []mcpclient.Tool {
	return gatewaystate.DownstreamCapabilityTools(tools)
}
