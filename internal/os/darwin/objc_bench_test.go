//go:build darwin && !ios

package darwin

import (
	"testing"

	"github.com/ebitengine/purego/objc"
)

// BenchmarkObjCPrimitives measures real macOS Objective-C / CoreFoundation FFI
// overhead without creating windows or running NSApp: autorelease pools,
// cached vs newly allocated NSString instances, cached vs dynamic selectors,
// and bundle metadata reads.
func BenchmarkObjCPrimitives(b *testing.B) {
	load()

	b.Run("withPool", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			withPool(func() {})
		}
	})

	b.Run("cachedNSString", func(b *testing.B) {
		_ = cachedNSString("NSDefaultRunLoopMode")
		var got id
		b.ReportAllocs()
		for b.Loop() {
			got = cachedNSString("NSDefaultRunLoopMode")
		}
		if got == 0 {
			b.Fatal("cachedNSString returned nil")
		}
	})

	b.Run("allocNSString", func(b *testing.B) {
		var got id
		b.ReportAllocs()
		for b.Loop() {
			withPool(func() {
				got = nsString("NSDefaultRunLoopMode")
			})
		}
		if got == 0 {
			b.Fatal("nsString returned nil")
		}
	})

	b.Run("cachedSEL", func(b *testing.B) {
		_ = sel("mainWindow")
		var s objc.SEL
		b.ReportAllocs()
		for b.Loop() {
			s = sel("mainWindow")
		}
		if s == 0 {
			b.Fatal("sel returned 0")
		}
	})

	b.Run("registerSEL", func(b *testing.B) {
		var s objc.SEL
		b.ReportAllocs()
		for b.Loop() {
			s = objc.RegisterName("mainWindow")
		}
		if s == 0 {
			b.Fatal("RegisterName returned 0")
		}
	})

	b.Run("packageLookup", func(b *testing.B) {
		var pkg platformInfoSink
		b.ReportAllocs()
		for b.Loop() {
			info, ok := appController{}.Package()
			pkg.ok = ok
			pkg.len = len(info.Name)
		}
		_ = pkg
	})
}

type platformInfoSink struct {
	ok  bool
	len int
}
