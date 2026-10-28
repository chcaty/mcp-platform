package node

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/registry"
)

type routingGeneration struct {
	view    *Node
	refs    int // root publication and request references; guarded by root.mu
	retired bool
	closing bool
	done    chan struct{}
}

func (n *Node) root() *Node {
	if n.owner != nil {
		return n.owner
	}
	return n
}

func cloneDocument(doc *contracts.RoutesDocument) (*contracts.RoutesDocument, error) {
	if doc == nil {
		return nil, fmt.Errorf("route document is nil")
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var clone contracts.RoutesDocument
	if err = json.Unmarshal(raw, &clone); err != nil {
		return nil, err
	}
	return &clone, nil
}

// newGeneration never copies a used mutex. Only explicitly shared services and
// mutable load/admission state belong to the root; routing and policy are bound
// to this facade for the whole request, including task and release callbacks.
func (n *Node) newGeneration(reg *registry.Registry, doc *contracts.RoutesDocument, authenticator *identity.Authenticator) *routingGeneration {
	view := &Node{owner: n, cfg: n.cfg, reg: reg, document: doc, authenticator: authenticator,
		controlClient: n.controlClient, jwks: n.jwks, auditWriter: n.auditWriter, limiter: n.limiter,
		admissionCtrl: n.admissionCtrl, downloadProxy: n.downloadProxy, tasks: n.tasks, taskTokens: n.taskTokens,
		learned: n.learned, taskChanges: n.taskChanges, taskListenPolicyStop: make(chan struct{})}
	if doc != nil {
		view.policyIdentity = n.controlClient.IdentityForDocument(contracts.RoutesChecksum(doc))
	}
	view.gatewayHandler = view.buildGatewayHandler()
	return &routingGeneration{view: view, refs: 1, done: make(chan struct{})}
}

// pinGeneration runs before body parsing or authentication. Publication does not
// wait for old requests: their owned view remains usable until their last release.
func (n *Node) pinGeneration() (*Node, func()) {
	n = n.root()
	n.mu.Lock()
	if n.closing {
		n.mu.Unlock()
		return nil, func() {}
	}
	generation := n.published
	if generation == nil {
		// Bootstrap/test callers can use existing routes before a control snapshot.
		generation = n.newGeneration(n.reg.Fork(), n.document, n.authenticator)
		generation.retired = true
		n.generations[generation] = struct{}{}
	} else {
		generation.refs++
	}
	n.mu.Unlock()
	var once sync.Once
	return generation.view, func() {
		once.Do(func() {
			n.mu.Lock()
			generation.refs--
			if generation.retired && generation.refs == 0 {
				n.closeGenerationLocked(generation)
			}
			n.mu.Unlock()
		})
	}
}

func (n *Node) closeGenerationLocked(g *routingGeneration) {
	if g.closing {
		return
	}
	g.closing = true
	go func() {
		ctx, cancel := context.WithTimeout(n.retirementContext, 10*time.Second)
		defer cancel()
		g.view.reg.Discard(ctx)
		n.mu.Lock()
		delete(n.generations, g)
		close(g.done)
		n.mu.Unlock()
	}()
}

func (n *Node) publishGeneration(g *routingGeneration) error {
	n.mu.Lock()
	if n.closing {
		n.mu.Unlock()
		return fmt.Errorf("Gateway is shutting down")
	}
	displaced := n.reg.Install(g.view.reg)
	old := n.published
	n.published = g
	n.document = g.view.document
	n.policyIdentity = g.view.policyIdentity
	n.authenticator = g.view.authenticator
	n.gatewayHandler = g.view.gatewayHandler
	n.generations[g] = struct{}{}
	if old != nil {
		close(old.view.taskListenPolicyStop)
		old.retired = true
		old.refs--
		if old.refs == 0 {
			n.closeGenerationLocked(old)
		}
	}
	// Drop the root registry's displaced ownership asynchronously as well.
	retired := n.newGeneration(displaced, nil, nil)
	retired.retired = true
	retired.refs = 0
	n.generations[retired] = struct{}{}
	n.closeGenerationLocked(retired)
	n.mu.Unlock()
	return nil
}

func (n *Node) totalInFlight(serverID string) int {
	root := n.root()
	root.mu.RLock()
	registries := make([]*registry.Registry, 0, len(root.generations)+1)
	registries = append(registries, root.reg)
	for g := range root.generations {
		registries = append(registries, g.view.reg)
	}
	root.mu.RUnlock()
	return registry.TotalInFlight(registries, serverID)
}

func (n *Node) closeGenerations(ctx context.Context) error {
	n.mu.Lock()
	n.closing = true
	done := make([]<-chan struct{}, 0, len(n.generations))
	for g := range n.generations {
		if !g.retired {
			g.retired = true
			g.refs-- // release the publication's ownership exactly once
		}
		if g.refs == 0 {
			n.closeGenerationLocked(g)
		}
		done = append(done, g.done)
	}
	n.mu.Unlock()
	stopCancellation := context.AfterFunc(ctx, n.retirementCancel)
	defer stopCancellation()
	for _, retired := range done {
		select {
		case <-retired:
			continue
		default:
		}
		select {
		case <-retired:
		case <-ctx.Done():
			return fmt.Errorf("close routing generations: %w", ctx.Err())
		}
	}
	n.retirementCancel()
	return nil
}

// A canceled preparation still needs a short independent window to terminate
// sessions it alone created. Cleanup is bounded and cannot close shared sessions.
func (n *Node) discardCandidate(staged *registry.Registry) {
	cleanup, cancel := context.WithTimeout(context.Background(), maintenanceBudget)
	defer cancel()
	staged.Discard(cleanup)
}
