package mcpconformance

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

const maxWireMessageSize = 4 << 20

type sseEvent struct {
	Data    string
	HasData bool
	ID      *string
	Retry   *int
}

func readMatchingRPC(ctx context.Context, response *http.Response, id int) (map[string]any, error) {
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	var message map[string]any
	if contentType == "text/event-stream" {
		err := readSSE(ctx, response.Body, func(event sseEvent) bool {
			if !event.HasData {
				return true
			}
			var candidate map[string]any
			if json.Unmarshal([]byte(event.Data), &candidate) == nil && candidate["id"] == float64(id) {
				message = candidate
				return false
			}
			return true
		})
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		message, err = readJSONMessage(response.Body)
		if err != nil {
			return nil, err
		}
	}
	if message == nil || message["id"] != float64(id) {
		return nil, fmt.Errorf("response contained no matching JSON-RPC id %d", id)
	}
	if message["jsonrpc"] != "2.0" {
		return nil, fmt.Errorf("response jsonrpc must be 2.0")
	}
	_, hasResult := message["result"]
	_, hasError := message["error"]
	_, hasMethod := message["method"]
	if hasResult == hasError || hasMethod {
		return nil, fmt.Errorf("JSON-RPC response must contain exactly one result or error and no method")
	}
	return message, nil
}

func readJSONMessage(reader io.Reader) (map[string]any, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxWireMessageSize+1))
	if err != nil {
		return nil, fmt.Errorf("read JSON-RPC message: %w", err)
	}
	if len(data) > maxWireMessageSize {
		return nil, fmt.Errorf("JSON-RPC message exceeds %d bytes", maxWireMessageSize)
	}
	var message map[string]any
	if err := json.Unmarshal(data, &message); err != nil {
		return nil, fmt.Errorf("decode JSON-RPC message: %w", err)
	}
	if message == nil {
		return nil, fmt.Errorf("JSON-RPC message must be an object")
	}
	return message, nil
}

// readSSE implements the eventsource framing used by the official parser:
// data lines join with LF, one optional space follows ':', a blank line
// dispatches, and EOF discards an incomplete event. Control-only blocks are
// surfaced to the observer but are not message events (HasData is false).
// HTTP request contexts interrupt a blocked body read.
func readSSE(ctx context.Context, reader io.Reader, consume func(sseEvent) bool) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), maxWireMessageSize+1)
	scanner.Split(splitSSELines)
	first := true
	event := sseEvent{}
	var data strings.Builder
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Text()
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		if line == "" {
			if event.HasData {
				event.Data = strings.TrimSuffix(data.String(), "\n")
			}
			if (event.HasData || event.ID != nil || event.Retry != nil) && !consume(event) {
				return nil
			}
			event = sseEvent{}
			data.Reset()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "data":
			if data.Len()+len(value)+1 > maxWireMessageSize {
				return fmt.Errorf("SSE event exceeds %d bytes", maxWireMessageSize)
			}
			data.WriteString(value)
			data.WriteByte('\n')
			event.HasData = true
		case "id":
			if !strings.ContainsRune(value, '\x00') {
				event.ID = &value
			}
		case "retry":
			if !decimalDigits(value) {
				continue
			}
			if retry, err := strconv.Atoi(value); err == nil {
				event.Retry = &retry
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read SSE: %w", err)
	}
	return ctx.Err()
}

func decimalDigits(value string) bool {
	if value == "" {
		return false
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

func splitSSELines(data []byte, atEOF bool) (int, []byte, error) {
	for i, char := range data {
		if char == '\n' {
			return i + 1, data[:i], nil
		}
		if char == '\r' {
			if i+1 == len(data) && !atEOF {
				return 0, nil, nil
			}
			advance := i + 1
			if i+1 < len(data) && data[i+1] == '\n' {
				advance++
			}
			return advance, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), bytes.TrimSuffix(data, []byte{'\r'}), nil
	}
	return 0, nil, nil
}
