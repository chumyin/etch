package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

// Resolve returns the proxy URL to use for target, or (nil, nil) if target
// should be accessed directly.
//
// Environment variables take precedence over OS proxy settings. If NO_PROXY or
// no_proxy matches target, Resolve returns (nil, nil). Otherwise, if any of
// HTTP_PROXY, HTTPS_PROXY, or ALL_PROXY (uppercase or lowercase) is set, the
// environment is used exclusively. When no proxy environment variable is set,
// Resolve queries the operating system's proxy configuration.
func Resolve(ctx context.Context, target *url.URL) (*url.URL, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if target == nil || target.Host == "" {
		return nil, nil
	}

	if u, handled, err := resolveEnv(target); handled {
		return u, err
	}

	return resolveSystem(ctx, target)
}

// FromRequest returns the proxy URL to use for req, matching the signature of
// [http.Transport.Proxy].
func FromRequest(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	return Resolve(req.Context(), req.URL)
}

// Transport returns a clone of [http.DefaultTransport] configured with
// [FromRequest] as its Proxy function.
func Transport() *http.Transport {
	if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
		tr := dt.Clone()
		tr.Proxy = FromRequest
		return tr
	}
	return &http.Transport{
		Proxy: FromRequest,
	}
}

func resolveEnv(target *url.URL) (*url.URL, bool, error) {
	if noProxy := getEnvAny("NO_PROXY", "no_proxy"); noProxy != "" {
		if matchBypass(target, splitBypass(noProxy)) {
			return nil, true, nil
		}
	}

	httpProxy := getEnvAny("HTTP_PROXY", "http_proxy")
	httpsProxy := getEnvAny("HTTPS_PROXY", "https_proxy")
	allProxy := getEnvAny("ALL_PROXY", "all_proxy")
	if httpProxy == "" && httpsProxy == "" && allProxy == "" {
		return nil, false, nil
	}

	if isLoopbackHost(target.Hostname()) {
		return nil, true, nil
	}

	var raw string
	switch strings.ToLower(target.Scheme) {
	case "https", "wss":
		if httpsProxy != "" {
			raw = httpsProxy
		} else {
			raw = allProxy
		}
	case "http", "ws":
		if httpProxy != "" {
			if os.Getenv("REQUEST_METHOD") != "" {
				return nil, true, errors.New("proxy: refusing to use HTTP_PROXY value in CGI environment")
			}
			raw = httpProxy
		} else {
			raw = allProxy
		}
	default:
		raw = allProxy
	}

	if raw == "" {
		return nil, true, nil
	}
	u, err := parseProxyURL(raw, "http")
	return u, true, err
}

func getEnvAny(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

func isLoopbackHost(host string) bool {
	host = normalizeHost(host)
	if host == "localhost" {
		return true
	}
	if addr, ok := parseIPAddr(host); ok {
		return addr.IsLoopback()
	}
	return false
}

func isSimpleHostname(host string) bool {
	host = normalizeHost(host)
	if host == "" {
		return false
	}
	if _, ok := parseIPAddr(host); ok {
		return false
	}
	return !strings.Contains(host, ".")
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	host = strings.TrimSuffix(host, ".")
	return strings.ToLower(host)
}

func parseIPAddr(host string) (netip.Addr, bool) {
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func canonicalPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "ws":
		return "80"
	case "https", "wss":
		return "443"
	case "socks", "socks5", "socks5h":
		return "1080"
	default:
		return ""
	}
}

func splitHostPortSafe(s string) (host, port string, hasPort bool) {
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		return s, "", false
	}
	return h, p, true
}
