package buildkit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	"github.com/mcp-platform/manager/internal/runtime/dockerconfig"
	bkclient "github.com/moby/buildkit/client"
	"github.com/moby/buildkit/exporter/containerimage/exptypes"
	"github.com/moby/buildkit/session"
	"github.com/moby/buildkit/session/auth/authprovider"
	"github.com/tonistiigi/fsutil"
)

// Input describes one image build.
type Input struct {
	JobID      string
	ContextDir string
	Dockerfile string
	Image      string
	Tags       []string
	BuildArgs  map[string]string
	OnLog      func(line string)
}

// Result is the outcome of a build.
type Result struct {
	Digest string
}

// Status reports whether an image builder is usable, as one executor
// reads it. It is an internal type: the HTTP response uses
// build.BuildkitStatus, which carries the {builder, status, detail, error} shape
// the Console reads.
type Status struct {
	Available bool
	Builder   string
	// Detail is the human-readable builder line (endpoint + buildkit version).
	Detail string
	Error  string
}

// Executor executes container image builds.
type Executor interface {
	Build(ctx context.Context, input Input) (Result, error)
	Status(ctx context.Context) (Status, error)
}

// Options configures the BuildKit-backed executor.
type Options struct {
	// Builder is a display name for the builder (IMAGE_BUILDER, "mcp-builder").
	// It survives only as the label in the Console's status strip: with the
	// gateway protocol there is no named builder object to create or inspect.
	Builder string
	// Address is the buildkitd gateway endpoint (BUILDKIT_ADDRESS, e.g.
	// `tcp://buildkitd:1234`). Empty means "use the Docker daemon's own embedded
	// BuildKit", which is what `docker buildx` did with its default builder.
	Address string
}

// dockerfileFrontend is the built-in frontend buildkitd resolves a Dockerfile
// with. It ships inside the daemon, so nothing has to be pulled to use it.
const dockerfileFrontend = "dockerfile.v0"

// dockerfileLocalNameContext / dockerfileLocalNameDockerfile are the local mount
// names the frontend reads (frontend/dockerui: DefaultLocalNameContext /
// DefaultLocalNameDockerfile). They are part of its contract, not a choice.
const (
	dockerfileLocalNameContext    = "context"
	dockerfileLocalNameDockerfile = "dockerfile"
	// defaultDockerfileName is dockerui.DefaultDockerfileName.
	defaultDockerfileName = "Dockerfile"
)

// buildkitExecutor drives BuildKit over its gateway API.
//
// It replaces the `docker buildx build` invocation and the whole builder
// bootstrap that went with it. buildx's "remote driver" existed to translate
// CLI flags into a gateway session and to persist the builder definition under
// $HOME/.docker; speaking the protocol directly removes both, which is what let
// the image drop the docker CLI, the buildx plugin and the writable home
// directory they required.
type buildkitExecutor struct {
	builder string
	address string
}

// Interface assertion: the BuildKit executor implements the port.
var _ Executor = (*buildkitExecutor)(nil)

// New returns the BuildKit-backed executor.
func New(options Options) Executor {
	return &buildkitExecutor{
		builder: strings.TrimSpace(options.Builder),
		address: strings.TrimSpace(options.Address),
	}
}

// builderName is the label reported in the buildkit status object.
func (e *buildkitExecutor) builderName() string {
	if e.builder == "" {
		return "default"
	}
	return e.builder
}

// endpoint describes where builds go, for logs and error messages.
func (e *buildkitExecutor) endpoint() string {
	if e.address == "" {
		return "the Docker daemon's embedded BuildKit"
	}
	return e.address
}

// Build solves one Dockerfile build and pushes the result, streaming BuildKit's
// progress to OnLog and returning the pushed manifest digest.
func (e *buildkitExecutor) Build(ctx context.Context, input Input) (Result, error) {
	if strings.TrimSpace(input.Image) == "" && len(input.Tags) == 0 {
		return Result{}, errors.New("build image is required")
	}
	contextDir := strings.TrimSpace(input.ContextDir)
	if contextDir == "" {
		contextDir = "."
	}
	absoluteContext, err := filepath.Abs(contextDir)
	if err != nil {
		return Result{}, fmt.Errorf("resolving build context %q: %w", contextDir, err)
	}
	if info, err := os.Stat(absoluteContext); err != nil || !info.IsDir() {
		return Result{}, fmt.Errorf("build context %s is not a directory", absoluteContext)
	}
	dockerfile, err := dockerfileName(absoluteContext, input.Dockerfile)
	if err != nil {
		return Result{}, err
	}
	dockerfileRoot := absoluteContext
	if indexURL, enabled := input.BuildArgs["PIP_INDEX_URL"]; enabled {
		var cleanup func()
		dockerfileRoot, cleanup, err = preparePipDockerfile(absoluteContext, dockerfile, indexURL)
		if err != nil {
			return Result{}, err
		}
		defer cleanup()
	}

	client, err := e.connect(ctx)
	if err != nil {
		return Result{}, err
	}
	defer client.Close()
	// client.New never dials: it returns before buildkitd has been reached, so
	// this is where an unreachable daemon turns into an actionable error.
	if err := client.client.Wait(ctx); err != nil {
		return Result{}, fmt.Errorf("BuildKit at %s is not serving builds: %w", e.endpoint(), err)
	}

	solveOptions, err := solveOptions(input, absoluteContext, dockerfileRoot, dockerfile)
	if err != nil {
		return Result{}, err
	}

	log := logSink(input.OnLog)
	log("[build] buildkit solve " + strings.Join(buildTags(input.Image, input.Tags), " ") + " on " + e.endpoint() + "\n")

	pump := newBuildLogPump(input.OnLog)
	status := make(chan *bkclient.SolveStatus)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		// Solve closes the channel for us, including on the error path.
		for update := range status {
			pump.update(update)
		}
	}()

	response, err := client.client.Solve(ctx, nil, solveOptions, status)
	<-pumpDone
	pump.flush()

	output := pump.String()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, ctxErr
		}
		combined := output + "\n" + err.Error()
		if hint := buildFailureHint(combined); hint != "" {
			log(hint + "\n")
			return Result{}, fmt.Errorf("%s\n\n%s", lastRunes(strings.TrimSpace(err.Error()), 2000), hint)
		}
		detail := lastRunes(strings.TrimSpace(configvalue.FirstNonEmpty(
			pump.failureSummary(), strings.TrimSpace(err.Error()), output)), 2000)
		if isRetryableBuildFailure(combined) {
			return Result{}, fmt.Errorf("image was built but pushing to the registry failed: %s", detail)
		}
		return Result{}, errors.New(detail)
	}

	digest := response.ExporterResponse[exptypes.ExporterImageDigestKey]
	if digest == "" {
		// Defensive: the image exporter always sets the key, but a digest is
		// what the build record is pinned to, so fall back to scraping the
		// stream rather than recording an empty one.
		digest = parseDigest(output)
	}
	return Result{Digest: digest}, nil
}

