package docker

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"

	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/moby/moby/api/pkg/stdcopy"
	mobyclient "github.com/moby/moby/client"
)

// Logs returns the tail of the container output in the order sent by the Engine.
func (d *Driver) Logs(ctx context.Context, id string, options runtime.LogsOptions) (runtime.LogsResult, error) {
	lines := options.Lines
	if lines < 1 {
		lines = 300
	}
	stream, err := d.client.ContainerLogs(ctx, dockerContainerName(id), mobyclient.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: strconv.Itoa(lines), Since: options.Since,
	})
	if isDockerNotFound(err) {
		return runtime.LogsResult{Missing: true}, nil
	}
	if err != nil {
		return runtime.LogsResult{}, err
	}
	defer stream.Close()
	data, err := runtime.ReadLogOutput(stream)
	if err != nil {
		return runtime.LogsResult{}, err
	}
	output, err := mergedLogOutput(data)
	if err != nil {
		return runtime.LogsResult{}, err
	}
	return runtime.LogsResult{Lines: runtime.SplitLogLines(string(output))}, nil
}

// TTY containers return plain text. For a multiplexed response, validate each
// length against the bounded input before merging the frames in place. StdCopy
// accepts premature EOF as success and allocates from the declared frame size.
func mergedLogOutput(data []byte) ([]byte, error) {
	if len(data) == 0 || stdcopy.StdType(data[0]) > stdcopy.Systemerr {
		return data, nil
	}
	output := data[:0]
	for len(data) > 0 {
		if len(data) < 8 {
			return nil, io.ErrUnexpectedEOF
		}
		kind, length := stdcopy.StdType(data[0]), binary.BigEndian.Uint32(data[4:8])
		if data[1] != 0 || data[2] != 0 || data[3] != 0 || kind > stdcopy.Systemerr {
			return nil, fmt.Errorf("invalid Docker log frame header")
		}
		data = data[8:]
		if uint64(length) > uint64(len(data)) {
			return nil, io.ErrUnexpectedEOF
		}
		if kind == stdcopy.Systemerr {
			return nil, fmt.Errorf("Docker log stream: %s", data[:length])
		}
		output = append(output, data[:length]...)
		data = data[length:]
	}
	return output, nil
}
