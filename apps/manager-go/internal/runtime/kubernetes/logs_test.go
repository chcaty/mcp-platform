package kubernetes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mcp-platform/manager/internal/runtime"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestPodLogStreamFailures(t *testing.T) {
	for _, tc := range []struct {
		status  int
		missing bool
	}{
		{http.StatusNotFound, true},
		{http.StatusForbidden, false},
		{http.StatusInternalServerError, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/namespaces/test/pods":
					fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":"worker"}}]}`)
				case "/api/v1/namespaces/test/pods/worker/log":
					w.WriteHeader(tc.status)
					fmt.Fprintf(w, `{"apiVersion":"v1","kind":"Status","status":"Failure","code":%d,"message":"log stream failed"}`, tc.status)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(server.Close)
			client, err := clientset.NewForConfig(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			got, err := (&Driver{namespace: "test", client: client}).Logs(t.Context(), "worker", runtime.LogsOptions{})
			if got.Missing != tc.missing || (err != nil) == tc.missing {
				t.Errorf("missing = %v, err = %v, want missing %v", got.Missing, err, tc.missing)
			}
		})
	}
}
