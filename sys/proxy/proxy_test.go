package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"HTTP_PROXY", "http_proxy",
		"HTTPS_PROXY", "https_proxy",
		"ALL_PROXY", "all_proxy",
		"NO_PROXY", "no_proxy",
		"REQUEST_METHOD",
	} {
		t.Setenv(k, "")
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

func TestMatchBypass(t *testing.T) {
	tests := []struct {
		name   string
		target string
		rules  []string
		want   bool
	}{
		// Wildcard all.
		{name: "star matches domain", target: "https://example.com", rules: []string{"*"}, want: true},
		{name: "star matches ip", target: "http://8.8.8.8", rules: []string{"*"}, want: true},

		// <local> rule.
		{name: "local matches simple hostname", target: "http://intranet/path", rules: []string{"<local>"}, want: true},
		{name: "local matches localhost", target: "http://localhost:8080/", rules: []string{"<local>"}, want: true},
		{name: "local case insensitive", target: "http://myserver", rules: []string{"<LOCAL>"}, want: true},
		{name: "local does not match dotted domain", target: "https://example.com", rules: []string{"<local>"}, want: false},
		{name: "local does not match ipv4", target: "http://10.0.0.1", rules: []string{"<local>"}, want: false},
		{name: "local does not match ipv6", target: "http://[2606:4700::1111]/", rules: []string{"<local>"}, want: false},

		// CIDR & macOS short IPv4 CIDR.
		{name: "ipv4 cidr match", target: "http://10.20.30.40:8080", rules: []string{"10.0.0.0/8"}, want: true},
		{name: "ipv4 cidr miss", target: "http://11.0.0.1", rules: []string{"10.0.0.0/8"}, want: false},
		{name: "short ipv4 cidr 169.254/16 match", target: "http://169.254.169.254/latest", rules: []string{"169.254/16"}, want: true},
		{name: "short ipv4 cidr 169.254/16 miss", target: "http://169.253.1.1/", rules: []string{"169.254/16"}, want: false},
		{name: "short ipv4 cidr 10/8 match", target: "http://10.1.2.3/", rules: []string{"10/8"}, want: true},
		{name: "short ipv4 cidr 192.168.1/24 match", target: "http://192.168.1.42/", rules: []string{"192.168.1/24"}, want: true},
		{name: "short ipv4 cidr 192.168.1/24 miss", target: "http://192.168.2.42/", rules: []string{"192.168.1/24"}, want: false},
		{name: "ipv6 cidr match", target: "http://[fe80::1]:8080/", rules: []string{"fe80::/10"}, want: true},
		{name: "ipv6 cidr with zone match", target: "http://[fe80::1%25en0]/", rules: []string{"fe80::/10"}, want: true},
		{name: "ipv6 cidr miss", target: "http://[2606:4700::1111]/", rules: []string{"fc00::/7"}, want: false},

		// Exact IP and IP+port.
		{name: "exact ipv4 match", target: "http://127.0.0.1:8080", rules: []string{"127.0.0.1"}, want: true},
		{name: "exact ipv4 port match", target: "http://127.0.0.1:8080", rules: []string{"127.0.0.1:8080"}, want: true},
		{name: "exact ipv4 port miss", target: "http://127.0.0.1:9090", rules: []string{"127.0.0.1:8080"}, want: false},
		{name: "exact ipv6 match", target: "http://[::1]:8080", rules: []string{"::1"}, want: true},
		{name: "exact ipv6 bracketed port match", target: "http://[::1]:8080", rules: []string{"[::1]:8080"}, want: true},
		{name: "exact ipv6 bracketed port miss", target: "http://[::1]:9090", rules: []string{"[::1]:8080"}, want: false},

		// Domain, suffix, wildcard, and ports.
		{name: "domain exact match", target: "https://example.com", rules: []string{"example.com"}, want: true},
		{name: "domain subdomain match", target: "https://api.example.com", rules: []string{"example.com"}, want: true},
		{name: "domain no partial label match", target: "https://notexample.com", rules: []string{"example.com"}, want: false},
		{name: "leading dot subdomain match", target: "https://api.example.com", rules: []string{".example.com"}, want: true},
		{name: "leading dot excludes apex", target: "https://example.com", rules: []string{".example.com"}, want: false},
		{name: "star dot subdomain match", target: "http://printer.local", rules: []string{"*.local"}, want: true},
		{name: "star dot deep subdomain match", target: "http://a.b.local", rules: []string{"*.local"}, want: true},
		{name: "star dot excludes apex", target: "http://local", rules: []string{"*.local"}, want: false},
		{name: "domain with explicit port match", target: "https://api.example.com:8443", rules: []string{"*.example.com:8443"}, want: true},
		{name: "domain with explicit port miss", target: "https://api.example.com:443", rules: []string{"*.example.com:8443"}, want: false},
		{name: "domain with default https port match", target: "https://example.com/v1", rules: []string{"example.com:443"}, want: true},
		{name: "domain with default http port match", target: "http://example.com/v1", rules: []string{"example.com:80"}, want: true},
		{name: "domain case and trailing dot", target: "https://API.Example.COM./", rules: []string{"example.com"}, want: true},

		// General wildcards.
		{name: "ip glob match", target: "http://192.168.42.7/", rules: []string{"192.168.*"}, want: true},
		{name: "ip glob miss", target: "http://192.169.42.7/", rules: []string{"192.168.*"}, want: false},
		{name: "mid wildcard match", target: "https://dev-west.example.com", rules: []string{"dev-*.example.com"}, want: true},
		{name: "mid wildcard miss", target: "https://prod-west.example.com", rules: []string{"dev-*.example.com"}, want: false},

		// Scheme-qualified rules.
		{name: "scheme rule match", target: "http://internal.corp:8080/a", rules: []string{"http://internal.corp:8080"}, want: true},
		{name: "scheme rule wrong scheme", target: "https://internal.corp:8080/a", rules: []string{"http://internal.corp:8080"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := matchBypass(mustURL(t, tc.target), tc.rules)
			if got != tc.want {
				t.Fatalf("matchBypass(%q, %v) = %v, want %v", tc.target, tc.rules, got, tc.want)
			}
		})
	}
}

func TestResolveWindowsProxyString(t *testing.T) {
	tests := []struct {
		name      string
		target    string
		proxyStr  string
		bypassStr string
		want      string
	}{
		{
			name:     "single host:port for http",
			target:   "http://example.com",
			proxyStr: "127.0.0.1:8080",
			want:     "http://127.0.0.1:8080",
		},
		{
			name:     "single host:port for https",
			target:   "https://example.com",
			proxyStr: "proxy.corp:8080",
			want:     "http://proxy.corp:8080",
		},
		{
			name:     "per-scheme http",
			target:   "http://example.com",
			proxyStr: "http=10.0.0.1:8080;https=10.0.0.2:8443;socks=10.0.0.3:1080",
			want:     "http://10.0.0.1:8080",
		},
		{
			name:     "per-scheme https uses http connect by default",
			target:   "https://example.com",
			proxyStr: "http=10.0.0.1:8080;https=10.0.0.2:8443;socks=10.0.0.3:1080",
			want:     "http://10.0.0.2:8443",
		},
		{
			name:     "per-scheme explicit https proxy scheme preserved",
			target:   "https://example.com",
			proxyStr: "https=https://secure-proxy.corp:8443",
			want:     "https://secure-proxy.corp:8443",
		},
		{
			name:     "per-scheme socks fallback for https",
			target:   "https://example.com",
			proxyStr: "http=10.0.0.1:8080;socks=10.0.0.3:1080",
			want:     "socks5://10.0.0.3:1080",
		},
		{
			name:     "per-scheme http only does not apply to https",
			target:   "https://example.com",
			proxyStr: "http=10.0.0.1:8080",
			want:     "",
		},
		{
			name:     "failover list picks first",
			target:   "https://example.com",
			proxyStr: "proxy1.corp:8080;proxy2.corp:8080",
			want:     "http://proxy1.corp:8080",
		},
		{
			name:      "bypass local matches intranet",
			target:    "http://intranet/status",
			proxyStr:  "proxy.corp:8080",
			bypassStr: "*.corp.local;<local>",
			want:      "",
		},
		{
			name:      "bypass wildcard matches subdomain",
			target:    "https://git.corp.local/repo",
			proxyStr:  "proxy.corp:8080",
			bypassStr: "*.corp.local;<local>",
			want:      "",
		},
		{
			name:      "bypass miss uses proxy",
			target:    "https://github.com",
			proxyStr:  "proxy.corp:8080",
			bypassStr: "*.corp.local;<local>",
			want:      "http://proxy.corp:8080",
		},
		{
			name:     "ipv6 proxy host",
			target:   "https://example.com",
			proxyStr: "[::1]:8080",
			want:     "http://[::1]:8080",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveWindowsProxyString(mustURL(t, tc.target), tc.proxyStr, tc.bypassStr)
			if err != nil {
				t.Fatalf("resolveWindowsProxyString: unexpected error: %v", err)
			}
			gotStr := ""
			if got != nil {
				gotStr = got.String()
			}
			if gotStr != tc.want {
				t.Fatalf("got %q, want %q", gotStr, tc.want)
			}
		})
	}
}

