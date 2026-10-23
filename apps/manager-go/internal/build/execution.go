package build

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
)

var validImageDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// TimestampTag returns a docker-safe timestamp prefix, e.g. 20250907-193312.
// The build job ID is appended to make each build's primary tag unique.
func TimestampTag(at time.Time) string {
	return fmt.Sprintf("%04d%02d%02d-%02d%02d%02d",
		at.Year(), int(at.Month()), at.Day(), at.Hour(), at.Minute(), at.Second())
}

// ImageTags returns the primary stamp tag plus the declared tags, de-duplicated
// and in that order. The git short commit and `latest` are intentionally NOT
// added, so the registry stays tidy.
func ImageTags(declared []string, stamp string) []string {
	seen := make(map[string]bool, len(declared)+1)
	tags := make([]string, 0, len(declared)+1)
	if stamp != "" {
		tags = append(tags, stamp)
		seen[stamp] = true
	}
	for _, tag := range declared {
		if seen[tag] {
			continue
		}
		seen[tag] = true
		tags = append(tags, tag)
	}
	return tags
}

// runBuild performs the clone→build→push sequence and returns the first error.
func (m *Manager) runBuild(ctx context.Context, job contracts.BuildJob, setPhase func(func(*contracts.BuildJob)) error) error {
	if m.catalog == nil {
		return fmt.Errorf("build: no catalog configured")
	}
	if m.executor == nil {
		return fmt.Errorf("build: no executor configured")
	}

	// Name the silent step. The catalog syncs the repository before the executor
	// logs anything, so without this line a job that is syncing (or waiting on a
	// slow first clone) is indistinguishable from one that never started.
	m.appendLog(job.ID, fmt.Sprintf("[build] syncing repository %s\n", job.RepoID))
	// The log line above used to be the only thing that happened: the entry was
	// read from the last scan, so a build could compile a stale commit — or fail
	// with "MCP not found" for a repository that had simply never been synced.
	var entry *contracts.CatalogMcp
	var err error
	if job.Ref != "" {
		entry, err = m.catalog.ResolveMcpAtRef(ctx, job.RepoID, job.McpID, job.Ref)
	} else {
		if err = m.catalog.Sync(ctx, []string{job.RepoID}); err == nil {
			entry, err = m.catalog.FindMcp(ctx, job.RepoID, job.McpID)
		}
	}
	if err != nil {
		return err
	}
	if entry == nil {
		return fmt.Errorf("MCP %q was not found in repository %q", job.McpID, job.RepoID)
	}
	if entry.Commit == "" {
		return fmt.Errorf("repository %q has no resolved commit to build", job.RepoID)
	}
	checks := []contracts.BuildCheck{
		{ID: "source", Status: "passed", Detail: "Git commit " + entry.Commit},
		{ID: "configuration", Status: "passed", Detail: fmt.Sprintf("%s; runtime port %d", fallback(entry.ManifestPath, "Dockerfile defaults"), entry.Runtime.Port)},
	}
	if directory := m.catalog.CheckoutDirectory(job.RepoID); directory != "" {
		m.appendLog(job.ID, fmt.Sprintf("[build] checkout %s\n", directory))
	}

	// The primary tag combines a human-readable timestamp and the unique job ID.
	// Only the mcp.yaml-declared tags ride along; the git short
	// commit and `latest` are intentionally not pushed.
	tags := ImageTags(entry.ImageTags, TimestampTag(time.Now())+"-"+job.ID)
	repository, err := m.catalog.Get(ctx, job.RepoID)
	if err != nil {
		return err
	}
	if repository == nil {
		return fmt.Errorf("repository %q was not found", job.RepoID)
	}
	if job.Ref == "" && repository.Checkout != nil && repository.Checkout.Error != "" {
		return fmt.Errorf("repository %q sync failed: %s", job.RepoID, repository.Checkout.Error)
	}
	defaultPipIndexURL := strings.TrimSpace(os.Getenv("PIP_INDEX_URL"))
	if defaultPipIndexURL == "" {
		defaultPipIndexURL = contracts.DefaultPipIndexURL
	}
	buildArgs := map[string]string{"PIP_INDEX_URL": defaultPipIndexURL}
	pipIndexSource := "default"
	for name, value := range entry.Build.BuildArgs {
		buildArgs[name] = value
		if name == "PIP_INDEX_URL" {
			pipIndexSource = "project"
		}
	}
	if job.PipIndexPreset != "" {
		url, ok := contracts.PipIndexPresetURL(job.PipIndexPreset)
		if !ok {
			return fmt.Errorf("unknown PyPI source %q", job.PipIndexPreset)
		}
		buildArgs["PIP_INDEX_URL"] = url
		pipIndexSource = "selection"
	}
	// An ssh-key repository pulls with a platform-managed key, so its stored
	// secretRef is ignored and must not be forwarded; the runtime executor
	// resolves the platform key itself. https-token still needs the stored ref.
	buildSecretRef := ""
	if repository.Spec.Auth != contracts.RepositoryAuthSSHKey {
		buildSecretRef = repository.Spec.SecretRef
	}

	primaryTag := ""
	if len(tags) > 0 {
		primaryTag = tags[0]
	}
	if err := setPhase(func(current *contracts.BuildJob) {
		current.Commit = entry.Commit
		current.SourceRevision = entry.SourceRevision
		current.ImageRepository = entry.ImageRepository
		current.Tag = primaryTag
		current.Manifest = entry
		current.Checks = checks
		current.PipIndexSource = pipIndexSource
		current.PipIndexURL = buildArgs["PIP_INDEX_URL"]
		current.Phase = contracts.BuildBuilding
	}); err != nil {
		return err
	}

	result, err := m.executor.Build(ctx, ExecutionInput{
		RepositoryID:     job.RepoID,
		RepositoryURL:    repository.Spec.URL,
		Commit:           entry.Commit,
		Authentication:   string(repository.Spec.Auth),
		Username:         repository.Spec.Username,
		SecretRef:        buildSecretRef,
		Subdirectory:     entry.Subdir,
		Context:          fallback(entry.Build.Context, "."),
		Dockerfile:       fallback(entry.Build.Dockerfile, "Dockerfile"),
		Builder:          m.builder,
		ImageRepository:  entry.ImageRepository,
		Tags:             tags,
		BuildArgs:        buildArgs,
		PushRetries:      m.pushRetries,
		PushRetryDelayMs: m.pushRetryDelayMs,
	}, func(text string) {
		m.appendLog(job.ID, text)
	})
	if err != nil {
		return err
	}

	for _, tag := range tags {
		m.appendLog(job.ID, fmt.Sprintf("[build] pushed %s:%s\n", entry.ImageRepository, tag))
	}
	if !validImageDigest.MatchString(result.Digest) {
		return fmt.Errorf("build pushed an image but returned no valid image digest; cannot deploy this version safely")
	}
	m.appendLog(job.ID, fmt.Sprintf("[build] digest %s\n", result.Digest))
	return setPhase(func(current *contracts.BuildJob) {
		current.Digest = result.Digest
		current.Checks = append(current.Checks, contracts.BuildCheck{ID: "image", Status: "passed", Detail: "Pushed image digest " + result.Digest})
		current.Phase = contracts.BuildDone
		current.FinishedAt = nowISO()
	})
}
