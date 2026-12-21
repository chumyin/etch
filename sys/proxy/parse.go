package proxy

import (
	"bufio"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// parseProxyURL parses a proxy string that may omit its scheme (e.g.
// "127.0.0.1:8080", "[::1]:8080", or "http://user:pass@proxy:8080") and
// normalizes "socks" to "socks5".
func parseProxyURL(raw, defaultScheme string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	candidate := raw
	if !strings.Contains(candidate, "://") {
		if defaultScheme == "" {
			defaultScheme = "http"
		}
		candidate = defaultScheme + "://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil {
		return nil, fmt.Errorf("proxy: invalid proxy address %q: %w", raw, err)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("proxy: invalid proxy address %q: missing host", raw)
	}
	u.Scheme = normalizeProxyScheme(u.Scheme)
	return u, nil
}

func normalizeProxyScheme(scheme string) string {
	s := strings.ToLower(scheme)
	if s == "socks" {
		return "socks5"
	}
	return s
}

// formatHostPortProxy builds a proxy URL from a scheme, host (which may itself
// already include a scheme or port), and optional port (<=0 means unspecified).
func formatHostPortProxy(defaultScheme, host string, port int) (*url.URL, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, nil
	}
	if strings.Contains(host, "://") {
		u, err := parseProxyURL(host, defaultScheme)
		if err != nil {
			return nil, err
		}
		if port > 0 && u.Port() == "" {
			u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
		}
		return u, nil
	}
	if _, _, hasPort := splitHostPortSafe(host); hasPort {
		return parseProxyURL(host, defaultScheme)
	}
	cleanHost := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if port > 0 {
		host = net.JoinHostPort(cleanHost, strconv.Itoa(port))
	} else if strings.Contains(cleanHost, ":") {
		host = "[" + cleanHost + "]"
	} else {
		host = cleanHost
	}
	return parseProxyURL(host, defaultScheme)
}

// resolveWindowsProxyString evaluates a Windows WinHTTP / WinINET proxy string
// and bypass list for target.
//
// proxyStr may be a single server ("proxy:8080"), a semicolon- or
// space-separated failover list ("proxy1:8080;proxy2:8080"), or per-scheme
// assignments ("http=proxy1:8080;https=proxy2:8443;socks=127.0.0.1:1080").
func resolveWindowsProxyString(target *url.URL, proxyStr, bypassStr string) (*url.URL, error) {
	if target == nil {
		return nil, nil
	}
	if bypassStr != "" && matchBypass(target, splitBypass(bypassStr)) {
		return nil, nil
	}
	proxyStr = strings.TrimSpace(proxyStr)
	if proxyStr == "" {
		return nil, nil
	}

	entries := strings.FieldsFunc(proxyStr, func(r rune) bool {
		return r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})

	byScheme := make(map[string]string, len(entries))
	var fallback string
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if eq := strings.IndexByte(entry, '='); eq > 0 && !strings.Contains(entry[:eq], "://") {
			k := strings.ToLower(strings.TrimSpace(entry[:eq]))
			v := strings.TrimSpace(entry[eq+1:])
			if v != "" {
				if _, exists := byScheme[k]; !exists {
					byScheme[k] = v
				}
			}
			continue
		}
		if fallback == "" {
			fallback = entry
		}
	}

	pick := func(schemeKey, defaultProxyScheme string) (string, string, bool) {
		if v, ok := byScheme[schemeKey]; ok {
			return v, defaultProxyScheme, true
		}
		return "", "", false
	}

	targetScheme := strings.ToLower(target.Scheme)
	var raw, defScheme string
	var ok bool
	switch targetScheme {
	case "http", "ws":
		if raw, defScheme, ok = pick("http", "http"); !ok {
			if fallback != "" {
				raw, defScheme, ok = fallback, "http", true
			} else if raw, defScheme, ok = pick("socks", "socks5"); !ok {
				raw, defScheme, ok = pick("socks5", "socks5")
			}
		}
	case "https", "wss":
		if raw, defScheme, ok = pick("https", "http"); !ok {
			if fallback != "" {
				raw, defScheme, ok = fallback, "http", true
			} else if raw, defScheme, ok = pick("socks", "socks5"); !ok {
				raw, defScheme, ok = pick("socks5", "socks5")
			}
		}
	default:
		if raw, defScheme, ok = pick(targetScheme, "http"); !ok {
			if fallback != "" {
				raw, defScheme, ok = fallback, "http", true
			} else if raw, defScheme, ok = pick("socks", "socks5"); !ok {
				raw, defScheme, ok = pick("socks5", "socks5")
			}
		}
	}

	if !ok || raw == "" {
		return nil, nil
	}
	return parseProxyURL(raw, defScheme)
}

// desktopProxyConfig holds parsed static proxy settings from a desktop
// environment (GNOME gsettings or KDE kioslaverc).
type desktopProxyConfig struct {
	enabled           bool
	httpHost          string
	httpPort          int
	httpUser          string
	httpPass          string
	httpAuth          bool
	httpsHost         string
	httpsPort         int
	socksHost         string
	socksPort         int
	ignoreHosts       []string
	reversedException bool
}

