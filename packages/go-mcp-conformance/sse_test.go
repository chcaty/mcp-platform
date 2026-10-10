package mcpconformance

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSSEFraming(t *testing.T) {
	for _, test := range []struct {
		name, input, data string
		count             int
	}{
		{"multiline", "data: {\ndata:  \"id\": 1\ndata: }\n\n", "{\n \"id\": 1\n}", 1},
		{"BOM and CR", "\ufeffdata: value\r\r", "value", 1},
		{"CRLF", "data: value\r\n\r\n", "value", 1},
		{"whitespace", "data:  value  \n\n", " value  ", 1},
		{"unterminated", "data: ignored\n", "", 0},
		{"comments", ": keepalive\n\ndata: value\n\n", "value", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var events []sseEvent
			err := readSSE(t.Context(), strings.NewReader(test.input), func(event sseEvent) bool { events = append(events, event); return true })
			if err != nil || len(events) != test.count {
				t.Fatalf("events=%v err=%v", events, err)
			}
			if len(events) > 0 && events[0].Data != test.data {
				t.Errorf("data=%q, want %q", events[0].Data, test.data)
			}
		})
	}
}

func TestSSEControlFieldsAndLimits(t *testing.T) {
	var events []sseEvent
	err := readSSE(t.Context(), strings.NewReader("retry: -1\n\nretry: 100\n\nid: reset\ndata:\n\nid: bad\x00id\ndata: next\n\n"), func(event sseEvent) bool { events = append(events, event); return true })
	if err != nil || len(events) != 3 {
		t.Fatalf("events=%v err=%v", events, err)
	}
	if events[0].HasData || events[0].Retry == nil || *events[0].Retry != 100 {
		t.Fatal("retry-only block dispatched as a message", events[0])
	}
	if !events[1].HasData || events[1].ID == nil || *events[1].ID != "reset" || events[2].ID != nil {
		t.Fatal("invalid event ID handling", events)
	}
	if err := readSSE(t.Context(), strings.NewReader("data:"+strings.Repeat("x", maxWireMessageSize)+"\n\n"), func(sseEvent) bool { return true }); err == nil {
		t.Fatal("oversized event accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := readSSE(ctx, strings.NewReader("data: value\n\n"), func(sseEvent) bool { return true }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := readSSE(t.Context(), io.MultiReader(strings.NewReader("data: value\n"), brokenSSEReader{}), func(sseEvent) bool { return true }); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

type brokenSSEReader struct{}

func (brokenSSEReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestMatchingRPCRejectsMalformedResponses(t *testing.T) {
	for _, test := range []struct {
		name, body, contentType string
		valid                   bool
	}{
		{"JSON", `{"jsonrpc":"2.0","id":7,"result":{}}`, "application/json", true},
		{"multiline SSE", "data: {\ndata: \"jsonrpc\":\"2.0\",\"id\":7,\ndata: \"result\":{}\ndata: }\n\n", "text/event-stream; charset=utf-8", true},
		{"trailing JSON", `{"jsonrpc":"2.0","id":7,"result":{}} {}`, "application/json", false},
		{"wrong ID", `{"jsonrpc":"2.0","id":8,"result":{}}`, "application/json", false},
		{"request", `{"jsonrpc":"2.0","id":7,"method":"ping"}`, "application/json", false},
		{"both payloads", `{"jsonrpc":"2.0","id":7,"result":{},"error":{}}`, "application/json", false},
		{"null", `null`, "application/json", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := &http.Response{Header: http.Header{"Content-Type": {test.contentType}}, Body: io.NopCloser(strings.NewReader(test.body))}
			_, err := readMatchingRPC(t.Context(), response, 7)
			if (err == nil) != test.valid {
				t.Fatalf("valid=%v, error=%v", test.valid, err)
			}
		})
	}
}
