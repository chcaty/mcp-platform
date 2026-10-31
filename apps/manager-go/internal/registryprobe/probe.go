// Package registryprobe reports whether the image registry the platform pushes
// built images to is reachable, so the Settings page can show it beside the
// Gateway and BuildKit probes.
//
// The probe answers one question only: does the registry serve /v2/. It does not
// authenticate, so an anonymous 401/403 still counts as reachable — the push
// credentials are a separate concern (the docker config secret) and a registry
// that answers them is a working registry.

package registryprobe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Status is the `registry` object of /api/settings/infra-status.
//
// It mirrors the shape of the `buildkit` object: the Console decides between a
// green and a red indicator from `status === "ok"`, and renders `detail` or
// `error` underneath.
type Status struct {
	// Host is the registry authority taken from the image namespace.
	Host string `json:"host"`
	// URL is the probed endpoint, e.g. `http://192.168.5.15:30500/v2/`.
	URL string `json:"url"`
	// Status is "ok" or "error".
	Status string `json:"status"`
	// LatencyMs is the round-trip time of the successful (or final) attempt.
	LatencyMs int64 `json:"latencyMs"`
	// Detail is the human-readable answer line, e.g. `HTTP 200 · anonymous access`.
	Detail string `json:"detail,omitempty"`
	// Error is the failure reason when Status is "error".
	Error string `json:"error,omitempty"`
}

// Registry status values, matching the BuildKit ones the Console already reads.
const (
	StatusOK    = "ok"
	StatusError = "error"
)

// defaultTimeoutMs mirrors the Gateway probe default (3s per endpoint).
const defaultTimeoutMs = 3000

// probeBodyLimit caps how much of the /v2/ answer is read. The body is only
// drained so the connection can be reused; nothing in it is interpreted.
const probeBodyLimit = 1 << 14

// probeClient is shared by every probe; per-request deadlines come from the
// request context.
var probeClient = &http.Client{}

// Probe checks the registry named by the image namespace prefix, e.g.
// `192.168.5.15:30500/mcp` -> `http://192.168.5.15:30500/v2/`.
//
// A namespace without a host (empty, or a bare namespace such as `mcp`) is
// reported as an error: the Manager has no registry to probe and inventing one
// would show a permanent green dot for a registry nothing pushes to.
//
// Both schemes are tried, TLS first, then plain HTTP, mirroring how BuildKit
// treats a registry that is configured as insecure: a plain-HTTP registry
// answers the second attempt and an HTTPS registry answers the first.
//
// timeoutMs <= 0 uses 3000ms total, split across the two attempts.
func Probe(ctx context.Context, imageNamespace string, timeoutMs int) Status {
	return probeWithClient(ctx, imageNamespace, timeoutMs, probeClient)
}

