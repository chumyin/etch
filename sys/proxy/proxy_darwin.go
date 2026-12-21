//go:build darwin && !ios

package proxy

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCFStringEncodingUTF8 = 0x08000100
	kCFNumberSInt64Type   = 4
)

type darwinCF struct {
	ready bool

	cfNetworkCopySystemProxySettings func() uintptr
	cfRelease                        func(cf uintptr)
	cfGetTypeID                      func(cf uintptr) uintptr
	cfDictionaryGetTypeID            func() uintptr
	cfDictionaryGetValue             func(dict, key uintptr) uintptr
	cfStringGetTypeID                func() uintptr
	cfStringGetLength                func(str uintptr) int
	cfStringGetMaximumSizeForEnc     func(length int, encoding uint32) int
	cfStringGetCString               func(str uintptr, buf *byte, bufSize int, encoding uint32) uint8
	cfNumberGetTypeID                func() uintptr
	cfNumberGetValue                 func(num uintptr, typ int, valuePtr unsafe.Pointer) uint8
	cfBooleanGetTypeID               func() uintptr
	cfBooleanGetValue                func(b uintptr) uint8
	cfArrayGetTypeID                 func() uintptr
	cfArrayGetCount                  func(arr uintptr) int
	cfArrayGetValueAtIndex           func(arr uintptr, idx int) uintptr

	dictTypeID    uintptr
	stringTypeID  uintptr
	numberTypeID  uintptr
	booleanTypeID uintptr
	arrayTypeID   uintptr

	kHTTPEnable             uintptr
	kHTTPProxy              uintptr
	kHTTPPort               uintptr
	kHTTPSEnable            uintptr
	kHTTPSProxy             uintptr
	kHTTPSPort              uintptr
	kSOCKSEnable            uintptr
	kSOCKSProxy             uintptr
	kSOCKSPort              uintptr
	kExceptionsList         uintptr
	kExcludeSimpleHostnames uintptr
}

var (
	cfOnce sync.Once
	cf     darwinCF
)

