package adminapi

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRepositoryEventsHandshake(t *testing.T) {
	f := newAPIFixture(t, false)
	server := httptest.NewServer(f.api.Handler())
	defer server.Close()
	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(server.URL + "/api/events/repositories?repoId=repo-1")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status=%d content-type=%s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	if response.Header.Get("X-Accel-Buffering") != "no" || !strings.Contains(response.Header.Get("Cache-Control"), "private") {
		t.Fatal("stream can be buffered or shared")
	}
	scanner := bufio.NewScanner(response.Body)
	var kind, id, data string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			break
		}
		if strings.HasPrefix(line, "event: ") {
			kind = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "id: ") {
			id = strings.TrimPrefix(line, "id: ")
		}
		if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(line, "data: ")
		}
	}
	var event struct {
		Revision, RepoID string
		Resources        []string
	}
	if err := json.Unmarshal([]byte(data), &event); err != nil {
		t.Fatal(err)
	}
	if kind != "ready" || id == "" || event.Revision != id || event.RepoID != "repo-1" || len(event.Resources) != 4 {
		t.Fatalf("kind=%s id=%s data=%s", kind, id, data)
	}
}

type eventDeadlineWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
	bounded  bool
}

func (w *eventDeadlineWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	w.bounded = w.bounded || !deadline.IsZero()
	return nil
}

func TestEventWriterAllowsIdleHeartbeatIntervals(t *testing.T) {
	w := &eventDeadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	if err := writeEventBytes(w, ": keep-alive\n\n"); err != nil {
		t.Fatal(err)
	}
	if !w.bounded || !w.deadline.IsZero() {
		t.Fatal("event writes must be bounded without leaving an expiring deadline on the idle stream")
	}
}
