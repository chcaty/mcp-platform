// Package ports selects listening ports for Manager and local MCP processes.
package ports

import (
	"fmt"
	"log/slog"
	"net"
)

// Select keeps the requested port when possible; otherwise it asks
// the OS for a free port. Mirrors the removed apps/manager/src/available-port.ts.
func Select(requested int, label, host string) (int, error) {
	if requested < 0 || requested > 65535 {
		return 0, fmt.Errorf("%s port must be an integer between 0 and 65535", label)
	}
	if host == "" {
		host = "0.0.0.0"
	}
	if requested == 0 {
		selected, err := probePort(0, host)
		if err != nil {
			return 0, fmt.Errorf("unable to allocate a port for %s: %w", label, err)
		}
		return selected, nil
	}
	if _, err := probePort(requested, host); err == nil {
		return requested, nil
	}
	selected, err := probePort(0, host)
	if err != nil {
		return 0, fmt.Errorf("port %d is occupied and no fallback port could be allocated for %s: %w", requested, label, err)
	}
	slog.Warn("requested port is occupied; using an available port", "label", label, "requested", requested, "selected", selected)
	return selected, nil
}

func probePort(port int, host string) (int, error) {
	listener, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("unexpected listener address type")
	}
	return addr.Port, nil
}