func loadDarwinCF() *darwinCF {
	cfOnce.Do(func() {
		libCF, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			return
		}
		libCFNet, err := purego.Dlopen("/System/Library/Frameworks/CFNetwork.framework/CFNetwork", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			return
		}

		// Verify required symbols exist before registering.
		for _, sym := range []struct {
			lib  uintptr
			name string
		}{
			{libCFNet, "CFNetworkCopySystemProxySettings"},
			{libCF, "CFRelease"},
			{libCF, "CFGetTypeID"},
			{libCF, "CFDictionaryGetTypeID"},
			{libCF, "CFDictionaryGetValue"},
			{libCF, "CFStringGetTypeID"},
			{libCF, "CFStringGetLength"},
			{libCF, "CFStringGetMaximumSizeForEncoding"},
			{libCF, "CFStringGetCString"},
			{libCF, "CFNumberGetTypeID"},
			{libCF, "CFNumberGetValue"},
			{libCF, "CFBooleanGetTypeID"},
			{libCF, "CFBooleanGetValue"},
			{libCF, "CFArrayGetTypeID"},
			{libCF, "CFArrayGetCount"},
			{libCF, "CFArrayGetValueAtIndex"},
		} {
			if addr, err := purego.Dlsym(sym.lib, sym.name); err != nil || addr == 0 {
				return
			}
		}

		purego.RegisterLibFunc(&cf.cfNetworkCopySystemProxySettings, libCFNet, "CFNetworkCopySystemProxySettings")
		purego.RegisterLibFunc(&cf.cfRelease, libCF, "CFRelease")
		purego.RegisterLibFunc(&cf.cfGetTypeID, libCF, "CFGetTypeID")
		purego.RegisterLibFunc(&cf.cfDictionaryGetTypeID, libCF, "CFDictionaryGetTypeID")
		purego.RegisterLibFunc(&cf.cfDictionaryGetValue, libCF, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&cf.cfStringGetTypeID, libCF, "CFStringGetTypeID")
		purego.RegisterLibFunc(&cf.cfStringGetLength, libCF, "CFStringGetLength")
		purego.RegisterLibFunc(&cf.cfStringGetMaximumSizeForEnc, libCF, "CFStringGetMaximumSizeForEncoding")
		purego.RegisterLibFunc(&cf.cfStringGetCString, libCF, "CFStringGetCString")
		purego.RegisterLibFunc(&cf.cfNumberGetTypeID, libCF, "CFNumberGetTypeID")
		purego.RegisterLibFunc(&cf.cfNumberGetValue, libCF, "CFNumberGetValue")
		purego.RegisterLibFunc(&cf.cfBooleanGetTypeID, libCF, "CFBooleanGetTypeID")
		purego.RegisterLibFunc(&cf.cfBooleanGetValue, libCF, "CFBooleanGetValue")
		purego.RegisterLibFunc(&cf.cfArrayGetTypeID, libCF, "CFArrayGetTypeID")
		purego.RegisterLibFunc(&cf.cfArrayGetCount, libCF, "CFArrayGetCount")
		purego.RegisterLibFunc(&cf.cfArrayGetValueAtIndex, libCF, "CFArrayGetValueAtIndex")

		cf.dictTypeID = cf.cfDictionaryGetTypeID()
		cf.stringTypeID = cf.cfStringGetTypeID()
		cf.numberTypeID = cf.cfNumberGetTypeID()
		cf.booleanTypeID = cf.cfBooleanGetTypeID()
		cf.arrayTypeID = cf.cfArrayGetTypeID()

		cf.kHTTPEnable = constCFString(libCFNet, "kCFNetworkProxiesHTTPEnable")
		cf.kHTTPProxy = constCFString(libCFNet, "kCFNetworkProxiesHTTPProxy")
		cf.kHTTPPort = constCFString(libCFNet, "kCFNetworkProxiesHTTPPort")
		cf.kHTTPSEnable = constCFString(libCFNet, "kCFNetworkProxiesHTTPSEnable")
		cf.kHTTPSProxy = constCFString(libCFNet, "kCFNetworkProxiesHTTPSProxy")
		cf.kHTTPSPort = constCFString(libCFNet, "kCFNetworkProxiesHTTPSPort")
		cf.kSOCKSEnable = constCFString(libCFNet, "kCFNetworkProxiesSOCKSEnable")
		cf.kSOCKSProxy = constCFString(libCFNet, "kCFNetworkProxiesSOCKSProxy")
		cf.kSOCKSPort = constCFString(libCFNet, "kCFNetworkProxiesSOCKSPort")
		cf.kExceptionsList = constCFString(libCFNet, "kCFNetworkProxiesExceptionsList")
		cf.kExcludeSimpleHostnames = constCFString(libCFNet, "kCFNetworkProxiesExcludeSimpleHostnames")

		cf.ready = true
	})
	if !cf.ready {
		return nil
	}
	return &cf
}

func constCFString(lib uintptr, name string) uintptr {
	p, err := purego.Dlsym(lib, name)
	if err != nil || p == 0 {
		return 0
	}
	return **(**uintptr)(unsafe.Pointer(&p))
}