func TestParseGSettingsProxy(t *testing.T) {
	sample := `
org.gnome.system.proxy mode 'manual'
org.gnome.system.proxy ignore-hosts ['localhost', '127.0.0.0/8', '*.local']
org.gnome.system.proxy.http host '127.0.0.1'
org.gnome.system.proxy.http port 8080
org.gnome.system.proxy.http use-authentication true
org.gnome.system.proxy.http authentication-user 'alice'
org.gnome.system.proxy.http authentication-password 'secret'
org.gnome.system.proxy.https host '127.0.0.1'
org.gnome.system.proxy.https port 8443
org.gnome.system.proxy.socks host '127.0.0.1'
org.gnome.system.proxy.socks port 1080
`
	cfg := parseGSettingsProxy(sample)
	if !cfg.enabled {
		t.Fatalf("expected enabled=true")
	}

	u, err := cfg.resolve(mustURL(t, "http://example.com"))
	if err != nil || u == nil || u.String() != "http://alice:secret@127.0.0.1:8080" {
		t.Fatalf("http resolve = (%v, %v), want http://alice:secret@127.0.0.1:8080", u, err)
	}
	u, err = cfg.resolve(mustURL(t, "https://example.com"))
	if err != nil || u == nil || u.String() != "http://127.0.0.1:8443" {
		t.Fatalf("https resolve = (%v, %v), want http://127.0.0.1:8443", u, err)
	}
	u, err = cfg.resolve(mustURL(t, "https://printer.local"))
	if err != nil || u != nil {
		t.Fatalf("bypassed host resolve = (%v, %v), want (nil, nil)", u, err)
	}

	noneCfg := parseGSettingsProxy("org.gnome.system.proxy mode 'none'\norg.gnome.system.proxy ignore-hosts @as []\n")
	if noneCfg.enabled {
		t.Fatalf("expected mode 'none' to be disabled")
	}
}