func (c *desktopProxyConfig) resolve(target *url.URL) (*url.URL, error) {
	if c == nil || !c.enabled || target == nil {
		return nil, nil
	}
	matched := matchBypass(target, c.ignoreHosts)
	if c.reversedException {
		if !matched {
			return nil, nil
		}
	} else if matched {
		return nil, nil
	}

	switch strings.ToLower(target.Scheme) {
	case "http", "ws":
		if c.httpHost != "" {
			u, err := formatHostPortProxy("http", c.httpHost, c.httpPort)
			if err != nil || u == nil {
				return u, err
			}
			if c.httpAuth && c.httpUser != "" && u.User == nil {
				u.User = url.UserPassword(c.httpUser, c.httpPass)
			}
			return u, nil
		}
		if c.socksHost != "" {
			return formatHostPortProxy("socks5", c.socksHost, c.socksPort)
		}
	case "https", "wss":
		if c.httpsHost != "" {
			return formatHostPortProxy("http", c.httpsHost, c.httpsPort)
		}
		if c.socksHost != "" {
			return formatHostPortProxy("socks5", c.socksHost, c.socksPort)
		}
	default:
		if c.socksHost != "" {
			return formatHostPortProxy("socks5", c.socksHost, c.socksPort)
		}
	}
	return nil, nil
}

// parseGSettingsProxy parses the output of
// `gsettings list-recursively org.gnome.system.proxy`.
func parseGSettingsProxy(output string) desktopProxyConfig {
	var cfg desktopProxyConfig
	var mode string
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		schema, rest, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		key, val, ok := strings.Cut(strings.TrimSpace(rest), " ")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)

		switch schema {
		case "org.gnome.system.proxy":
			switch key {
			case "mode":
				mode = unquoteGVariant(val)
			case "ignore-hosts":
				cfg.ignoreHosts = parseGVariantStringArray(val)
			}
		case "org.gnome.system.proxy.http":
			switch key {
			case "host":
				cfg.httpHost = unquoteGVariant(val)
			case "port":
				cfg.httpPort, _ = strconv.Atoi(val)
			case "use-authentication":
				cfg.httpAuth = val == "true"
			case "authentication-user":
				cfg.httpUser = unquoteGVariant(val)
			case "authentication-password":
				cfg.httpPass = unquoteGVariant(val)
			}
		case "org.gnome.system.proxy.https":
			switch key {
			case "host":
				cfg.httpsHost = unquoteGVariant(val)
			case "port":
				cfg.httpsPort, _ = strconv.Atoi(val)
			}
		case "org.gnome.system.proxy.socks":
			switch key {
			case "host":
				cfg.socksHost = unquoteGVariant(val)
			case "port":
				cfg.socksPort, _ = strconv.Atoi(val)
			}
		}
	}
	cfg.enabled = strings.EqualFold(mode, "manual")
	return cfg
}

func unquoteGVariant(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseGVariantStringArray(s string) []string {
	s = strings.TrimSpace(s)
	// Strip optional GVariant type annotation such as "@as []".
	if idx := strings.IndexByte(s, '['); idx >= 0 {
		s = s[idx:]
	}
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if item := unquoteGVariant(p); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// parseKioslavercProxy parses KDE's kioslaverc INI file content.
func parseKioslavercProxy(content string) desktopProxyConfig {
	var cfg desktopProxyConfig
	inSection := false
	proxyType := 0

	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := strings.TrimSpace(line[1 : len(line)-1])
			inSection = strings.EqualFold(section, "Proxy Settings")
			continue
		}
		if !inSection {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "ProxyType":
			proxyType, _ = strconv.Atoi(v)
		case "httpProxy":
			cfg.httpHost, cfg.httpPort = parseKDEProxyValue(v)
		case "httpsProxy":
			cfg.httpsHost, cfg.httpsPort = parseKDEProxyValue(v)
		case "socksProxy":
			cfg.socksHost, cfg.socksPort = parseKDEProxyValue(v)
		case "NoProxyFor":
			cfg.ignoreHosts = splitBypass(v)
		case "ReversedException":
			cfg.reversedException = strings.EqualFold(v, "true")
		}
	}
	// ProxyType 1 = manual proxy configuration in KDE KIO.
	cfg.enabled = proxyType == 1
	return cfg
}

// parseKDEProxyValue parses KDE's proxy format, which may separate host and
// port with whitespace ("http://127.0.0.1 8080") or a colon ("http://127.0.0.1:8080").
func parseKDEProxyValue(v string) (string, int) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", 0
	}
	fields := strings.Fields(v)
	if len(fields) == 2 {
		if p, err := strconv.Atoi(fields[1]); err == nil && p > 0 {
			return fields[0], p
		}
	}
	return v, 0
}
