// Package process supervises locally hosted MCP processes and stores their
// per-service environment overrides.
package process

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	"github.com/mcp-platform/manager/internal/foundation/httpx"
	"github.com/mcp-platform/manager/internal/foundation/keylock"
)

// localLogCapacity is how many output lines one supervised process retains.
const localLogCapacity = 2000

// localStopGrace is how long a supervised process gets to exit on SIGTERM
// before its process group is killed. Mirrors stopProcessTree's 3s window.
const localStopGrace = 3 * time.Second

// localPollInterval is how often the start health gate retries its probe.
const localPollInterval = 500 * time.Millisecond

const defaultHealthPath = "/health"

// Options configures the local source-MCP supervisor.
type Options struct {
	// Root is the directory for process state files.
	Root string
	// StartTimeout bounds how long a spawned process may take to answer its
	// health probe.
	StartTimeout time.Duration
}

// Spec describes one locally supervised source MCP.
type Spec struct {
	ServiceID string
	Command   []string
	Directory string
	// SourceRevision changes when watched source contents change. An empty
	// revision delegates code reloading to the service's own start command.
	SourceRevision string `json:"-"`
	// Env is the manifest environment (`runtime.env` overlaid with
	// `development.env`), applied after EnvFile.
	Env map[string]string
	// EnvFile is a dotenv file read before the manifest environment. A missing
	// file is not an error: a service that was never given one must still start.
	EnvFile string
	// InheritEnv names extra host variables to pass through, on top of the fixed
	// safe subset. The host environment is applied first, so a manifest value
	// always wins over an inherited one.
	InheritEnv []string
	Port       int
	HealthPath string
	MCPPath    string
}

// Source is one desired local service.
//
// Reconcile takes the complete desired set, so an omitted service is stopped on
// purpose rather than left running.
type Source struct {
	ServiceID string
	Spec      Spec
	Enabled   bool
	// Generation identifies the actual child, so a restart at the same endpoint
	// still triggers capability discovery. It is stable when a child is reused.
	Generation string `json:"-"`
	// PreparationError blocks this desired start while preserving an existing
	// child. Resolving credentials must never fall back to an incomplete spec.
	PreparationError error `json:"-"`
	// URL is the loopback endpoint the service published, set by Reconcile.
	URL string
}

// Supervisor manages source MCPs as local child processes.
//
// Every child is started in its own process group, so a launcher that exits
// while a descendant keeps the port bound is still torn down as one unit, and
// its stdio is drained continuously so a full pipe buffer can never block it.
type Supervisor struct {
	root         string
	startTimeout time.Duration
	probe        func(ctx context.Context, url string, timeout time.Duration) bool

	mu        sync.Mutex
	processes map[string]*localProcess
	// reservedPorts covers the gap between selecting a port and the child
	// binding it, including dependency preparation and health checks.
	reservedPorts map[int]string
	// reconcileErrors records the last failure per service id, so the Console can
	// show which service failed without an operator reading the Manager log.
	reconcileErrors map[string]error
	// desired is the set the supervisor was last asked to run, and closing stops
	// new work. Together they let a start that was overtaken by a shutdown or by
	// a newer reconcile abandon its child instead of leaving an orphan holding a
	// port that nothing will ever stop.
	desired map[string]bool
	closing bool

	// locks serialises lifecycle work per service id. It is the shared
	// keylock.Lock rather than a map of mutexes: that map never dropped an
	// entry (one mutex per service id ever seen, for the life of the process) and
	// it could not be cancelled while waiting, both of which KeyedLock handles
	// (reference counting plus context-aware acquisition).
	locks *keylock.Lock
}

// localProcess is one supervised child process.
type localProcess struct {
	owner       string
	spec        Spec
	command     string
	args        []string
	environment []string
	directory   string
	port        int
	pid         int
	handle      *os.Process
	healthPath  string
	mcpPath     string
	startedAt   time.Time
	logs        *lineBuffer
	done        chan struct{}

	stateMu sync.Mutex
	state   contracts.DeploymentState
}

// NewSupervisor creates a local process supervisor. A zero
// StartTimeout falls back to LOCAL_MCP_START_TIMEOUT_MS (default 120s).
func NewSupervisor(options Options) *Supervisor {
	root := strings.TrimSpace(options.Root)
	if root == "" {
		root = filepath.Join(os.TempDir(), "mcp-local-processes")
	}
	timeout := options.StartTimeout
	if timeout <= 0 {
		timeout = configvalue.DurationFromEnv("LOCAL_MCP_START_TIMEOUT_MS", 120*time.Second)
	}
	return &Supervisor{
		root:            root,
		startTimeout:    timeout,
		probe:           httpx.Probe,
		processes:       make(map[string]*localProcess),
		reservedPorts:   make(map[int]string),
		reconcileErrors: make(map[string]error),
		desired:         make(map[string]bool),
		locks:           keylock.New(),
	}
}

// --- process registry ---

func (p *Supervisor) process(serviceID string) *localProcess {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.processes[serviceID]
}

func (p *Supervisor) setProcess(serviceID string, process *localProcess) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.processes[serviceID] = process
}

func (p *Supervisor) removeProcess(serviceID string) *localProcess {
	p.mu.Lock()
	defer p.mu.Unlock()
	process, ok := p.processes[serviceID]
	if !ok {
		return nil
	}
	delete(p.processes, serviceID)
	return process
}
