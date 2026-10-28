package registry

import (
	"context"
	"sync"
	"testing"
)

func TestRegistryConcurrentAccess(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_ = r.Reload(context.Background(), "srv", RouteConfig{
				URL: fake.srv.URL, Transport: "http", Expose: true, Enabled: true,
			})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = r.Get("srv")
			_ = r.List()
			_ = r.ClientFor("srv", "")
			_ = r.RoutablePods("srv")
			_ = r.SelectPod("srv")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _ = r.RawRequest(context.Background(), "srv", "", "tools/list", map[string]any{}, i)
		}
	}()
	wg.Wait()
}
