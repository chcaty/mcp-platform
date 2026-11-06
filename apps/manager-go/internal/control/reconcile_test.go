package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/deploy"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func TestReconcileKeepsCatalogWhenSourceReadFails(t *testing.T) {
	for _, source := range []string{"repository", "deployment"} {
		t.Run(source, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "source.json")
			if err := os.WriteFile(path, []byte("broken JSON"), 0600); err != nil {
				t.Fatal(err)
			}
			catalog := servicecatalog.New(docstore.NewFile("", servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
			if err := catalog.Reconcile(t.Context(), []servicecatalog.Candidate{{ID: "existing"}}); err != nil {
				t.Fatal(err)
			}
			before := catalog.Get("existing")
			options := Options{ServiceCatalog: catalog}
			if source == "repository" {
				options.Catalog = sourcecatalog.New(sourcecatalog.Options{Root: t.TempDir(), Store: docstore.NewFile(path, sourcecatalog.DefaultDocument, sourcecatalog.NormalizeDocument)})
			} else {
				options.Deployments = deploy.New(deploy.Options{Store: docstore.NewFile(path, deploy.DefaultDocument, deploy.NormalizeDocument)})
			}
			plane := New(options)
			if err := plane.Reconcile(t.Context()); err == nil {
				t.Error("source read failure was acknowledged")
			}
			if got := catalog.Get("existing"); got == nil || got.UID != before.UID {
				t.Fatalf("previous catalog entry lost: %+v", got)
			}
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := plane.Reconcile(t.Context()); err != nil {
				t.Fatalf("reconcile after recovery: %v", err)
			}
			if got := catalog.Get("existing"); got != nil {
				t.Errorf("empty recovered source left stale entry: %+v", got)
			}
		})
	}
}

type retrySnapshotStore struct{ saves int }

func (*retrySnapshotStore) Load(context.Context) (*contracts.GatewaySnapshot, error) { return nil, nil }
func (s *retrySnapshotStore) Save(context.Context, *contracts.GatewaySnapshot) error {
	s.saves++
	if s.saves == 1 {
		return errors.New("snapshot temporarily unavailable")
	}
	return nil
}

func TestRefreshPodsRetriesUnpublishedTopology(t *testing.T) {
	d := testfixture.Deployment()
	d.Runtime = &contracts.McpRuntimeSpec{Port: 8000}
	store := docstore.NewFile("", deploy.DefaultDocument, deploy.NormalizeDocument)
	if _, err := store.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(t.Context(), func(document *deploy.Document) error { document.Deployments[d.ID] = d; return nil }); err != nil {
		t.Fatal(err)
	}
	driver := &publishingDriver{pods: []contracts.DeploymentPod{{PodID: "replacement", URL: d.InternalURL, Status: contracts.PodStatusReady}}}
	snapshots := &retrySnapshotStore{}
	gateway := gatewaypublish.NewPublisher(snapshots)
	plane := New(Options{Deployments: deploy.New(deploy.Options{Store: store, Driver: driver}), Gateway: gateway})
	if _, err := plane.RefreshPodsAndRepublish(t.Context()); err == nil {
		t.Fatal("expected failed first publication")
	}
	if changed, err := plane.RefreshPodsAndRepublish(t.Context()); err != nil || !changed || gateway.Current() == nil {
		t.Fatalf("unchanged pods did not retry publication: changed %v, error %v", changed, err)
	}
	if changed, err := plane.RefreshPodsAndRepublish(t.Context()); err != nil || changed || snapshots.saves != 2 {
		t.Fatalf("already published topology: changed %v, saves %d, error %v", changed, snapshots.saves, err)
	}
}