// solveOptions renders one build request as a gateway solve.
//
// It is a separate function purely so the request can be asserted on without a
// buildkitd: every string in here is part of a contract with either the
// dockerfile frontend (`filename`, `build-arg:`) or the image exporter (`name`,
// `push`), and a typo in any of them fails only at build time, deep inside
// buildkitd, on a path that no unit test would otherwise reach.
func solveOptions(input Input, contextDir, dockerfileDir, dockerfile string) (bkclient.SolveOpt, error) {
	contextMount, err := fsutil.NewFS(contextDir)
	if err != nil {
		return bkclient.SolveOpt{}, fmt.Errorf("mounting build context %s: %w", contextDir, err)
	}
	dockerfileMount, err := fsutil.NewFS(dockerfileDir)
	if err != nil {
		return bkclient.SolveOpt{}, fmt.Errorf("mounting Dockerfile %s: %w", dockerfileDir, err)
	}
	frontendAttributes := map[string]string{"filename": dockerfile}
	for _, key := range sortedKeys(input.BuildArgs) {
		frontendAttributes["build-arg:"+key] = input.BuildArgs[key]
	}
	return bkclient.SolveOpt{
		Frontend:      dockerfileFrontend,
		FrontendAttrs: frontendAttributes,
		// The frontend reads source files from "context" and the rendered
		// Dockerfile from its own mount. The context-relative `filename` is
		// preserved in that mount, so the checkout stays unchanged.
		LocalMounts: map[string]fsutil.FS{
			dockerfileLocalNameContext:    contextMount,
			dockerfileLocalNameDockerfile: dockerfileMount,
		},
		Exports: []bkclient.ExportEntry{{
			Type: bkclient.ExporterImage,
			Attrs: map[string]string{
				// Name takes a comma-separated list; the exporter tags the image
				// with every entry.
				string(exptypes.OptKeyName): strings.Join(buildTags(input.Image, input.Tags), ","),
				string(exptypes.OptKeyPush): "true",
			},
		}},
		// Registry credentials for the push, from the same mounted
		// DOCKER_CONFIG/config.json the docker CLI used to read.
		Session: []session.Attachable{
			authprovider.NewDockerAuthProvider(authprovider.DockerAuthProviderConfig{
				AuthConfigProvider: authprovider.LoadAuthConfig(dockerconfig.Load()),
			}),
		},
	}, nil
}

// dockerfileName resolves the requested Dockerfile against the build context and
// returns the path the dockerfile frontend expects: relative to the mounted
// "dockerfile" root, which is the context directory itself.
//
// The frontend can only read inside its local mounts, so a Dockerfile outside
// the context is rejected here instead of failing deep inside buildkitd.
func dockerfileName(contextDir, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		requested = defaultDockerfileName
	}
	path := requested
	if !filepath.IsAbs(path) {
		path = filepath.Join(contextDir, path)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving dockerfile %q: %w", requested, err)
	}
	relative, err := filepath.Rel(contextDir, absolute)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("dockerfile %s is outside the build context %s", requested, contextDir)
	}
	resolvedContext, err := filepath.EvalSymlinks(contextDir)
	if err != nil {
		return "", fmt.Errorf("resolve build context: %w", err)
	}
	resolvedDockerfile, err := filepath.EvalSymlinks(absolute)
	if err == nil {
		actualRelative, relErr := filepath.Rel(resolvedContext, resolvedDockerfile)
		if relErr != nil || actualRelative == ".." || strings.HasPrefix(actualRelative, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("dockerfile %s resolves outside the build context %s", requested, contextDir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("resolve dockerfile %s: %w", requested, err)
	} else if info, linkErr := os.Lstat(absolute); linkErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("dockerfile %s is a broken link", requested)
	}
	return filepath.ToSlash(relative), nil
}

// buildTags expands the image repository and tags into full image references.
func buildTags(image string, tags []string) []string {
	image = strings.TrimSpace(image)
	if len(tags) == 0 {
		if image == "" {
			return nil
		}
		return []string{image}
	}
	references := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if image == "" {
			references = append(references, tag)
			continue
		}
		references = append(references, image+":"+tag)
	}
	return references
}

// tempFilePath is gone with buildx: the produced digest used to be scraped out
// of an `--iidfile`/`--metadata-file` that the CLI wrote, and now comes straight
// back in the solve response.
