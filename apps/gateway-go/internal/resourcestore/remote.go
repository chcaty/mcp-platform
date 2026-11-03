package resourcestore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/httpclient"
)

// Remote mirrors the mapping through the Manager, which
// needs no extra infrastructure: a deployment without a shared database still
// resolves dynamic URIs across replicas while the Manager is reachable.
type Remote struct {
	baseURL string
	token   string
	timeout time.Duration
	client  *http.Client
}

// NewRemote creates the Manager-backed mirror.
func NewRemote(address, token string, timeout time.Duration) *Remote {
	raw := strings.TrimRight(strings.TrimSpace(address), "/")
	if raw != "" && !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "http://" + raw
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	client := httpclient.NewSameOrigin()
	client.Timeout = timeout
	return &Remote{
		baseURL: raw,
		token:   strings.TrimSpace(token),
		timeout: timeout,
		client:  client,
	}
}

// Remember pushes one batch to the Manager.
func (s *Remote) Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error {
	if len(entries) == 0 {
		return nil
	}
	for _, entry := range entries {
		if entry.TargetID != "" {
			lookup, err := s.lookup(ctx, entry.Key)
			if err != nil {
				return err
			}
			if lookup.Owners == nil {
				return fmt.Errorf("Manager does not support runtime resource ownership")
			}
			break
		}
	}
	body, err := json.Marshal(contracts.LearnedResourcePush{Entries: entries})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/internal/learned-resources", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if s.token != "" {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("learned-resource push returned %d", response.StatusCode)
	}
	return nil
}

// Owners asks the Manager who owns a key.
func (s *Remote) Owners(ctx context.Context, key string) ([]string, error) {
	owners, err := s.Targets(ctx, key)
	return contracts.LearnedResourceServerIDs(owners), err
}

func (s *Remote) Targets(ctx context.Context, key string) ([]contracts.LearnedResourceOwner, error) {
	body, err := s.lookup(ctx, key)
	if err != nil {
		return nil, err
	}
	if body.Owners != nil {
		for _, owner := range body.Owners {
			if !contracts.IsLearnedResourceOwner(owner) {
				return nil, fmt.Errorf("invalid learned-resource owner")
			}
		}
		return contracts.MergeLearnedResourceOwners(body.Owners), nil
	}
	owners := make([]contracts.LearnedResourceOwner, 0, len(body.ServerIDs))
	for _, id := range body.ServerIDs {
		if id != "" {
			owners = append(owners, contracts.LearnedResourceOwner{ServerID: id})
		}
	}
	return owners, nil
}

func (s *Remote) lookup(ctx context.Context, key string) (*contracts.LearnedResourceLookup, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		s.baseURL+"/internal/learned-resources?key="+url.QueryEscape(key), nil)
	if err != nil {
		return nil, err
	}
	if s.token != "" {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		return nil, fmt.Errorf("learned-resource lookup returned %d", response.StatusCode)
	}
	var body contracts.LearnedResourceLookup
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return nil, err
	}
	return &body, nil
}

// Close is a no-op: the HTTP client holds no pooled resources to release.
func (s *Remote) Close() error { return nil }
