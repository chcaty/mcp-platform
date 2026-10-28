package nodes

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

type probeTransportFunc func(*http.Request) (*http.Response, error)

func (f probeTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGatewayProbesBoundConcurrencyAndKeepInputOrder(t *testing.T) {
	for _, metrics := range []bool{false, true} {
		for _, cancelBatch := range []bool{false, true} {
			t.Run(fmt.Sprintf("metrics=%t/cancel=%t", metrics, cancelBatch), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					release := make(chan struct{})
					var active, maximum atomic.Int32
					original := http.DefaultTransport
					defer func() { http.DefaultTransport = original }()
					http.DefaultTransport = probeTransportFunc(func(r *http.Request) (*http.Response, error) {
						count := active.Add(1)
						defer active.Add(-1)
						for old := maximum.Load(); count > old; old = maximum.Load() {
							if maximum.CompareAndSwap(old, count) {
								break
							}
						}
						select {
						case <-r.Context().Done():
							return nil, r.Context().Err()
						case <-release:
						}
						body := `{"status":"ready","enabled":true,"series":[]}`
						return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
					})
					inputs := make([]Input, 24)
					for i := range inputs {
						inputs[i] = Input{ID: fmt.Sprint(i), URL: "http://gateway.invalid"}
					}
					result := make(chan []Status, 1)
					go func() {
						if !metrics {
							result <- Probe(ctx, inputs, 3000)
							return
						}
						views := ReadToolMetrics(ctx, inputs, "token")
						statuses := make([]Status, len(views))
						for i, view := range views {
							statuses[i] = Status{ID: view.ID, Status: view.Status}
						}
						result <- statuses
					}()
					synctest.Wait()
					if got := active.Load(); got != 8 {
						t.Errorf("active requests = %d, want 8", got)
					}
					wantStatus := "ok"
					if cancelBatch {
						cancel()
						wantStatus = "error"
					} else {
						close(release)
					}
					synctest.Wait()
					for i, status := range <-result {
						if status.ID != inputs[i].ID || status.Status != wantStatus {
							t.Fatalf("result %d = %+v, want id %s, status %s", i, status, inputs[i].ID, wantStatus)
						}
					}
					if maximum.Load() > 8 || active.Load() != 0 {
						t.Fatalf("maximum = %d, remaining active = %d", maximum.Load(), active.Load())
					}
				})
			})
		}
	}
}
