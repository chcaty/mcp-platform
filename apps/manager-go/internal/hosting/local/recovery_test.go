package local

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestInvalidManifestKeepsChildWhileSiblingUpdatesAndRepairApplies(t *testing.T) {
	h := newRecoveryHarness(t)
	h.writeService(t, "alpha", "alpha", "first")
	h.writeService(t, "beta", "beta", "first")
	h.reconcile(t)
	alpha, beta := h.route(t, "alpha"), h.route(t, "beta")
	alphaPID := runningPID(t, alpha.URL)
	h.breakManifest(t, "alpha")
	testfiles.Write(t, h.root, "beta/main.go", "package beta // updated\n")
	h.reconcile(t)
	if got := h.route(t, "alpha"); got.URL != alpha.URL || got.CapabilityRevision != alpha.CapabilityRevision || runningPID(t, got.URL) != alphaPID {
		t.Fatal("invalid manifest replaced or stopped the existing child")
	}
	if h.host.ServiceError("alpha") == nil {
		t.Fatal("invalid manifest did not report its preparation error")
	}
	updatedBeta := h.route(t, "beta")
	if updatedBeta.CapabilityRevision == beta.CapabilityRevision || h.host.ServiceError("beta") != nil {
		t.Fatal("invalid alpha prevented beta from applying its update")
	}
	h.reconcile(t)
	if h.route(t, "alpha").CapabilityRevision != alpha.CapabilityRevision || h.registry.reloads["alpha"] != 1 {
		t.Fatal("retry churned the preserved child or its registry entry")
	}
	h.writeService(t, "alpha", "alpha", "repaired")
	h.reconcile(t)
	repaired := h.route(t, "alpha")
	if repaired.CapabilityRevision == alpha.CapabilityRevision || runningPID(t, repaired.URL) == alphaPID || h.host.ServiceError("alpha") != nil {
		t.Fatal("repair did not apply the new child and clear its error")
	}
	if h.route(t, "beta").CapabilityRevision != updatedBeta.CapabilityRevision {
		t.Fatal("repairing alpha churned beta")
	}
	h.reconcile(t)
	if h.route(t, "alpha").CapabilityRevision != repaired.CapabilityRevision || h.registry.reloads["alpha"] != 2 {
		t.Fatal("the repaired service was applied more than once")
	}
}

func TestExplicitSourceRemovalStopsOnlyThatChild(t *testing.T) {
	for _, removal := range []string{"manifest", "directory", "development"} {
		t.Run(removal, func(t *testing.T) {
			h := newRecoveryHarness(t)
			h.writeService(t, "alpha", "alpha", "first")
			h.writeService(t, "beta", "beta", "first")
			h.reconcile(t)
			alpha := h.route(t, "alpha")
			beta := h.route(t, "beta")
			// A previous parse failure must not make the old service permanent.
			h.breakManifest(t, "alpha")
			h.reconcile(t)
			switch removal {
			case "manifest":
				h.removeManifest(t, "alpha")
			case "directory":
				if err := os.RemoveAll(filepath.Join(h.root, "alpha")); err != nil {
					t.Fatal(err)
				}
			case "development":
				testfiles.Write(t, h.root, "alpha/mcp.yaml", "id: alpha\n")
			}
			h.reconcile(t)
			if _, ok := h.host.Sources()["alpha"]; ok {
				t.Fatal("explicitly removed source remained discovered")
			}
			if _, ok := h.host.Configs()["alpha"]; ok {
				t.Fatal("explicitly removed source retained its endpoint")
			}
			if _, ok := h.host.Routes()["alpha"]; ok {
				t.Fatal("explicitly removed source retained its route")
			}
			state, err := h.provider.Status(t.Context(), "alpha")
			if err != nil || state != contracts.DeploymentStopped {
				t.Fatalf("removed child state = %s, %v", state, err)
			}
			if response, err := (&http.Client{Timeout: time.Second}).Get(alpha.URL); err == nil {
				_ = response.Body.Close()
				t.Fatal("removed child is still serving its old endpoint")
			}
			if h.route(t, "beta").CapabilityRevision != beta.CapabilityRevision {
				t.Fatal("removing alpha restarted beta")
			}
		})
	}
}

