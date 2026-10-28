package routing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDownloadDoesNotForwardHopByHopResponseHeaders(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "X-Internal, keep-alive")
		w.Header().Set("X-Internal", "private-hop")
		w.Header().Set("Keep-Alive", "timeout=30")
		w.Header().Set("Content-Disposition", `attachment; filename="report.csv"`)
		_, _ = w.Write([]byte("file"))
	}))
	defer upstream.Close()
	proxy := NewDownloadProxy([]string{dlKey})
	response := httptest.NewRecorder()
	proxy.ServeDownload(response, httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "server", "/file", time.Now().Add(time.Minute).Unix()), nil), "server", func(string) (string, map[string]string, error) { return upstream.URL, nil, nil })
	for _, header := range []string{"Connection", "Keep-Alive", "X-Internal"} {
		if got := response.Header().Get(header); got != "" {
			t.Errorf("forwarded %s: %s", header, got)
		}
	}
	if response.Code != 200 || response.Body.String() != "file" || response.Header().Get("Content-Disposition") == "" {
		t.Fatalf("download response changed: %d %s", response.Code, response.Body.String())
	}
}

func TestDownloadRelaysTrailersAndConditionalRanges(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-Range") != `"version-1"` || r.Header.Get("Range") != "bytes=0-3" || r.Header.Get("Authorization") != "Bearer downstream" || r.Header.Get("Cookie") != "" {
			http.Error(w, "unexpected download headers", 400)
			return
		}
		w.Header().Set("Trailer", "X-Checksum")
		w.Header().Set("Content-Range", "bytes 0-3/100")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("file"))
		w.Header().Set("X-Checksum", "digest")
	}))
	defer upstream.Close()
	proxy := NewDownloadProxy([]string{dlKey})
	request := httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "server", "/file", time.Now().Add(time.Minute).Unix()), nil)
	request.Header.Set("Range", "bytes=0-3")
	request.Header.Set("If-Range", `"version-1"`)
	request.Header.Set("Authorization", "Bearer caller")
	request.Header.Set("Cookie", "private-session=caller")
	response := httptest.NewRecorder()
	proxy.ServeDownload(response, request, "server", func(string) (string, map[string]string, error) {
		return upstream.URL, map[string]string{"Authorization": "Bearer downstream"}, nil
	})
	result := response.Result()
	defer result.Body.Close()
	if result.StatusCode != http.StatusPartialContent || response.Body.String() != "file" || result.Trailer.Get("X-Checksum") != "digest" {
		t.Fatalf("range/trailer response was lost: status=%d body=%q trailer=%v", result.StatusCode, response.Body.String(), result.Trailer)
	}
}

func TestDownloadHeaderTimeoutCancelsUnresponsiveUpstream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer upstream.Close()
	proxy := NewDownloadProxy([]string{dlKey})
	proxy.headerTimeout = 20 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "server", "/file", time.Now().Add(time.Minute).Unix()), nil).WithContext(ctx)
	response := httptest.NewRecorder()
	started := time.Now()
	proxy.ServeDownload(response, request, "server", func(string) (string, map[string]string, error) { return upstream.URL, nil, nil })
	if response.Code != http.StatusBadGateway || time.Since(started) > 500*time.Millisecond {
		t.Fatalf("unbounded header wait: status=%d duration=%v", response.Code, time.Since(started))
	}
}
