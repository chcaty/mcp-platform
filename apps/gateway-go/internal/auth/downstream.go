// Package auth resolves the credentials the Gateway presents downstream and the
// GoodCrew token a caller may carry: `secret:` header references and
// `authentication.secretRef` (packages/go-contracts/secretref), plus the
// downstream header shape the Node Gateway sends.
package auth

import (
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/secretref"
)

// DownstreamHeaders builds the HTTP headers for authenticating to a downstream
// MCP server.
//
// A header value is used verbatim unless it carries the `secret:` prefix, which
// is resolved; `authentication.secretRef` is always resolved. That asymmetry is
// the TypeScript contract (the removed apps/gateway/src/downstream-auth.ts): a static header
// may legitimately hold a literal value, while a `secretRef` names a secret —
// and a `secret:NAME` reference is looked up in the environment or the mounted
// secrets directory rather than used as the literal string.
func DownstreamHeaders(config contracts.RouteServerEntry) (map[string]string, error) {
	headers := make(map[string]string)

	for name, value := range config.Headers {
		if !strings.HasPrefix(value, "secret:") {
			headers[name] = value
			continue
		}
		resolved, err := secretref.Read(strings.TrimSpace(value[len("secret:"):]))
		if err != nil {
			return nil, fmt.Errorf("header %s: %w", name, err)
		}
		headers[name] = resolved
	}

	if config.Authentication != nil {
		auth := config.Authentication
		secret, err := secretref.Read(auth.SecretRef)
		if err != nil {
			return nil, fmt.Errorf("authentication secret: %w", err)
		}
		switch auth.Type {
		case "api-key":
			headerName := auth.Header
			if headerName == "" {
				return nil, fmt.Errorf("api-key authentication requires a header")
			}
			headers[headerName] = secret
		case "bearer":
			headers["Authorization"] = "Bearer " + secret
		default:
			headerName := auth.Header
			if headerName == "" {
				headerName = "Authorization"
			}
			headers[headerName] = secret
		}
	}

	if len(headers) == 0 {
		return nil, nil
	}
	return headers, nil
}
