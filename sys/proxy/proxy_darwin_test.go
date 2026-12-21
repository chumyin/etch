//go:build darwin && !ios

package proxy

import (
	"context"
	"net/url"
	"sync"
	"testing"
)

func TestDarwinSystemProxyLive(t *testing.T) {
	clearProxyEnv(t)

	c := loadDarwinCF()
	if c == nil {
		t.Fatalf("loadDarwinCF() returned nil on darwin")
	}
	for name, sym := range map[string]uintptr{
		"kCFNetworkProxiesHTTPEnable":             c.kHTTPEnable,
		"kCFNetworkProxiesHTTPProxy":              c.kHTTPProxy,
		"kCFNetworkProxiesHTTPPort":               c.kHTTPPort,
		"kCFNetworkProxiesHTTPSEnable":            c.kHTTPSEnable,
		"kCFNetworkProxiesHTTPSProxy":             c.kHTTPSProxy,
		"kCFNetworkProxiesHTTPSPort":              c.kHTTPSPort,
		"kCFNetworkProxiesSOCKSEnable":            c.kSOCKSEnable,
		"kCFNetworkProxiesSOCKSProxy":             c.kSOCKSProxy,
		"kCFNetworkProxiesSOCKSPort":              c.kSOCKSPort,
		"kCFNetworkProxiesExceptionsList":         c.kExceptionsList,
		"kCFNetworkProxiesExcludeSimpleHostnames": c.kExcludeSimpleHostnames,
	} {
		if sym == 0 {
			t.Errorf("CFNetwork symbol %s resolved to 0", name)
		}
	}

	targets := []*url.URL{
		mustURL(t, "http://example.com/"),
		mustURL(t, "https://example.com/"),
		mustURL(t, "ftp://example.com/"),
		mustURL(t, "http://localhost:8080/"),
		mustURL(t, "http://intranet/"),
		mustURL(t, "http://printer.local/"),
		mustURL(t, "http://169.254.1.1/"),
		mustURL(t, "http://127.0.0.1:8080/"),
	}

	for _, target := range targets {
		u, err := Resolve(context.Background(), target)
		if err != nil {
			t.Fatalf("Resolve(%s): %v", target, err)
		}
		t.Logf("live macOS Resolve(%s) -> %v", target, u)
	}

	// Repeated calls verify zero crashes and zero CF object retention issues.
	for i := 0; i < 200; i++ {
		for _, target := range targets {
			u, err := Resolve(context.Background(), target)
			if err != nil {
				t.Fatalf("iter %d Resolve(%s): %v", i, target, err)
			}
			if u != nil && u.Host == "" {
				t.Fatalf("iter %d Resolve(%s): proxy URL %q has empty host", i, target, u)
			}
		}
	}

	// Concurrent calls verify thread safety under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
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
