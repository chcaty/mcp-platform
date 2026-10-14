// Gateway/BuildKit runtime status helpers shown on the Settings page.
// Ported from the removed apps/manager/src/control/infra-status.ts.

package gatewaynodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// GatewayNodeInput is one Gateway endpoint to probe.
type GatewayNodeInput struct {
	// ID is the short label for the node; the URL host is used when it is empty.
	ID string `json:"id"`
	// URL is the base URL of the gateway node, e.g. `http://gateway-1:8090`.
	URL string `json:"url"`
}

// GatewayNodeStatus is the probe result for one Gateway node.
type GatewayNodeStatus struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	Status    string `json:"status"` // "ok" | "error"
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

// gatewayProbeTimeoutDefault mirrors the TypeScript default
// (`options.timeoutMs ?? 3_000`).
const gatewayProbeTimeoutDefault = 3000

// gatewayHealthPayloadLimit caps how much of a health response is decoded. The
// TypeScript reads the whole body; the cap only guards against a misbehaving
// proxy answering with an unbounded stream.
const gatewayHealthPayloadLimit = 1 << 20

// gatewayHealthyPayloadStatuses mirrors HEALTHY_PAYLOAD_STATUSES: the gateway
// answers `GET /health` (alias `GET /health/ready`) with `{status:"ready"}`,
// `GET /health/live` with `{status:"ok"}`, and older builds answered
// `{status:"ok"}` on `/health`. All of these count as healthy.
var gatewayHealthyPayloadStatuses = map[string]struct{}{
	"ok":      {},
	"ready":   {},
	"healthy": {},
	"up":      {},
}

// gatewayHealthClient is shared by every probe; the per-request deadline comes
// from the request context, exactly like the TypeScript `AbortSignal.timeout`.
var gatewayHealthClient = &http.Client{}

// gatewayHealthPayload is the subset of the health document the probe inspects.
// Status stays untyped so a payload whose `status` is not a string can be told
// apart from one that has no `status` at all, as the TypeScript does.
type gatewayHealthPayload struct {
	Status any `json:"status"`
}

// ProbeGatewayNodes probes each Gateway node's /health endpoint concurrently
// and returns one status per input, in input order.
//
// A node is healthy when its health endpoint answers 2xx with a healthy payload;
// anything else — a non-2xx response, an unexpected payload, or a transport
// error — is reported as `status: "error"` with the reason in Error. It never
// panics and never returns an error: every failure is one node's status.
// timeoutMs <= 0 uses the TypeScript default of 3000ms.
func ProbeGatewayNodes(ctx context.Context, nodes []GatewayNodeInput, timeoutMs int) []GatewayNodeStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeoutMs <= 0 {
		timeoutMs = gatewayProbeTimeoutDefault
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond

	statuses := make([]GatewayNodeStatus, len(nodes))
	var wg sync.WaitGroup
	for index, node := range nodes {
		wg.Add(1)
		go func(index int, node GatewayNodeInput) {
			defer wg.Done()
			statuses[index] = probeGatewayNode(ctx, node, timeout)
		}(index, node)
	}
	wg.Wait()
	return statuses
}

// probeGatewayNode probes one node, mirroring the per-node body of the
// TypeScript `probeGatewayNodes`.
func probeGatewayNode(ctx context.Context, input GatewayNodeInput, timeout time.Duration) GatewayNodeStatus {
	base, err := gatewayProbeBaseURL(input.URL)
	if err != nil {
		return GatewayNodeStatus{
			ID:     gatewayNodeFallbackLabel(input),
			URL:    input.URL,
			Status: "error",
			Error:  err.Error(),
		}
	}
	healthURL := base.ResolveReference(&url.URL{Path: "health"}).String()
	readyURL := base.ResolveReference(&url.URL{Path: "health/ready"}).String()
	label := gatewayNodeLabel(input, base)

	started := time.Now()
	status, payload, err := fetchGatewayHealth(ctx, healthURL, timeout)
	latencyMs := time.Since(started).Milliseconds()
	if err != nil {
		return GatewayNodeStatus{ID: label, URL: input.URL, Status: "error", LatencyMs: latencyMs, Error: gatewayProbeErrorMessage(err)}
	}
	if gatewayResponseOK(status) && isHealthyGatewayPayload(payload) {
		return GatewayNodeStatus{ID: label, URL: input.URL, Status: "ok", LatencyMs: latencyMs}
	}
	// An unexpected payload shape (or a proxy that swallows `/health`) must not
	// mark a running node down: retry on the readiness alias.
	if !gatewayResponseOK(status) || gatewayPayloadStatusMissing(payload) {
		readyStatus, readyPayload, readyErr := fetchGatewayHealth(ctx, readyURL, timeout)
		if readyErr == nil && gatewayResponseOK(readyStatus) && isHealthyGatewayPayload(readyPayload) {
			return GatewayNodeStatus{ID: label, URL: input.URL, Status: "ok", LatencyMs: time.Since(started).Milliseconds()}
		}
	}
	if !gatewayResponseOK(status) {
		return GatewayNodeStatus{ID: label, URL: input.URL, Status: "error", LatencyMs: latencyMs, Error: fmt.Sprintf("HTTP %d", status)}
	}
	return GatewayNodeStatus{ID: label, URL: input.URL, Status: "error", LatencyMs: latencyMs, Error: "unexpected /health payload"}
}

