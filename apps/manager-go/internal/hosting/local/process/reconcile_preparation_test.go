package process

import (
	"context"
	"errors"
	"testing"
)

func TestReconcileIsolatesPreparationFailure(t *testing.T) {
	for _, existing := range []bool{true, false} {
		t.Run(map[bool]string{true: "keep existing child", false: "do not start new child"}[existing], func(t *testing.T) {
			provider := localTestSupervisor(t)
			alpha := Source{ServiceID: "alpha", Enabled: true, Spec: Spec{
				ServiceID: "alpha", Command: sleeper(), Directory: t.TempDir(), SourceRevision: "original",
				Env: map[string]string{"API_TOKEN": "resolved-secret"},
			}}
			beta := Source{ServiceID: "beta", Enabled: true, Spec: Spec{
				ServiceID: "beta", Command: sleeper(), Directory: t.TempDir(), SourceRevision: "unchanged",
			}}
			initial := []Source{beta}
			if existing {
				initial = append(initial, alpha)
			}
			if active, err := provider.Reconcile(context.Background(), initial); err != nil || len(active) != len(initial) {
				t.Fatalf("initial reconcile: active=%v err=%v", active, err)
			}
			oldAlpha, oldBeta := provider.process("alpha"), provider.process("beta")
			failure := errors.New("credential reference unavailable")
			alpha.PreparationError = failure
			alpha.Spec.SourceRevision = "changed"
			alpha.Spec.Env = map[string]string{"API_TOKEN": "manifest-fallback"}
			var ready []string
			active, err := provider.ReconcileWithProgress(context.Background(), []Source{alpha, beta}, func(source Source) {
				ready = append(ready, source.ServiceID)
			})
			if err != nil || len(active) != len(initial) {
				t.Fatalf("failed preparation must not block siblings: active=%v err=%v", active, err)
			}
			if !errors.Is(provider.ReconcileError("alpha"), failure) || provider.ReconcileError("beta") != nil {
				t.Fatal("preparation error was not recorded only for alpha")
			}
			if len(ready) != 1 || ready[0] != "beta" || provider.process("beta") != oldBeta || !oldBeta.alive() {
				t.Fatal("unrelated sibling did not remain ready")
			}
			if provider.process("alpha") != oldAlpha {
				t.Fatal("preparation failure started a child with the manifest fallback")
			}
			if existing {
				if !oldAlpha.alive() || active[0].Generation != oldAlpha.source().Generation ||
					active[0].Spec.SourceRevision != "original" || active[0].Spec.Env["API_TOKEN"] != "resolved-secret" {
					t.Fatal("existing child's environment, source revision or generation changed")
				}
			}
		})
	}
}
