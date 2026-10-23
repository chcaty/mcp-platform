package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
)

// localLogCapacity is how many output lines one supervised process retains.
const localLogCapacity = 2000

// localStopGrace is how long a supervised process gets to exit on SIGTERM
// before its process group is killed. Mirrors stopProcessTree's 3s window.
const localStopGrace = 3 * time.Second

// localPollInterval is how often the start health gate retries its probe.
const localPollInterval = 500 * time.Millisecond

// LocalProcessOptions configures the local source-MCP supervisor.
type LocalProcessOptions struct {
	// Root is the directory for process state files.
	Root string
	// StartTimeout bounds how long a spawned process may take to answer its
	// health probe.
	StartTimeout time.Duration
}

// LocalProcessSpec describes one locally supervised source MCP.
type LocalProcessSpec struct {
	ServiceID string
	Command   []string
	Directory string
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
	McpPath    string
}

// LocalProcessSource is one desired local service.
//
// Reconcile takes the complete desired set, so an omitted service is stopped on
// purpose rather than left running.
type LocalProcessSource struct {
	ServiceID string
	Spec      LocalProcessSpec
	Enabled   bool
	// URL is the loopback endpoint the service published, set by Reconcile.
	URL string
}

// LocalProcessProvider supervises source MCPs as local child processes.
//
// Every child is started in its own process group, so a launcher that exits
// while a descendant keeps the port bound is still torn down as one unit, and
// its stdio is drained continuously so a full pipe buffer can never block it.
type LocalProcessProvider struct {
	root         string
	startTimeout time.Duration
	probe        func(ctx context.Context, url string, timeout time.Duration) bool

	mu        sync.Mutex
	processes map[string]*localProcess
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
	// platform.KeyedLock rather than a map of mutexes: that map never dropped an
	// entry (one mutex per service id ever seen, for the life of the process) and
	// it could not be cancelled while waiting, both of which KeyedLock handles
	// (reference counting plus context-aware acquisition).
	locks *platform.KeyedLock
}

// localProcess is one supervised child process.
type localProcess struct {
	spec        LocalProcessSpec
	command     string
	args        []string
	environment []string
	directory   string
	port        int
	pid         int
	healthPath  string
	mcpPath     string
	startedAt   time.Time
	logs        *lineBuffer
	done        chan struct{}

	stateMu sync.Mutex
	state   contracts.DeploymentState
}

// NewLocalProcessProvider creates a local process supervisor. A zero
// StartTimeout falls back to LOCAL_MCP_START_TIMEOUT_MS (default 120s).
func NewLocalProcessProvider(options LocalProcessOptions) *LocalProcessProvider {
	root := strings.TrimSpace(options.Root)
	if root == "" {
		root = filepath.Join(os.TempDir(), "mcp-local-processes")
	}
	timeout := options.StartTimeout
	if timeout <= 0 {
		timeout = platform.DurationFromEnv("LOCAL_MCP_START_TIMEOUT_MS", 120*time.Second)
	}
	return &LocalProcessProvider{
		root:            root,
		startTimeout:    timeout,
		probe:           platform.ProbeHTTP,
		processes:       make(map[string]*localProcess),
		reconcileErrors: make(map[string]error),
		desired:         make(map[string]bool),
		locks:           platform.NewKeyedLock(),
	}
}

// --- process registry ---

func (p *LocalProcessProvider) process(serviceID string) *localProcess {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.processes[serviceID]
}

func (p *LocalProcessProvider) setProcess(serviceID string, process *localProcess) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.processes[serviceID] = process
}

func (p *LocalProcessProvider) removeProcess(serviceID string) *localProcess {
	p.mu.Lock()
	defer p.mu.Unlock()
	process, ok := p.processes[serviceID]
	if !ok {
		return nil
	}
	delete(p.processes, serviceID)
	return process
}