// fetchGatewayHealth performs one GET and decodes the health document. A non-2xx
// response is not an error — only a transport failure is; an unreadable or
// non-JSON body simply leaves the payload empty, as the TypeScript does when
// `response.json()` throws.
func fetchGatewayHealth(ctx context.Context, rawURL string, timeout time.Duration) (int, gatewayHealthPayload, error) {
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, gatewayHealthPayload{}, err
	}
	response, err := gatewayHealthClient.Do(request)
	if err != nil {
		return 0, gatewayHealthPayload{}, err
	}
	defer func() { _ = response.Body.Close() }()

	var payload gatewayHealthPayload
	if body, readErr := io.ReadAll(io.LimitReader(response.Body, gatewayHealthPayloadLimit)); readErr == nil {
		// A body that is not a JSON object leaves the payload empty, which the
		// caller treats as an unhealthy/unknown payload.
		_ = json.Unmarshal(body, &payload)
	}
	return response.StatusCode, payload, nil
}

// gatewayResponseOK reports whether an HTTP status is in the 2xx range, matching
// the TypeScript `response.ok`.
func gatewayResponseOK(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}

// isHealthyGatewayPayload mirrors `isHealthyPayload`: only a string `status`
// naming a known healthy state counts.
func isHealthyGatewayPayload(payload gatewayHealthPayload) bool {
	status, isString := payload.Status.(string)
	if !isString {
		return false
	}
	_, healthy := gatewayHealthyPayloadStatuses[strings.ToLower(status)]
	return healthy
}

// gatewayPayloadStatusMissing mirrors the TypeScript `!payload.status`: a
// missing or falsy `status` means the document is not a usable health report,
// while a present-but-unexpected value is reported as an unexpected payload.
func gatewayPayloadStatusMissing(payload gatewayHealthPayload) bool {
	switch value := payload.Status.(type) {
	case nil:
		return true
	case string:
		return value == ""
	case bool:
		return !value
	case float64:
		return value == 0
	default:
		// Objects and arrays are truthy in JavaScript.
		return false
	}
}

