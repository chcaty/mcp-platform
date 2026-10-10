package node

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
)

// buildAuthenticator resolves the configuration into an authenticator. `mapping`
// nil means the platform default, which is what the Gateway uses before its
// first route snapshot arrives.
//
// A failure leaves the caller's previous authenticator untouched: the Gateway
// must not fall back to accepting anything it cannot check.
func (n *Node) buildAuthenticator(mapping *contracts.ClaimMapping) error {
	identityOptions := n.cfg.IdentityOptions(n.jwks, mapping)

	// AUTH_MODE=none impersonates a fixed intranet identity: there is no token to
	// map, so the department resolver is neither built nor validated. Node returns
	// from createAuthenticator before createDepartmentResolver for the same
	// reason, which is what keeps a "none" deployment working without any FastDB
	// configuration.
	if identityOptions.Mode != identity.ModeNone {
		effective := identity.DefaultClaimMapping()
		if mapping != nil {
			effective = *mapping
		}
		departments, err := identity.FastDBDepartmentResolverFromEnv(n.cfg.DepartmentOptions(), effective, nil)
		if err != nil {
			return err
		}
		// Only assign a real resolver: a nil *FastDBDepartmentResolver stored in
		// the interface would be non-nil to the type switch and panic on use.
		if departments != nil {
			identityOptions.Departments = departments
		}
	}

	authenticator, err := identity.New(identityOptions)
	if err != nil {
		return err
	}
	n.authenticator = authenticator
	return nil
}