func TestParseKioslavercProxy(t *testing.T) {
	sample := `
[General]
Something=ignored

[Proxy Settings]
ProxyType=1
httpProxy=http://127.0.0.1 8080
httpsProxy=http://127.0.0.1:8443
socksProxy=socks://127.0.0.1 1080
NoProxyFor=localhost,127.0.0.1,*.internal
ReversedException=false
`
	cfg := parseKioslavercProxy(sample)
	if !cfg.enabled {
		t.Fatalf("expected enabled=true")
	}
	u, err := cfg.resolve(mustURL(t, "http://example.com"))
	if err != nil || u == nil || u.String() != "http://127.0.0.1:8080" {
		t.Fatalf("http resolve = (%v, %v), want http://127.0.0.1:8080", u, err)
	}
	u, err = cfg.resolve(mustURL(t, "https://example.com"))
	if err != nil || u == nil || u.String() != "http://127.0.0.1:8443" {
		t.Fatalf("https resolve = (%v, %v), want http://127.0.0.1:8443", u, err)
	}
	u, err = cfg.resolve(mustURL(t, "ftp://example.com"))
	if err != nil || u == nil || u.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("socks fallback resolve = (%v, %v), want socks5://127.0.0.1:1080", u, err)
	}
	u, err = cfg.resolve(mustURL(t, "https://app.internal"))
	if err != nil || u != nil {
		t.Fatalf("bypassed resolve = (%v, %v), want (nil, nil)", u, err)
	}

	revSample := `
[Proxy Settings]
ProxyType=1
httpProxy=http://127.0.0.1 8080
NoProxyFor=*.corp.example
ReversedException=true
`
	revCfg := parseKioslavercProxy(revSample)
	if u, err := revCfg.resolve(mustURL(t, "http://git.corp.example")); err != nil || u == nil || u.String() != "http://127.0.0.1:8080" {
		t.Fatalf("reversed match = (%v, %v), want http://127.0.0.1:8080", u, err)
	}
	if u, err := revCfg.resolve(mustURL(t, "http://public.example.com")); err != nil || u != nil {
		t.Fatalf("reversed non-match = (%v, %v), want (nil, nil)", u, err)
	}
}

