package runtime

import (
	"fmt"
	"io"
	"strings"

	"github.com/mcp-platform/contracts"
)

// MaxLogBytes bounds one container log response from either runtime.
const MaxLogBytes = 4 << 20

// ReadLogOutput rejects partial or oversized responses so callers cannot
// mistake an incomplete log for the requested tail.
func ReadLogOutput(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxLogBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxLogBytes {
		return nil, fmt.Errorf("container logs exceed %d bytes; request fewer lines", MaxLogBytes)
	}
	return data, nil
}

// internalURL joins a container base URL with the runtime's gateway path.
//
// A multi-endpoint manifest (runtime.endpoints with two or more entries)
// publishes the container base URL: the Gateway routes each declared endpoint
// itself, so appending one path would address only one of them. Everything else
// exposes base + GatewayPath(spec).
func InternalURL(base string, spec contracts.McpRuntimeSpec) string {
	if len(spec.Endpoints) > 1 {
		return base
	}
	return base + GatewayPath(spec)
}

// splitLogLines splits captured output into non-empty lines, tolerating CRLF.
func SplitLogLines(output string) []string {
	if output == "" {
		return nil
	}
	raw := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// logSink turns a nil OnLog callback into a no-op.
func LogSink(onLog func(string)) func(string) {
	if onLog == nil {
		return func(string) {}
	}
	return onLog
}
