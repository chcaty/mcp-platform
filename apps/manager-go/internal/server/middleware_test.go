package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLogRequestsFlushCommitsResponseStatus(t *testing.T) {
	cases := []struct {
		name        string
		beforeFlush int
		afterFlush  int
		flushes     int
		wantStatus  int
	}{
		{name: "flush before body", flushes: 1, wantStatus: http.StatusOK},
		{name: "repeated flush before late status", afterFlush: http.StatusServiceUnavailable, flushes: 2, wantStatus: http.StatusOK},
		{name: "explicit status before flush", beforeFlush: http.StatusAccepted, flushes: 1, wantStatus: http.StatusAccepted},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var requestLog, serverLog bytes.Buffer
			server := &Server{logger: slog.New(slog.NewJSONHandler(&requestLog, nil))}
			const body = "event: snapshot\ndata: {}\n\n"
			handler := server.logRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if testCase.beforeFlush != 0 {
					w.WriteHeader(testCase.beforeFlush)
				}
				for range testCase.flushes {
					w.(http.Flusher).Flush()
				}
				if testCase.afterFlush != 0 {
					w.WriteHeader(testCase.afterFlush)
				}
				_, _ = io.WriteString(w, body)
			}))
			done := make(chan struct{})
			httpServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(done)
				handler.ServeHTTP(w, r)
			}))
			httpServer.Config.ErrorLog = log.New(&serverLog, "", 0)
			httpServer.Start()
			defer httpServer.Close()
			client := httpServer.Client()
			client.Timeout = 5 * time.Second
			response, err := client.Get(httpServer.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("request handler did not return")
			}
			if response.StatusCode != testCase.wantStatus || string(data) != body {
				t.Fatalf("response = %d %q, want %d %q", response.StatusCode, data, testCase.wantStatus, body)
			}
			var entry struct {
				Status int `json:"status"`
				Bytes  int `json:"bytes"`
			}
			if err := json.Unmarshal(requestLog.Bytes(), &entry); err != nil {
				t.Fatalf("decode request log: %v", err)
			}
			if entry.Status != testCase.wantStatus || entry.Bytes != len(body) {
				t.Errorf("request log = %+v, want status %d and %d bytes", entry, testCase.wantStatus, len(body))
			}
			if serverLog.Len() != 0 {
				t.Errorf("unexpected HTTP server log: %s", &serverLog)
			}
		})
	}
}
