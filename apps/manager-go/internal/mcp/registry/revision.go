package registry

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"time"

	"github.com/mcp-platform/manager/internal/foundation/ctxwait"
	"github.com/mcp-platform/manager/internal/foundation/httpx"
	"golang.org/x/sync/errgroup"
)

// WaitForRevision waits for all ready Service backends, or the configured
// origin when it is a single endpoint. The same deadline covers topology
// discovery, HTTP acknowledgements, retries and the final membership check.
func (r *Registry) WaitForRevision(parent context.Context, revision int64, timeout time.Duration) error {
	lifetime, done, err := r.beginOperation(parent)
	if err != nil {
		return err
	}
	defer done()
	if timeout <= 0 {
		timeout = r.options.ApplyTimeout
	}
	ctx, cancel := context.WithTimeout(lifetime, timeout)
	defer cancel()
	client := httpx.WithoutRedirects(r.options.HTTPClient)
	host := ""
	interval := 100 * time.Millisecond
	if r.options.RevisionTargets != nil {
		host, err = configureReplicaClient(client, r.options.GatewayBaseURL)
		if err != nil {
			return err
		}
		defer client.CloseIdleConnections()
		// Avoid listing Service endpoints at the single-node HTTP polling rate.
		interval = 500 * time.Millisecond
	}
	probe := func(ctx context.Context, base string) error {
		return r.checkRevision(ctx, client, host, base, revision)
	}
	for {
		if r.options.RevisionTargets == nil {
			err = probe(ctx, r.options.GatewayBaseURL)
		} else {
			err = checkReplicaRevisions(ctx, r.options.RevisionTargets, probe)
		}
		if err == nil && ctx.Err() == nil {
			return nil
		}
		if !ctxwait.Sleep(ctx, interval) {
			if lifetime.Err() != nil {
				return lifetime.Err()
			}
			if err == nil {
				err = ctx.Err()
			}
			return fmt.Errorf("Gateway did not apply route revision %d: %w", revision, err)
		}
	}
}

// A direct Pod probe carries the Service Host and TLS identity. Use a private
// transport so Service credentials cannot be forwarded through an HTTP proxy.
func configureReplicaClient(client *http.Client, raw string) (string, error) {
	base, err := url.Parse(raw)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return "", fmt.Errorf("invalid Gateway Service origin")
	}
	rt := client.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	original, ok := rt.(*http.Transport)
	if !ok {
		return "", errors.New("Gateway Service replica probes require an HTTP transport")
	}
	transport := original.Clone()
	transport.Proxy = nil
	if base.Scheme == "https" {
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{}
		}
		if transport.TLSClientConfig.InsecureSkipVerify {
			return "", errors.New("Gateway Service replica probes require TLS certificate verification")
		}
		transport.TLSClientConfig.ServerName = base.Hostname()
	}
	client.Transport = transport
	return base.Host, nil
}

func checkReplicaRevisions(ctx context.Context, discover func(context.Context) (map[string]string, error), probe func(context.Context, string) error) error {
	before, err := discover(ctx)
	if err != nil {
		return err
	}
	if len(before) == 0 {
		return errors.New("Gateway Service has no ready replicas")
	}
	group, probeCtx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	for _, base := range before {
		if probeCtx.Err() != nil {
			break
		}
		group.Go(func() error { return probe(probeCtx, base) })
	}
	if err := group.Wait(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	after, err := discover(ctx)
	if err != nil {
		return err
	}
	if !maps.Equal(before, after) {
		return errors.New("Gateway Service ready replicas changed during acknowledgement")
	}
	return nil
}

func (r *Registry) checkRevision(ctx context.Context, client *http.Client, host, base string, revision int64) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, joinURL(base, "/internal/control-status"), nil)
	if err != nil {
		return err
	}
	if host != "" {
		request.Host = host
	}
	if token := r.controlCredential(); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Gateway %s control status returned HTTP %d", request.URL.Host, response.StatusCode)
	}
	var body struct {
		Revision int64 `json:"revision"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&body); err != nil {
		return fmt.Errorf("read control status from Gateway %s: %w", request.URL.Host, err)
	}
	if body.Revision < revision {
		return fmt.Errorf("Gateway %s is at revision %d, waiting for %d", request.URL.Host, body.Revision, revision)
	}
	return nil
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
