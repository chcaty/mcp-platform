package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/mcp-platform/manager/internal/foundation/httpx"
)

// WaitForRevision blocks until the Gateway has applied a published revision.
func (r *Registry) WaitForRevision(ctx context.Context, revision int64, timeout time.Duration) error {
	ctx, done, err := r.beginOperation(ctx)
	if err != nil {
		return err
	}
	defer done()
	if timeout <= 0 {
		timeout = r.options.ApplyTimeout
	}
	endpoint := joinURL(r.options.GatewayBaseURL, "/internal/control-status")
	deadline := time.Now().Add(timeout)
	lastError := "Gateway has not acknowledged the revision"

	httpClient := httpx.WithoutRedirects(r.options.HTTPClient)

	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		probeTimeout := 2 * time.Second
		if remaining < probeTimeout {
			probeTimeout = remaining
		}
		if probeTimeout <= 0 {
			break
		}
		probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
		request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			return err
		}
		if token := r.controlCredential(); token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := httpClient.Do(request)
		if err != nil {
			lastError = err.Error()
			cancel()
		} else {
			var body struct {
				Revision int64 `json:"revision"`
			}
			decodeErr := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&body)
			_ = response.Body.Close()
			cancel()
			if response.StatusCode >= 200 && response.StatusCode < 300 && decodeErr == nil {
				if body.Revision >= revision {
					return nil
				}
				lastError = fmt.Sprintf("Gateway is at revision %d, waiting for %d", body.Revision, revision)
			} else {
				lastError = fmt.Sprintf("Gateway control status returned HTTP %d", response.StatusCode)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("Gateway did not apply route revision %d: %s", revision, lastError)
}

// ControlAuthorization returns the Authorization header value the Manager uses
// for its own inventory traffic against the Gateway, or "" when no credential is
// configured. It is what a probe must present: the Manager's long-lived calls
// authenticate with the control credential, never with an end user's token.
func (r *Registry) ControlAuthorization() string {
	if credential := r.controlCredential(); credential != "" {
		return "Bearer " + credential
	}
	return ""
}

func (r *Registry) controlCredential() string {
	if r.options.ControlToken != "" {
		return r.options.ControlToken
	}
	return r.options.BearerToken
}
