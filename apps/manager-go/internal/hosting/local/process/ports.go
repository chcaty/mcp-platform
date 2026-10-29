package process

import (
	"fmt"

	"github.com/mcp-platform/manager/internal/foundation/ports"
)

// reserveStartPort serializes only port selection. Child startup and health
// checks run independently while the reservation prevents another start from
// selecting a port that its child has not bound yet.
func (p *Supervisor) reserveStartPort(serviceID string, requested int, existing *localProcess) (int, func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	port := 0
	if existing != nil && existing.alive() && existing.spec.Port == requested {
		// Reuse our own listener instead of probing it as an external conflict.
		port = existing.port
	} else {
		for attempt := 0; attempt < 16; attempt++ {
			candidate, err := ports.Select(requested, "local MCP "+serviceID, "127.0.0.1")
			if err != nil {
				return 0, nil, err
			}
			if !p.portInUse(candidate) {
				port = candidate
				break
			}
			requested = 0
		}
		if port == 0 {
			return 0, nil, fmt.Errorf("could not reserve a port for local MCP %s", serviceID)
		}
	}
	p.reservedPorts[port] = serviceID
	return port, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.reservedPorts, port)
	}, nil
}

// portInUse requires p.mu. A live child may still be starting its listener even
// after its startup reservation has been released.
func (p *Supervisor) portInUse(port int) bool {
	if _, reserved := p.reservedPorts[port]; reserved {
		return true
	}
	for _, child := range p.processes {
		if child.port == port && child.alive() {
			return true
		}
	}
	return false
}
