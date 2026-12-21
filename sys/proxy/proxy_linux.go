//go:build linux

package proxy

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	linuxDesktopCacheTTL    = 2 * time.Second
	gsettingsCommandTimeout = 500 * time.Millisecond
)

var (
	linuxCacheMu sync.Mutex
	linuxCache   struct {
		cfg     desktopProxyConfig
		expires time.Time
	}
)

func resolveSystem(ctx context.Context, target *url.URL) (*url.URL, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := loadLinuxDesktopProxy(ctx)
	if err != nil {
		return nil, err
	}
	return cfg.resolve(target)
}

func loadLinuxDesktopProxy(ctx context.Context) (desktopProxyConfig, error) {
	now := time.Now()
	linuxCacheMu.Lock()
	if now.Before(linuxCache.expires) {
		cfg := linuxCache.cfg
		linuxCacheMu.Unlock()
		return cfg, nil
	}
	linuxCacheMu.Unlock()

	cfg, err := readLinuxDesktopProxy(ctx)
	if err != nil {
		return desktopProxyConfig{}, err
	}

	linuxCacheMu.Lock()
	linuxCache.cfg = cfg
	linuxCache.expires = time.Now().Add(linuxDesktopCacheTTL)
	linuxCacheMu.Unlock()
	return cfg, nil
}

func readLinuxDesktopProxy(ctx context.Context) (desktopProxyConfig, error) {
	if err := ctx.Err(); err != nil {
		return desktopProxyConfig{}, err
	}

	desktop := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP"))
	preferKDE := strings.Contains(desktop, "kde")

	if preferKDE {
		if cfg, ok := readKDEProxy(); ok {
			return cfg, nil
		}
		if cfg, ok := readGNOMEProxy(ctx); ok {
			return cfg, nil
		}
		if err := ctx.Err(); err != nil {
			return desktopProxyConfig{}, err
		}
		return desktopProxyConfig{}, nil
	}

	if cfg, ok := readGNOMEProxy(ctx); ok {
		return cfg, nil
	}
	if err := ctx.Err(); err != nil {
		return desktopProxyConfig{}, err
	}
	if cfg, ok := readKDEProxy(); ok {
		return cfg, nil
	}
	return desktopProxyConfig{}, nil
}

func readGNOMEProxy(ctx context.Context) (desktopProxyConfig, bool) {
	path, err := exec.LookPath("gsettings")
	if err != nil {
		return desktopProxyConfig{}, false
	}
	cmdCtx, cancel := context.WithTimeout(ctx, gsettingsCommandTimeout)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, path, "list-recursively", "org.gnome.system.proxy").Output()
	if err != nil {
		return desktopProxyConfig{}, false
	}
	cfg := parseGSettingsProxy(string(out))
	return cfg, cfg.enabled
}

func readKDEProxy() (desktopProxyConfig, bool) {
	configDir, err := os.UserConfigDir()
	if err != nil || configDir == "" {
		return desktopProxyConfig{}, false
	}
	data, err := os.ReadFile(filepath.Join(configDir, "kioslaverc"))
	if err != nil {
		return desktopProxyConfig{}, false
	}
	cfg := parseKioslavercProxy(string(data))
	return cfg, cfg.enabled
}
