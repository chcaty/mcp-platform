package buildkit

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	control "github.com/moby/buildkit/api/services/control"
	"github.com/moby/buildkit/exporter/containerimage/exptypes"
	"google.golang.org/grpc"
)

type imageExporter struct {
	control.UnimplementedControlServer
	response map[string]string
	err      error
}

func (e imageExporter) Solve(context.Context, *control.SolveRequest) (*control.SolveResponse, error) {
	return &control.SolveResponse{ExporterResponse: e.response}, e.err
}

func (e imageExporter) Status(_ *control.StatusRequest, stream grpc.ServerStreamingServer[control.StatusResponse]) error {
	return stream.Send(&control.StatusResponse{Logs: []*control.VertexLog{{
		Msg: []byte("RUN produced sha256:" + strings.Repeat("a", 64) + " EOF\n"),
	}}})
}

func (e imageExporter) Session(stream grpc.BidiStreamingServer[control.BytesMessage, control.BytesMessage]) error {
	for {
		if _, err := stream.Recv(); err != nil {
			return nil
		}
	}
}

func newExporterClient(t *testing.T, e imageExporter) Executor {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	control.RegisterControlServer(server, e)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	return New(Options{Address: "tcp://" + listener.Addr().String()})
}

func TestBuildTrustsOnlyTheExportedDigest(t *testing.T) {
	want := "sha256:" + strings.Repeat("b", 64)
	for _, tc := range []struct {
		name, digest string
		ok           bool
	}{
		{"exported digest", want, true},
		{"missing despite digest in build output", "", false},
		{"invalid exporter response", "sha256:bad", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := newExporterClient(t, imageExporter{response: map[string]string{exptypes.ExporterImageDigestKey: tc.digest}})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var log strings.Builder
			result, err := executor.Build(ctx, Input{
				ContextDir: t.TempDir(), Image: "registry.test/demo:1", OnLog: func(s string) { log.WriteString(s) },
			})
			if !strings.Contains(log.String(), "RUN produced sha256:") {
				t.Fatalf("did not exercise build output: %s, err=%v", log.String(), err)
			}
			if tc.ok && (err != nil || result.Digest != tc.digest) {
				t.Fatalf("Build returned %q, %v; want %q", result.Digest, err, tc.digest)
			}
			if !tc.ok && (err == nil || result.Digest != "" || !strings.Contains(err.Error(), "digest")) {
				t.Fatalf("Build accepted invalid exporter metadata: digest=%q, err=%v", result.Digest, err)
			}
		})
	}
}

func TestBuildReportsSolveFailureRatherThanInferringPushFromOutput(t *testing.T) {
	executor := newExporterClient(t, imageExporter{err: errors.New("Dockerfile command exited with code 1")})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := executor.Build(ctx, Input{ContextDir: t.TempDir(), Image: "registry.test/demo:1"})
	if err == nil || !strings.Contains(err.Error(), "exited with code 1") || strings.Contains(err.Error(), "pushing to the registry failed") {
		t.Fatalf("unexpected solve failure: %v", err)
	}
}
