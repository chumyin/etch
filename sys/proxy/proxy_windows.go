//go:build windows

package proxy

import (
	"context"
	"net/url"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	winHTTPAccessTypeNoProxy    = 1
	winHTTPAccessTypeNamedProxy = 3

	winHTTPAutoProxyAutoDetect = 0x00000001
	winHTTPAutoProxyConfigURL  = 0x00000002

	winHTTPAutoDetectTypeDHCP = 0x00000001
	winHTTPAutoDetectTypeDNSA = 0x00000002
)

var (
	modWinHTTP  = windows.NewLazySystemDLL("winhttp.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procWinHttpGetIEProxyConfigForCurrentUser = modWinHTTP.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	procWinHttpOpen                           = modWinHTTP.NewProc("WinHttpOpen")
	procWinHttpGetProxyForUrl                 = modWinHTTP.NewProc("WinHttpGetProxyForUrl")
	procWinHttpCloseHandle                    = modWinHTTP.NewProc("WinHttpCloseHandle")
	procGlobalFree                            = modKernel32.NewProc("GlobalFree")
)

type winHTTPUserIEProxyConfig struct {
	autoDetect    int32
	autoConfigURL *uint16
	proxy         *uint16
	proxyBypass   *uint16
}

type winHTTPAutoProxyOptions struct {
	flags                 uint32
	autoDetectFlags       uint32
	autoConfigURL         *uint16
	reservedPtr           uintptr
	reserved              uint32
	autoLogonIfChallenged int32
}

type winHTTPProxyInfo struct {
	accessType  uint32
	proxy       *uint16
	proxyBypass *uint16
}

func globalFree(p *uint16) {
	if p != nil {
		_, _, _ = procGlobalFree.Call(uintptr(unsafe.Pointer(p)))
	}
}

func resolveSystem(ctx context.Context, target *url.URL) (*url.URL, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := procWinHttpGetIEProxyConfigForCurrentUser.Find(); err != nil {
		return nil, nil
	}

	var cfg winHTTPUserIEProxyConfig
	r, _, _ := procWinHttpGetIEProxyConfigForCurrentUser.Call(uintptr(unsafe.Pointer(&cfg)))
	if r == 0 {
		return nil, nil
	}
	defer func() {
		globalFree(cfg.autoConfigURL)
		globalFree(cfg.proxy)
		globalFree(cfg.proxyBypass)
	}()

	autoConfigURL := windows.UTF16PtrToString(cfg.autoConfigURL)
	staticProxy := windows.UTF16PtrToString(cfg.proxy)
	staticBypass := windows.UTF16PtrToString(cfg.proxyBypass)

	// Try WPAD / PAC auto-configuration when enabled.
	if cfg.autoDetect != 0 || autoConfigURL != "" {
		if u, ok, err := resolveWinHTTPAutoProxy(ctx, target, cfg.autoDetect != 0, cfg.autoConfigURL); ok {
			return u, err
		}
	}

	if staticProxy == "" {
		return nil, nil
	}
	return resolveWindowsProxyString(target, staticProxy, staticBypass)
}

func resolveWinHTTPAutoProxy(ctx context.Context, target *url.URL, autoDetect bool, autoConfigURL *uint16) (*url.URL, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	if err := procWinHttpOpen.Find(); err != nil {
		return nil, false, nil
	}
	if err := procWinHttpGetProxyForUrl.Find(); err != nil {
		return nil, false, nil
	}
	if err := procWinHttpCloseHandle.Find(); err != nil {
		return nil, false, nil
	}

	agent, err := windows.UTF16PtrFromString("etch-proxy")
	if err != nil {
		return nil, false, nil
	}
	targetUTF16, err := windows.UTF16PtrFromString(target.String())
	if err != nil {
		return nil, false, nil
	}

	session, _, _ := procWinHttpOpen.Call(
		uintptr(unsafe.Pointer(agent)),
		winHTTPAccessTypeNoProxy,
		0,
		0,
		0,
	)
	runtime.KeepAlive(agent)
	if session == 0 {
		return nil, false, nil
	}
	defer func() {
		_, _, _ = procWinHttpCloseHandle.Call(session)
	}()

	var opts winHTTPAutoProxyOptions
	opts.autoLogonIfChallenged = 1
	if autoDetect {
		opts.flags |= winHTTPAutoProxyAutoDetect
		opts.autoDetectFlags = winHTTPAutoDetectTypeDHCP | winHTTPAutoDetectTypeDNSA
	}
	if autoConfigURL != nil {
		opts.flags |= winHTTPAutoProxyConfigURL
		opts.autoConfigURL = autoConfigURL
	}

	var info winHTTPProxyInfo
	r, _, _ := procWinHttpGetProxyForUrl.Call(
		session,
		uintptr(unsafe.Pointer(targetUTF16)),
		uintptr(unsafe.Pointer(&opts)),
		uintptr(unsafe.Pointer(&info)),
	)
	runtime.KeepAlive(targetUTF16)
	defer func() {
		globalFree(info.proxy)
		globalFree(info.proxyBypass)
	}()

	if r == 0 {
		return nil, false, nil
	}
	switch info.accessType {
	case winHTTPAccessTypeNoProxy:
		return nil, true, nil
	case winHTTPAccessTypeNamedProxy:
		proxyStr := windows.UTF16PtrToString(info.proxy)
		bypassStr := windows.UTF16PtrToString(info.proxyBypass)
		u, err := resolveWindowsProxyString(target, proxyStr, bypassStr)
		return u, true, err
	default:
		return nil, false, nil
	}
}