// probeWithClient is Probe against an explicit client. Tests that need a
// self-signed certificate use it instead of swapping the package-level client,
// which would race with every other probe the package runs.
func probeWithClient(ctx context.Context, imageNamespace string, timeoutMs int, client *http.Client) Status {
	if client == nil {
		client = probeClient
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeoutMs <= 0 {
		timeoutMs = defaultTimeoutMs
	}
	host, err := RegistryHost(imageNamespace)
	if err != nil {
		return Status{Status: StatusError, Error: err.Error()}
	}
	started := time.Now()
	perAttempt := time.Duration(timeoutMs) * time.Millisecond / 2
	if perAttempt <= 0 {
		perAttempt = time.Duration(timeoutMs) * time.Millisecond
	}
	status, err := probeSchemes(ctx, client, host, perAttempt)
	status.Host = host
	status.LatencyMs = time.Since(started).Milliseconds()
	if err != nil {
		status.Status = StatusError
		status.Error = err.Error()
		return status
	}
	return status
}

// probeSchemes tries TLS then plain HTTP and returns the first registry answer.
//
// A server that answers on the configured address is the registry the namespace
// names, so an answer that is not a registry answer (a 404 from some other
// server on the port, a proxy error) is reported instead of retried on the
// other scheme: that port was never configured as the registry's plain-HTTP or
// TLS endpoint. Only a transport failure (nothing listening, a refused
// handshake) moves on to the next scheme; when every scheme failed the
// collected reasons become the error.
func probeSchemes(ctx context.Context, client *http.Client, host string, timeout time.Duration) (Status, error) {
	var failures []string
	for _, scheme := range []string{"https", "http"} {
		endpoint := scheme + "://" + host + "/v2/"
		code, err := fetchV2(ctx, client, endpoint, timeout)
		if err != nil {
			failures = append(failures, scheme+": "+probeErrorMessage(err))
			continue
		}
		switch {
		case code == http.StatusOK, code == http.StatusNoContent:
			return Status{URL: endpoint, Status: StatusOK, Detail: fmt.Sprintf("HTTP %d · anonymous access", code)}, nil
		case code == http.StatusUnauthorized:
			// Reachable and behaving like a registry: Harbor answers 401 until a
			// token is presented, and the push path supplies one.
			return Status{URL: endpoint, Status: StatusOK, Detail: "HTTP 401 · credentials required"}, nil
		case code == http.StatusForbidden:
			return Status{URL: endpoint, Status: StatusOK, Detail: "HTTP 403 · access denied"}, nil
		case code >= 200 && code < 300:
			return Status{URL: endpoint, Status: StatusOK, Detail: fmt.Sprintf("HTTP %d", code)}, nil
		default:
			// Something answered, so the address is right but this scheme does not
			// speak the registry API. Report it rather than silently trying another
			// port that was never configured.
			return Status{URL: endpoint, Status: StatusError, Error: fmt.Sprintf("HTTP %d", code)}, nil
		}
	}
	// No scheme ever answered, so there is no endpoint to name: reporting one
	// would tell the operator a scheme was reachable when nothing replied.
	return Status{Status: StatusError}, fmt.Errorf("unreachable: %s", strings.Join(failures, "; "))
}

// fetchV2 performs one GET of the registry version endpoint and drains the body.
// A non-2xx answer is not an error: only a transport failure is.
func fetchV2(ctx context.Context, client *http.Client, endpoint string, timeout time.Duration) (int, error) {
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, probeBodyLimit))
	return response.StatusCode, nil
}

// RegistryHost returns the registry authority named by an image namespace.
//
//	192.168.5.15:30500/mcp          -> 192.168.5.15:30500
//	https://registry.example.com/n  -> registry.example.com
//
// The empty string and a bare namespace (`mcp`, `mcp/team`) name no registry, so
// they are rejected instead of probing a synthesised host; a registry authority
// must carry a dot (a DNS name), an explicit port, or be `localhost`.
func RegistryHost(imageNamespace string) (string, error) {
	value := strings.TrimSpace(imageNamespace)
	if value == "" {
		return "", errors.New("no image registry configured")
	}
	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" {
			return "", fmt.Errorf("invalid image namespace %q", imageNamespace)
		}
		return parsed.Host, nil
	}
	host := value
	if slash := strings.Index(value, "/"); slash >= 0 {
		host = value[:slash]
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", fmt.Errorf("invalid image namespace %q", imageNamespace)
	}
	// A registry authority is a host, optionally with a port. Anything else
	// (a path, a stray space) means the namespace was written without a host and
	// probing it would only produce a misleading "unreachable".
	if strings.ContainsAny(host, " \t") || strings.Contains(host, "@") {
		return "", fmt.Errorf("invalid image namespace %q", imageNamespace)
	}
	// A namespace such as `mcp` names no host: Docker would read it as the
	// Docker Hub project `mcp`, so probing `mcp` as a hostname can only report a
	// misleading DNS failure. `localhost` stays usable as the one single-label
	// name that really is a host.
	if !strings.Contains(host, ".") && !strings.Contains(host, ":") && host != "localhost" {
		return "", fmt.Errorf("invalid image namespace %q: no registry host", imageNamespace)
	}
	return host, nil
}

// probeErrorMessage renders a transport failure without repeating the URL, which
// the status already carries.
func probeErrorMessage(err error) string {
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
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "request timed out"
	}
	return err.Error()
}
