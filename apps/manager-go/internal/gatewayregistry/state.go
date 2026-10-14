package gatewayregistry

import "github.com/mcp-platform/manager/internal/gatewaystate"

type ServerSnapshot = gatewaystate.ServerSnapshot

const (
	ServerConnected = gatewaystate.ServerConnected
	ServerError     = gatewaystate.ServerError
	ServerDisabled  = gatewaystate.ServerDisabled
)
