// Package proxy resolves OS and environment HTTP, HTTPS, and SOCKS5 proxy
// settings without CGO.
//
// Resolution checks process environment variables first, then falls back to
// operating-system proxy settings when no proxy environment variable is set:
//
//   - Environment: NO_PROXY / no_proxy is always honored as a bypass list.
//     When any of HTTP_PROXY, HTTPS_PROXY, or ALL_PROXY (case-insensitive,
//     uppercase taking precedence over lowercase) is set, resolution uses the
//     environment exclusively and does not consult OS settings.
//   - macOS: reads native system proxy settings via CFNetwork
//     (CFNetworkCopySystemProxySettings) using purego, including HTTP, HTTPS,
//     and SOCKS5 proxies, ExcludeSimpleHostnames, and ExceptionsList patterns.
//   - Windows: reads native WinHTTP proxy settings
//     (WinHttpGetIEProxyConfigForCurrentUser), resolving WPAD/PAC auto-config
//     via WinHttpGetProxyForUrl when enabled and falling back to static
//     per-scheme proxy and bypass strings.
//   - Linux: falls back to GNOME (gsettings) and KDE (kioslaverc) desktop
//     proxy configuration when environment variables are unset.
//   - Other platforms: environment variables only.
//
// Typical usage with net/http:
//
//	client := &http.Client{Transport: proxy.Transport()}
package proxy