func resolveSystem(ctx context.Context, target *url.URL) (*url.URL, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := loadDarwinCF()
	if c == nil {
		return nil, nil
	}

	dict := c.cfNetworkCopySystemProxySettings()
	if dict == 0 {
		return nil, nil
	}
	defer c.cfRelease(dict)

	if c.cfGetTypeID(dict) != c.dictTypeID {
		return nil, nil
	}

	if c.dictBool(dict, c.kExcludeSimpleHostnames) && isSimpleHostname(target.Hostname()) {
		return nil, nil
	}
	if exceptions := c.dictStringArray(dict, c.kExceptionsList); len(exceptions) > 0 {
		if matchBypass(target, exceptions) {
			return nil, nil
		}
	}

	switch strings.ToLower(target.Scheme) {
	case "http", "ws":
		if c.dictBool(dict, c.kHTTPEnable) {
			if host := c.dictString(dict, c.kHTTPProxy); host != "" {
				port, _ := c.dictInt(dict, c.kHTTPPort)
				return formatHostPortProxy("http", host, port)
			}
		}
		if c.dictBool(dict, c.kSOCKSEnable) {
			if host := c.dictString(dict, c.kSOCKSProxy); host != "" {
				port, _ := c.dictInt(dict, c.kSOCKSPort)
				return formatHostPortProxy("socks5", host, port)
			}
		}
	case "https", "wss":
		if c.dictBool(dict, c.kHTTPSEnable) {
			if host := c.dictString(dict, c.kHTTPSProxy); host != "" {
				port, _ := c.dictInt(dict, c.kHTTPSPort)
				return formatHostPortProxy("http", host, port)
			}
		}
		if c.dictBool(dict, c.kSOCKSEnable) {
			if host := c.dictString(dict, c.kSOCKSProxy); host != "" {
				port, _ := c.dictInt(dict, c.kSOCKSPort)
				return formatHostPortProxy("socks5", host, port)
			}
		}
	default:
		if c.dictBool(dict, c.kSOCKSEnable) {
			if host := c.dictString(dict, c.kSOCKSProxy); host != "" {
				port, _ := c.dictInt(dict, c.kSOCKSPort)
				return formatHostPortProxy("socks5", host, port)
			}
		}
	}

	return nil, nil
}

func (c *darwinCF) dictValue(dict, key uintptr) uintptr {
	if dict == 0 || key == 0 {
		return 0
	}
	return c.cfDictionaryGetValue(dict, key)
}

func (c *darwinCF) dictBool(dict, key uintptr) bool {
	v := c.dictValue(dict, key)
	if v == 0 {
		return false
	}
	switch c.cfGetTypeID(v) {
	case c.booleanTypeID:
		return c.cfBooleanGetValue(v) != 0
	case c.numberTypeID:
		var n int64
		if c.cfNumberGetValue(v, kCFNumberSInt64Type, unsafe.Pointer(&n)) != 0 {
			return n != 0
		}
	}
	return false
}

func (c *darwinCF) dictInt(dict, key uintptr) (int, bool) {
	v := c.dictValue(dict, key)
	if v == 0 || c.cfGetTypeID(v) != c.numberTypeID {
		return 0, false
	}
	var n int64
	if c.cfNumberGetValue(v, kCFNumberSInt64Type, unsafe.Pointer(&n)) == 0 {
		return 0, false
	}
	return int(n), true
}

func (c *darwinCF) cfToString(v uintptr) string {
	if v == 0 || c.cfGetTypeID(v) != c.stringTypeID {
		return ""
	}
	n := c.cfStringGetLength(v)
	if n <= 0 {
		return ""
	}
	maxSize := c.cfStringGetMaximumSizeForEnc(n, kCFStringEncodingUTF8) + 1
	if maxSize <= 1 {
		return ""
	}
	buf := make([]byte, maxSize)
	if c.cfStringGetCString(v, &buf[0], maxSize, kCFStringEncodingUTF8) == 0 {
		return ""
	}
	if idx := bytes.IndexByte(buf, 0); idx >= 0 {
		buf = buf[:idx]
	}
	return string(buf)
}

func (c *darwinCF) dictString(dict, key uintptr) string {
	return c.cfToString(c.dictValue(dict, key))
}

func (c *darwinCF) dictStringArray(dict, key uintptr) []string {
	arr := c.dictValue(dict, key)
	if arr == 0 || c.cfGetTypeID(arr) != c.arrayTypeID {
		return nil
	}
	count := c.cfArrayGetCount(arr)
	if count <= 0 {
		return nil
	}
	out := make([]string, 0, count)
	for i := 0; i < count; i++ {
		elem := c.cfArrayGetValueAtIndex(arr, i)
		if s := c.cfToString(elem); s != "" {
			out = append(out, s)
		}
	}
	return out
}
