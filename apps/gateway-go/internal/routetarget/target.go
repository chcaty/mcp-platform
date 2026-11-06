// Package routetarget identifies a downstream runtime across Gateway replicas.
package routetarget

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/mcp-platform/contracts"
)

// Replica identifies a pod within its published MCP service.
type Replica struct {
	ServerID string
	PodID    string
}

// ID binds generated resources and tasks to the runtime that produced them.
// Pinned replicas keep their identity across changes to the parent route.
func ID(entry contracts.RouteServerEntry, podID, revision string) string {
	endpoint := strings.TrimSpace(entry.URL)
	if podID != "" {
		endpoint, revision = "", ""
		for _, pod := range entry.Pods {
			if pod.PodID == podID {
				endpoint = strings.TrimSpace(pod.URL)
				break
			}
		}
	}
	if endpoint == "" {
		return ""
	}
	transport := strings.ToLower(strings.TrimSpace(entry.Transport))
	if transport == "" {
		transport = "http"
	}
	data, _ := json.Marshal(struct {
		URL, Transport, PodID, Revision string
		Headers                         map[string]string
		Authentication                  *contracts.DownstreamAuthentication
	}{endpoint, transport, podID, revision, entry.Headers, entry.Authentication})
	digest := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}