// gatewayProbeBaseURL mirrors the TypeScript URL join: a base URL that does not
// end in a slash gets one appended before parsing, so the relative `health`
// reference replaces the last path segment instead of being appended to it.
func gatewayProbeBaseURL(raw string) (*url.URL, error) {
	value := raw
	if !strings.HasSuffix(value, "/") {
		value += "/"
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %v", err)
	}
	if parsed.Scheme == "" {
		return nil, errors.New("invalid URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("unsupported protocol %q", parsed.Scheme+":")
	}
	if parsed.Host == "" {
		return nil, errors.New("invalid URL")
	}
	return parsed, nil
}

// gatewayNodeLabel mirrors `nodeLabel`: the configured id wins, otherwise the
// URL host (with its explicit port when it has one). Go's URL.Hostname strips
// the brackets from an IPv6 literal where the TypeScript keeps them, so they are
// restored to keep the label identical.
func gatewayNodeLabel(input GatewayNodeInput, parsed *url.URL) string {
	if id := strings.TrimSpace(input.ID); id != "" {
		return id
	}
	host := parsed.Hostname()
	if host == "" {
		host = parsed.Host
	}
	if host == "" {
		host = "gateway"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := parsed.Port(); port != "" {
		return host + ":" + port
	}
	return host
}

// gatewayNodeFallbackLabel mirrors the TypeScript id fallback used when the URL
// cannot be parsed at all (`input.id ?? input.url`).
func gatewayNodeFallbackLabel(input GatewayNodeInput) string {
	if input.ID != "" {
		return input.ID
	}
	return input.URL
}

// gatewayProbeErrorMessage renders a transport failure. The TypeScript reports
// the fetch rejection message; Go's *url.Error repeats the request URL, which
// the status already carries, so it is unwrapped.
func gatewayProbeErrorMessage(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	case errors.Is(err, context.Canceled):
		return "request canceled"
	}
	return err.Error()
}

// ParseGatewayNodesEnv parses the `GATEWAY_NODES` environment variable. It
// accepts a comma-separated list of node URLs, optionally labeled as
// `label=http://host:port`:
//
//	GATEWAY_NODES=gateway-1=http://gateway-1:8090,http://gateway-2:8090
//
// It mirrors `parseGatewayNodesEnv` in the TypeScript and returns an empty slice
// for an unset or blank value.
func ParseGatewayNodesEnv(raw string) []GatewayNodeInput {
	if strings.TrimSpace(raw) == "" {
		return []GatewayNodeInput{}
	}
	parts := strings.Split(raw, ",")
	nodes := make([]GatewayNodeInput, 0, len(parts))
	for _, rawPart := range parts {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		if equal := strings.Index(part, "="); equal > 0 {
			label := part[:equal]
			if strings.TrimSpace(label) != "" && !strings.Contains(label, "/") {
				nodes = append(nodes, GatewayNodeInput{ID: strings.TrimSpace(label), URL: strings.TrimSpace(part[equal+1:])})
				continue
			}
		}
		nodes = append(nodes, GatewayNodeInput{URL: part})
	}
	return nodes
}

// gatewayUnreachableHosts are loopback/unspecified hosts: they name nothing
// another workload can dial.
var gatewayUnreachableHosts = map[string]struct{}{
	"localhost": {},
	"0.0.0.0":   {},
	"::1":       {},
}

// isGatewayUnreachableHost mirrors `isUnreachableHost`.
func isGatewayUnreachableHost(hostname string) bool {
	host := strings.ToLower(hostname)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	if _, unreachable := gatewayUnreachableHosts[host]; unreachable {
		return true
	}
	return strings.HasPrefix(host, "127.")
}

// gatewayCallableBaseURL mirrors `callableBaseUrl`: it normalises a configured
// Gateway URL into a copyable base address, or returns "" when the value is
// empty, relative, a non-HTTP scheme, or a loopback host that no other workload
// can reach. A Gateway can sit behind a path prefix, so the prefix is kept; only
// the trailing slash is dropped so the `/mcp` suffix cannot double up.
func gatewayCallableBaseURL(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return ""
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	if parsed.Hostname() == "" || isGatewayUnreachableHost(parsed.Hostname()) {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host + strings.TrimRight(parsed.EscapedPath(), "/")
}

// GatewayClusterBaseURL returns the base URL of the Gateway as reachable from
// inside the deployment, which the Console turns into the in-cluster call entry
// (`<base>/mcp`) next to the public address. It returns "" when no candidate can
// serve as one.
//
// `GATEWAY_NODES` wins over `internalURL`: the Helm chart renders the former as
// the namespace-qualified Service DNS name
// (`<fullname>-gateway.<namespace>.svc`), which resolves from every namespace,
// while the latter is the bare Service name Manager dials itself and only
// resolves inside its own namespace. Manager's built-in default
// (`http://127.0.0.1:8090`) is never advertised — it names nothing another
// workload can call — so an unconfigured Manager reports no in-cluster entry and
// the Console shows the public address only. Mirrors `gatewayClusterBaseUrl`.
func GatewayClusterBaseURL(nodes []GatewayNodeInput, internalURL string) string {
	for _, node := range nodes {
		if base := gatewayCallableBaseURL(node.URL); base != "" {
			return base
		}
	}
	return gatewayCallableBaseURL(internalURL)
}
