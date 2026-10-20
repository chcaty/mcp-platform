package control

import "github.com/mcp-platform/manager/internal/gatewayregistry"

type (
	Registry        = gatewayregistry.Registry
	RegistryOptions = gatewayregistry.RegistryOptions
)

func NewRegistry(options RegistryOptions) *Registry {
	return gatewayregistry.NewRegistry(options)
}