func TestEnvPrecedence(t *testing.T) {
	t.Run("uppercase overrides lowercase", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("http_proxy", "http://lower:1111")
		t.Setenv("HTTP_PROXY", "http://upper:2222")

		u, err := Resolve(context.Background(), mustURL(t, "http://example.com"))
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if u == nil || u.String() != "http://upper:2222" {
			t.Fatalf("got %v, want http://upper:2222", u)
		}
	})

	t.Run("https uses HTTPS_PROXY then ALL_PROXY", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("HTTPS_PROXY", "http://https-proxy:8443")
		t.Setenv("ALL_PROXY", "socks5://127.0.0.1:1080")

		u, err := Resolve(context.Background(), mustURL(t, "https://example.com"))
		if err != nil || u == nil || u.String() != "http://https-proxy:8443" {
			t.Fatalf("got (%v, %v), want http://https-proxy:8443", u, err)
		}

		t.Setenv("HTTPS_PROXY", "")
		u, err = Resolve(context.Background(), mustURL(t, "https://example.com"))
		if err != nil || u == nil || u.String() != "socks5://127.0.0.1:1080" {
			t.Fatalf("ALL_PROXY fallback got (%v, %v), want socks5://127.0.0.1:1080", u, err)
		}
	})

	t.Run("ALL_PROXY socks normalized to socks5", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("all_proxy", "socks://127.0.0.1:1080")

		u, err := Resolve(context.Background(), mustURL(t, "https://example.com"))
		if err != nil || u == nil || u.String() != "socks5://127.0.0.1:1080" {
			t.Fatalf("got (%v, %v), want socks5://127.0.0.1:1080", u, err)
		}
	})

	t.Run("HTTP_PROXY alone does not leak OS proxy for https", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:8080")

		u, err := Resolve(context.Background(), mustURL(t, "https://example.com"))
		if err != nil || u != nil {
			t.Fatalf("got (%v, %v), want (nil, nil)", u, err)
		}
	})

	t.Run("NO_PROXY overrides HTTP_PROXY and OS proxy", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:8080")
		t.Setenv("NO_PROXY", "example.com,10.0.0.0/8")

		u, err := Resolve(context.Background(), mustURL(t, "http://api.example.com"))
		if err != nil || u != nil {
			t.Fatalf("expected bypass, got (%v, %v)", u, err)
		}

		// NO_PROXY=* bypasses OS proxy even when HTTP_PROXY is unset.
		t.Setenv("HTTP_PROXY", "")
		t.Setenv("NO_PROXY", "*")
		u, err = Resolve(context.Background(), mustURL(t, "https://example.com"))
		if err != nil || u != nil {
			t.Fatalf("expected NO_PROXY=* bypass, got (%v, %v)", u, err)
		}
	})

	t.Run("loopback bypassed under env proxy", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:8080")

		for _, raw := range []string{"http://localhost:9000", "http://127.0.0.1:9000", "http://[::1]:9000"} {
			u, err := Resolve(context.Background(), mustURL(t, raw))
			if err != nil || u != nil {
				t.Fatalf("Resolve(%q) = (%v, %v), want (nil, nil)", raw, u, err)
			}
		}
	})

	t.Run("CGI refuses HTTP_PROXY", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:8080")
		t.Setenv("REQUEST_METHOD", "GET")

		_, err := Resolve(context.Background(), mustURL(t, "http://example.com"))
		if err == nil {
			t.Fatalf("expected error in CGI environment")
		}
	})

	t.Run("bare host:port env value defaults to http", func(t *testing.T) {
		clearProxyEnv(t)
		t.Setenv("HTTP_PROXY", "proxy.local:3128")

		u, err := Resolve(context.Background(), mustURL(t, "http://example.com"))
		if err != nil || u == nil || u.String() != "http://proxy.local:3128" {
			t.Fatalf("got (%v, %v), want http://proxy.local:3128", u, err)
		}
	})

	t.Run("cancelled context returns error", func(t *testing.T) {
		clearProxyEnv(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := Resolve(ctx, mustURL(t, "https://example.com"))
		if err == nil {
			t.Fatalf("expected context error")
		}
	})

	t.Run("nil request and nil url", func(t *testing.T) {
		if u, err := FromRequest(nil); u != nil || err != nil {
			t.Fatalf("FromRequest(nil) = (%v, %v)", u, err)
		}
		if u, err := Resolve(context.Background(), nil); u != nil || err != nil {
			t.Fatalf("Resolve(nil) = (%v, %v)", u, err)
		}
	})
}

func TestTransportRoundTripThroughLocalProxy(t *testing.T) {
	clearProxyEnv(t)

	var seenHost, seenPath string
	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		seenPath = r.URL.Path
		w.Header().Set("X-Via-Proxy", "etch-test-proxy")
		_, _ = io.WriteString(w, "proxied-ok")
	}))
	defer proxyServer.Close()

	t.Setenv("HTTP_PROXY", proxyServer.URL)

	tr := Transport()
	defer tr.CloseIdleConnections()
	tr2 := Transport()
	defer tr2.CloseIdleConnections()
	if tr == tr2 || tr == http.DefaultTransport {
		t.Fatalf("Transport() must return a fresh cloned *http.Transport")
	}

	client := &http.Client{Transport: tr}
	resp, err := client.Get("http://upstream.example.test/hello")
	if err != nil {
		t.Fatalf("GET via proxy failed: %v", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "proxied-ok" {
		t.Fatalf("body = %q, want %q", string(body), "proxied-ok")
	}
	if resp.Header.Get("X-Via-Proxy") != "etch-test-proxy" {
		t.Fatalf("missing proxy header")
	}
	if !strings.EqualFold(seenHost, "upstream.example.test") || seenPath != "/hello" {
		t.Fatalf("proxy saw host=%q path=%q, want upstream.example.test /hello", seenHost, seenPath)
	}
}
