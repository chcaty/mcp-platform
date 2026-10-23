package localmcp

import (
	"context"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// The test binary serves as a real child that owns its assigned port.
func TestLocalHTTPChild(t *testing.T) {
	if os.Getenv("MCP_TEST_HTTP_CHILD") != "1" {
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
	if err != nil {
		t.Fatal(err)
	}
	if err := http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})); err != nil {
		t.Fatal(err)
	}
}

func TestLocalReconcileReusesOwnListenerAndRestartsChangedEnvironment(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, fixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "automatic port", true: "fixed port"}[fixed], func(t *testing.T) {
			provider := NewSupervisor(Options{Root: t.TempDir(), StartTimeout: 5 * time.Second})
			t.Cleanup(func() { _ = provider.StopAll(context.Background()) })
			port := 0
			if fixed {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				port = listener.Addr().(*net.TCPAddr).Port
				_ = listener.Close()
			}
			spec := Spec{ServiceID: "server", Command: []string{executable, "-test.run=^TestLocalHTTPChild$"},
				Directory: t.TempDir(), Port: port, MCPPath: "/mcp", Env: map[string]string{"MCP_TEST_HTTP_CHILD": "1", "MODE": "old"}}
			sources := []Source{{ServiceID: "server", Enabled: true, Spec: spec}}
			if _, err := provider.Reconcile(context.Background(), sources); err != nil {
				t.Fatal(err)
			}
			first := provider.process("server")
			if first == nil {
				t.Fatalf("child did not start: %v", provider.ReconcileError("server"))
			}
			if _, err := provider.Reconcile(context.Background(), sources); err != nil {
				t.Fatal(err)
			}
			if second := provider.process("server"); second != first {
				t.Fatal("identical reconcile replaced its healthy child")
			}
			sources[0].Spec.Env = map[string]string{"MCP_TEST_HTTP_CHILD": "1", "MODE": "new"}
			if _, err := provider.Reconcile(context.Background(), sources); err != nil {
				t.Fatal(err)
			}
			second := provider.process("server")
			if second == nil || second == first || first.alive() {
				t.Fatalf("environment change did not replace the child: %v", provider.ReconcileError("server"))
			}
			if second.port != first.port {
				t.Fatal("replacement did not retain the assigned port")
			}
		})
	}
}

func TestLocalReconcileReusesResolvedPortPlaceholder(t *testing.T) {
	provider := localTestSupervisor(t)
	sources := []Source{{ServiceID: "placeholder", Enabled: true, Spec: Spec{
		ServiceID: "placeholder", Directory: t.TempDir(), Command: []string{"/bin/sh", "-c", "sleep 300 # ${PORT}"},
	}}}
	_, _ = provider.Reconcile(context.Background(), sources)
	first := provider.process("placeholder")
	if first == nil {
		t.Fatal(provider.ReconcileError("placeholder"))
	}
	_, _ = provider.Reconcile(context.Background(), sources)
	if provider.process("placeholder") != first {
		t.Fatal("resolved port placeholder caused a restart")
	}
	sources[0].Spec.Command = []string{"/bin/sh", "-c", "sleep 299 # ${PORT}"}
	_, _ = provider.Reconcile(context.Background(), sources)
	if next := provider.process("placeholder"); next == nil || next == first {
		t.Fatal("changed command did not replace the child")
	}
}
