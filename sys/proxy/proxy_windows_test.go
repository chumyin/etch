//go:build windows

package proxy

import (
	"context"
	"net/url"
	"sync"
	"testing"
)

func TestWindowsSystemProxyLive(t *testing.T) {
	clearProxyEnv(t)

	targets := []*url.URL{
		mustURL(t, "http://example.com/"),
		mustURL(t, "https://example.com/"),
		mustURL(t, "http://localhost:8080/"),
		mustURL(t, "http://intranet/"),
	}

	for _, target := range targets {
		u, err := Resolve(context.Background(), target)
		if err != nil {
			t.Fatalf("Resolve(%s): %v", target, err)
		}
		t.Logf("live Windows Resolve(%s) -> %v", target, u)
	}

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				for _, target := range targets {
					if _, err := Resolve(context.Background(), target); err != nil {
						t.Errorf("concurrent Resolve(%s): %v", target, err)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}