func TestConflictingDirectoryCannotTakeOverFailedSource(t *testing.T) {
	h := newRecoveryHarness(t)
	h.writeService(t, "original", "alpha", "original")
	h.reconcile(t)
	previous := h.route(t, "alpha")
	pid := runningPID(t, previous.URL)
	h.breakManifest(t, "original")
	h.writeService(t, "replacement", "alpha", "replacement")
	h.reconcile(t)
	if got := h.route(t, "alpha"); got.CapabilityRevision != previous.CapabilityRevision || runningPID(t, got.URL) != pid {
		t.Fatal("new directory took ownership while the old directory had a broken manifest")
	}
	if h.host.Sources()["alpha"].Directory != filepath.Join(h.root, "original") || h.host.ServiceError("alpha") == nil {
		t.Fatal("conflicting directory hid the source ownership error")
	}
	// A deliberate removal of the original makes the replacement unambiguous.
	h.removeManifest(t, "original")
	h.reconcile(t)
	if h.route(t, "alpha").CapabilityRevision == previous.CapabilityRevision || h.host.ServiceError("alpha") != nil {
		t.Fatal("explicit removal did not release ownership to the valid replacement")
	}
}

func TestDuplicateManifestCannotTakeOverExistingChild(t *testing.T) {
	h := newRecoveryHarness(t)
	h.writeService(t, "z-original", "alpha", "original")
	h.reconcile(t)
	previous := h.route(t, "alpha")
	pid := runningPID(t, previous.URL)
	// Sorting the duplicate before the owner must not decide source ownership.
	h.writeService(t, "a-replacement", "alpha", "replacement")
	h.reconcile(t)
	if got := h.route(t, "alpha"); got.CapabilityRevision != previous.CapabilityRevision || runningPID(t, got.URL) != pid || h.host.ServiceError("alpha") == nil {
		t.Fatal("a valid duplicate took over the running child or hid the conflict")
	}
	h.removeManifest(t, "a-replacement")
	h.reconcile(t)
	if h.route(t, "alpha").CapabilityRevision != previous.CapabilityRevision || h.host.ServiceError("alpha") != nil {
		t.Fatal("removing the duplicate churned the original child or kept its error")
	}
}

func TestConflictingRenamePreservesBothExistingChildren(t *testing.T) {
	h := newRecoveryHarness(t)
	h.writeService(t, "a-owner", "alpha", "original")
	h.writeService(t, "b-owner", "beta", "original")
	h.reconcile(t)
	alpha, beta := h.route(t, "alpha"), h.route(t, "beta")
	alphaPID, betaPID := runningPID(t, alpha.URL), runningPID(t, beta.URL)
	h.breakManifest(t, "a-owner")
	h.writeService(t, "b-owner", "alpha", "conflicting-rename")
	h.reconcile(t)
	for _, previous := range []struct {
		id    string
		pid   int
		route contracts.RouteServerEntry
	}{{"alpha", alphaPID, alpha}, {"beta", betaPID, beta}} {
		got := h.route(t, previous.id)
		if got.CapabilityRevision != previous.route.CapabilityRevision || runningPID(t, got.URL) != previous.pid || h.host.ServiceError(previous.id) == nil {
			t.Fatalf("conflicting rename stopped or replaced %s, or hid its error", previous.id)
		}
	}
	// Resolve the rename while the other manifest is still broken: beta must
	// recover independently, without disturbing alpha's preserved child.
	h.writeService(t, "b-owner", "beta", "repaired-beta")
	h.reconcile(t)
	if h.route(t, "beta").CapabilityRevision == beta.CapabilityRevision || h.host.ServiceError("beta") != nil || h.route(t, "alpha").CapabilityRevision != alpha.CapabilityRevision {
		t.Fatal("fixing beta did not recover only beta")
	}
	h.writeService(t, "a-owner", "alpha", "repaired-alpha")
	h.reconcile(t)
	if h.route(t, "alpha").CapabilityRevision == alpha.CapabilityRevision || h.host.ServiceError("alpha") != nil {
		t.Fatal("alpha did not recover after its manifest was repaired")
	}
}

func TestInvalidAncestorManifestPreservesHiddenChild(t *testing.T) {
	h := newRecoveryHarness(t)
	h.writeService(t, "group/alpha", "alpha", "first")
	h.reconcile(t)
	previous := h.route(t, "alpha")
	pid := runningPID(t, previous.URL)
	h.breakManifest(t, "group")
	h.reconcile(t)
	if got := h.route(t, "alpha"); got.CapabilityRevision != previous.CapabilityRevision || runningPID(t, got.URL) != pid || h.host.ServiceError("alpha") == nil {
		t.Fatal("invalid ancestor stopped its hidden child or failed to expose the error")
	}
	h.removeManifest(t, "group")
	h.reconcile(t)
	if h.route(t, "alpha").CapabilityRevision != previous.CapabilityRevision || h.host.ServiceError("alpha") != nil {
		t.Fatal("removing the invalid ancestor churned the unchanged child or kept its error")
	}
}
