package identity

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
)

// A department query carries a service credential. Keep redirects on the
// configured origin, including the port, before net/http can forward headers.
func departmentRedirect(request *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) >= 10 {
		return errors.New("department query exceeded its redirect limit")
	}
	origin := via[0].URL
	if request.URL.User != nil || !strings.EqualFold(request.URL.Scheme, origin.Scheme) || !strings.EqualFold(request.URL.Host, origin.Host) {
		return errors.New("department query redirect must stay on its origin")
	}
	return nil
}

// validateDepartmentMapping requires the mapping a resolver needs. The Gateway
// authenticates before its first route snapshot arrives, so a missing department
// mapping has to be caught at construction rather than at the first request.
func validateDepartmentMapping(mapping contracts.DepartmentClaimMapping) error {
	if strings.TrimSpace(mapping.Source) == "" {
		return errors.New("claimMapping.department is required when Gateway FastDB department mapping is enabled")
	}
	return nil
}

// validateDepartmentServiceURL requires HTTPS, or HTTP on loopback, or HTTP with
// the explicit insecure opt-in: the access token travels in a header, so a plain
// HTTP endpoint off-box would leak it on the network.
func validateDepartmentServiceURL(raw string, allowInsecureHTTP bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("GATEWAY_FASTDB_SERVICE_URL must not be empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("GATEWAY_FASTDB_SERVICE_URL is not a URL: %w", err)
	}
	loopback := parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1" ||
		parsed.Hostname() == "::1" || parsed.Hostname() == "[::1]"
	switch {
	case parsed.Scheme == "https":
	case parsed.Scheme == "http" && (loopback || allowInsecureHTTP):
	default:
		return "", errors.New("GATEWAY_FASTDB_SERVICE_URL must use HTTPS (HTTP is allowed only for loopback or when explicitly enabled)")
	}
	if parsed.Host == "" {
		return "", errors.New("GATEWAY_FASTDB_SERVICE_URL must include a host")
	}
	return strings.TrimSuffix(parsed.String(), "/"), nil
}

// FastDBDepartmentOptions carries the environment values the resolver needs.
type FastDBDepartmentOptions struct {
	ServiceURL        string
	AccessToken       string
	Database          string
	RequestTimeoutMS  string
	CacheTTLMS        string
	AllowInsecureHTTP string
}

// FastDBDepartmentResolverFromEnv builds the resolver a Gateway needs, or nil
// when no FastDB value is configured.
//
// Configuration is all-or-nothing: a partial set is an error, because a Gateway
// that half-resolves departments would forward users with no department and no
// way to tell why.
func FastDBDepartmentResolverFromEnv(options FastDBDepartmentOptions, mapping contracts.ClaimMapping, client *http.Client) (*FastDBDepartmentResolver, error) {
	values := []string{options.ServiceURL, options.AccessToken, options.Database}
	configured := 0
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			configured++
		}
	}
	if configured == 0 {
		return nil, nil
	}
	if configured != len(values) {
		return nil, errors.New("GATEWAY_FASTDB_SERVICE_URL, GATEWAY_FASTDB_ACCESS_TOKEN and GATEWAY_FASTDB_DATABASE must be configured together")
	}
	if mapping.Department == nil {
		return nil, errors.New("claimMapping.department is required when Gateway FastDB department mapping is enabled")
	}
	timeout, err := departmentDuration(options.RequestTimeoutMS, departmentDefaultTimeoutMS, "GATEWAY_FASTDB_REQUEST_TIMEOUT_MS")
	if err != nil {
		return nil, err
	}
	cacheTTL, err := departmentDuration(options.CacheTTLMS, departmentDefaultCacheTTLMS, "GATEWAY_DEPARTMENT_CACHE_TTL_MS")
	if err != nil {
		return nil, err
	}
	return NewFastDBDepartmentResolver(FastDBDepartmentResolverOptions{
		ServiceURL:        options.ServiceURL,
		AccessToken:       options.AccessToken,
		Database:          options.Database,
		Mapping:           *mapping.Department,
		Timeout:           timeout,
		CacheTTL:          cacheTTL,
		AllowInsecureHTTP: strings.EqualFold(strings.TrimSpace(options.AllowInsecureHTTP), "true"),
		HTTPClient:        client,
	})
}

// departmentDuration parses a millisecond environment value, rejecting anything
// that is not a positive integer rather than falling back to the default: a typo
// would otherwise silently change the timeout.
func departmentDuration(raw string, fallbackMS int, label string) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return time.Duration(fallbackMS) * time.Millisecond, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", label)
	}
	return time.Duration(parsed) * time.Millisecond, nil
}
