package adminapi

import (
	"net/http"
	"time"

	mcpchecks "github.com/mcp-platform/manager/internal/mcp/checks"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// apiServerReload answers POST /api/servers/:id/reload.
func (api *API) apiServerReload(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	id := r.PathValue("id")
	registry := api.plane.Registry()
	if registry == nil {
		api.apiSubsystemUnavailable(w, "Gateway registry")
		return
	}
	config := api.apiServerBaseConfig(ctx, id)
	if config == nil {
		apiError(w, http.StatusNotFound, "Unknown MCP server")
		return
	}
	// A fresh route revision forces Gateway capability discovery even when a
	// Git deployment keeps the same stable internal URL.
	if err := api.apiPublish(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	snapshot, err := registry.Reload(ctx, id, *config)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, mcpstate.RedactSnapshot(*snapshot))
}

// apiServerCheck answers GET and POST /api/servers/:id/check. POST probes the
// route when the Manager holds a live connection; a probe failure is reported
// inside the 200 report, exactly like the TypeScript.
func (api *API) apiServerCheck(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	id := r.PathValue("id")
	entry, ok := api.plane.GetServerRaw(id)
	if !ok {
		apiError(w, http.StatusNotFound, "Unknown MCP server")
		return
	}
	if r.Method == http.MethodGet || entry.Status != mcpstate.ServerConnected {
		apiWriteJSON(w, http.StatusOK, mcpchecks.ServiceCheckReport(*entry, nil))
		return
	}
	registry := api.plane.Registry()
	if registry == nil {
		apiWriteJSON(w, http.StatusOK, mcpchecks.ServiceCheckReport(*entry, nil))
		return
	}
	ctx := r.Context()
	started := time.Now()
	// The probe is Manager-owned inventory traffic, so it authenticates with the
	// control credential exactly like the TypeScript's long-lived
	// `entry.client`. Sending the caller's (often absent) Authorization instead
	// made every check fail against an authenticated Gateway.
	_, probeErr := registry.WithUserClient(ctx, id, registry.ControlAuthorization(), apiRequestID(r),
		func(client *mcpclient.Client) (any, error) {
			// The TypeScript probes `discover()` on a modern-era peer and
			// `ping()` otherwise; a current-protocol server is not required to
			// answer `ping`.
			if client.ProtocolEra() == mcpclient.EraModern {
				return nil, client.Discover(ctx)
			}
			return nil, client.Ping(ctx)
		})
	probe := &mcpchecks.ProbeResult{OK: probeErr == nil, LatencyMs: time.Since(started).Milliseconds()}
	if probeErr != nil {
		probe.Error = probeErr.Error()
	}
	apiWriteJSON(w, http.StatusOK, mcpchecks.ServiceCheckReport(*entry, probe))
}

// apiServerConformance answers the historical /conformance API with the latest
// platform-native Go check or a new read-only check run.
func (api *API) apiServerConformance(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	id := r.PathValue("id")
	entry, ok := api.plane.GetServerRaw(id)
	if !ok {
		apiError(w, http.StatusNotFound, "Unknown MCP server")
		return
	}
	runner := api.plane.Conformance()
	if runner == nil {
		api.apiSubsystemUnavailable(w, "Conformance runner")
		return
	}
	if r.Method == http.MethodGet {
		report := runner.Latest(id)
		if report == nil {
			apiWriteJSON(w, http.StatusOK, nil)
			return
		}
		apiWriteJSON(w, http.StatusOK, report)
		return
	}
	report := runner.Run(ctx, *entry, api.plane.Registry())
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "server.conformance", ServerID: id, Target: report.Status})
	apiWriteJSON(w, http.StatusOK, report)
}
