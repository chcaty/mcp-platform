package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"slices"
	"testing"

	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/moby/moby/api/pkg/stdcopy"
	mobyclient "github.com/moby/moby/client"
)

func TestContainerLogFrames(t *testing.T) {
	frame := func(kind stdcopy.StdType, line string) []byte {
		header := make([]byte, 8)
		header[0] = byte(kind)
		binary.BigEndian.PutUint32(header[4:], uint32(len(line)))
		return append(header, line...)
	}
	ordered := bytes.Join([][]byte{frame(stdcopy.Stdout, "one\n"), frame(stdcopy.Stderr, "two\n"), frame(stdcopy.Stdout, "three\n")}, nil)
	for _, tc := range []struct {
		name    string
		wire    []byte
		want    []string
		wantErr bool
	}{
		{"interleaved streams", ordered, []string{"one", "two", "three"}, false},
		{"short legacy TTY", []byte("hi\n"), []string{"hi"}, false},
		{"daemon failure", frame(stdcopy.Systemerr, "log driver failed"), nil, true},
		{"truncated frame", frame(stdcopy.Stdout, "line")[:10], nil, true},
		{"incomplete last header", append(frame(stdcopy.Stdout, "line"), 1, 0, 0), nil, true},
		{"oversized response", bytes.Repeat([]byte("x"), (4<<20)+1), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &fakeDocker{containerLogs: func(context.Context, string, mobyclient.ContainerLogsOptions) (mobyclient.ContainerLogsResult, error) {
				return io.NopCloser(bytes.NewReader(tc.wire)), nil
			}}
			got, err := (&Driver{client: engine}).Logs(t.Context(), "instance", runtime.LogsOptions{})
			if (err != nil) != tc.wantErr || !tc.wantErr && !slices.Equal(got.Lines, tc.want) {
				t.Fatalf("line count = %d, error = %v, want %v, error %t", len(got.Lines), err, tc.want, tc.wantErr)
			}
		})
	}
}
