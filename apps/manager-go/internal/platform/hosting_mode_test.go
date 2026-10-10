package platform

import "testing"

func TestResolveHostingModeAutoDetects(t *testing.T) {
	// No explicit mode and no local sources: the legacy runtime-control flag
	// selects git mode.
	git, err := ResolveHostingMode("", false, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if git.Mode != HostingGit || git.DetectedBy != "auto" {
		t.Fatalf("expected auto git mode, got %+v", git)
	}
	if !git.Capabilities.Repositories || !git.Capabilities.Builds || !git.Capabilities.Deployments || !git.Capabilities.Pipelines {
		t.Fatalf("git mode must enable the git capability set: %+v", git.Capabilities)
	}
	if git.Capabilities.LocalSupervisor {
		t.Fatal("git mode must not enable the local supervisor")
	}

	local, err := ResolveHostingMode("", true, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if local.Mode != HostingLocal {
		t.Fatalf("local sources win auto detection, got %+v", local)
	}
}

func TestResolveHostingModeExplicitIsDeterministic(t *testing.T) {
	// An explicit mode must not become a half-initialized hybrid: the legacy
	// runtimeControlEnabled flag only participates in auto detection.
	mode, err := ResolveHostingMode("local", false, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mode.Mode != HostingLocal || mode.DetectedBy != "explicit" {
		t.Fatalf("expected explicit local mode, got %+v", mode)
	}
	if mode.RuntimeControlEnabled {
		t.Fatal("explicit local mode must not report runtime control as enabled")
	}
	if mode.Capabilities.Repositories {
		t.Fatal("explicit local mode must not enable repositories")
	}

	mode, err = ResolveHostingMode("git", true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mode.Mode != HostingGit || !mode.RuntimeControlEnabled {
		t.Fatalf("expected explicit git mode, got %+v", mode)
	}
	if mode.LocalSourcesEnabled {
		t.Fatal("explicit git mode must not report local sources as enabled")
	}
}

func TestResolveHostingModeRejectsUnknown(t *testing.T) {
	if _, err := ResolveHostingMode("docker", false, false); err == nil {
		t.Fatal("expected an unknown hosting mode to be rejected")
	}
}

// TestResolveHostingModeReportsTheLocalSupervisorItActuallyRuns pins the
// capability bits against the implementation.
//
// They are what the Console decides to render: `localSupervisor` and
// `sourceDiscovery` must be true exactly when the composition root wires the
// source host, and false in a git deployment (where the supervisor would have
// nothing to run).
func TestResolveHostingModeReportsTheLocalSupervisorItActuallyRuns(t *testing.T) {
	local, err := ResolveHostingMode("local", true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if local.Mode != HostingLocal || !local.LocalSourcesEnabled {
		t.Fatalf("mode = %+v, want local with sources enabled", local)
	}
	if !local.Capabilities.LocalSupervisor || !local.Capabilities.SourceDiscovery {
		t.Fatalf("capabilities = %+v, want the local supervisor and discovery", local.Capabilities)
	}
	// The git-only subsystems stay off in a local deployment.
	if local.Capabilities.Repositories || local.Capabilities.Builds || local.Capabilities.Deployments {
		t.Fatalf("local mode must not report the git capability set: %+v", local.Capabilities)
	}

	// Local mode without source discovery has nothing to supervise.
	explicit, err := ResolveHostingMode("local", false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if explicit.Capabilities.SourceDiscovery {
		t.Error("sourceDiscovery must be false when discovery is disabled")
	}

	git, err := ResolveHostingMode("git", true, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if git.Capabilities.LocalSupervisor || git.Capabilities.SourceDiscovery {
		t.Fatalf("a git deployment must not claim a local supervisor: %+v", git.Capabilities)
	}
}
