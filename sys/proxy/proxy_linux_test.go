//go:build linux

package proxy

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLinuxSystemProxyLive(t *testing.T) {
	clearProxyEnv(t)

	targets := []*url.URL{
		mustURL(t, "http://example.com/"),
		mustURL(t, "https://example.com/"),
		mustURL(t, "http://localhost:8080/"),
	}

	for _, target := range targets {
		u, err := Resolve(context.Background(), target)
		if err != nil {
			t.Fatalf("Resolve(%s): %v", target, err)
		}
		t.Logf("live Linux Resolve(%s) -> %v", target, u)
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

func TestLinuxKioslavercFallback(t *testing.T) {
	clearProxyEnv(t)
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")

	content := "[Proxy Settings]\nProxyType=1\nhttpProxy=http://127.0.0.1 8123\nhttpsProxy=http://127.0.0.1:8124\nNoProxyFor=localhost,*.local\n"
	if err := os.WriteFile(filepath.Join(tmp, "kioslaverc"), []byte(content), 0o600); err != nil {
		t.Fatalf("write kioslaverc: %v", err)
	}

	// Expire cache so the test config is loaded immediately.
	linuxCacheMu.Lock()
	linuxCache.expires = time.Time{}
	linuxCacheMu.Unlock()
	t.Cleanup(func() {
		linuxCacheMu.Lock()
		linuxCache.expires = time.Time{}
		linuxCacheMu.Unlock()
	})

	u, err := Resolve(context.Background(), mustURL(t, "https://example.com"))
	if err != nil || u == nil || u.String() != "http://127.0.0.1:8124" {
		t.Fatalf("KDE Resolve(https) = (%v, %v), want http://127.0.0.1:8124", u, err)
	}
	u, err = Resolve(context.Background(), mustURL(t, "http://printer.local"))
	if err != nil || u != nil {
		t.Fatalf("KDE Resolve(bypass) = (%v, %v), want (nil, nil)", u, err)
	}
}
