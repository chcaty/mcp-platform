package runtimecontrol

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type testBuilder struct {
	request map[string]any
}

func (b *testBuilder) Probe(context.Context) (map[string]any, error) {
	return map[string]any{"ready": true}, nil
}

func (b *testBuilder) Build(_ context.Context, request map[string]any, onLog func(string)) (map[string]any, error) {
	b.request = request
	onLog("built")
	return map[string]any{"image": "example:v1"}, nil
}

func TestBuildDispatchKeepsProtocolEnvelope(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(map[bool]string{false: "json", true: "ndjson"}[streaming], func(t *testing.T) {
			builder := &testBuilder{}
			server := New(Options{Token: "secret", Builder: builder})
			request := httptest.NewRequest(http.MethodPost, "/internal/runtime-control/build", strings.NewReader(`{"op":"build","source":"repo"}`))
			request.Header.Set("Authorization", "Bearer secret")
			if streaming {
				request.Header.Set("Accept", "application/x-ndjson")
			}
			response := httptest.NewRecorder()
			server.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			if builder.request["source"] != "repo" {
				t.Fatalf("build request = %#v", builder.request)
			}
			if _, exists := builder.request["op"]; exists {
				t.Fatalf("dispatch field leaked into build request: %#v", builder.request)
			}
			if streaming {
				if got := response.Header().Get("Content-Type"); got != "application/x-ndjson; charset=utf-8" {
					t.Fatalf("content type = %q", got)
				}
				lines := strings.Split(strings.TrimSpace(response.Body.String()), "\n")
				if len(lines) != 2 {
					t.Fatalf("frames = %q", lines)
				}
				var logFrame, resultFrame map[string]any
				if err := json.Unmarshal([]byte(lines[0]), &logFrame); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(lines[1]), &resultFrame); err != nil {
					t.Fatal(err)
				}
				if logFrame["type"] != "log" || logFrame["line"] != "built" || resultFrame["type"] != "result" {
					t.Fatalf("frames = %#v, %#v", logFrame, resultFrame)
				}
				return
			}
			var payload struct {
				Image string   `json:"image"`
				Logs  []string `json:"logs"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Image != "example:v1" || len(payload.Logs) != 1 || payload.Logs[0] != "built" {
				t.Fatalf("payload = %#v", payload)
			}
		})
	}
}

func TestMissingTokenRejectsRuntimeControl(t *testing.T) {
	server := New(Options{})
	request := httptest.NewRequest(http.MethodPost, "/internal/runtime-control/build", strings.NewReader(`{"op":"build"}`))
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}
