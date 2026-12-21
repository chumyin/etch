//go:build darwin && !ios

package darwin

import (
	"testing"

	"ekesti.dev/etch/internal/os/driver"
)

func TestGlassStyleForCompositorMaterial(t *testing.T) {
	if st, ok := glassStyleForCompositorMaterial(driver.CompositorMaterialGlassRegular); !ok || st != glassStyleRegular {
		t.Fatalf("GlassRegular = (%d, %v), want (%d, true)", st, ok, glassStyleRegular)
	}
	if st, ok := glassStyleForCompositorMaterial(driver.CompositorMaterialGlassClear); !ok || st != glassStyleClear {
		t.Fatalf("GlassClear = (%d, %v), want (%d, true)", st, ok, glassStyleClear)
	}
	if _, ok := glassStyleForCompositorMaterial(driver.CompositorMaterialNone); ok {
		t.Fatal("CompositorMaterialNone unexpectedly mapped to a glass style")
	}
}

func TestGlassSelectorGuardsDefensive(t *testing.T) {
	load()

	// Nil id must return false cleanly without calling ObjC.
	if applyGlassStyle(0, glassStyleRegular) {
		t.Fatal("applyGlassStyle(0, ...) returned true")
	}
	if applyGlassCornerRadius(0, 12) {
		t.Fatal("applyGlassCornerRadius(0, ...) returned true")
	}
	if applyGlassTint(0, nil) {
		t.Fatal("applyGlassTint(0, ...) returned true")
	}
	if applyGlassInteractive(0, true) {
		t.Fatal("applyGlassInteractive(0, ...) returned true")
	}
	if configureGlassEffectView(0, driver.CompositorMaterialGlassClear, driver.CompositorFlagGlassInteractive, 12, nil) {
		t.Fatal("configureGlassEffectView(0, ...) returned true")
	}

	// Plain NSObject responds to none of the NSGlassEffectView selectors;
	// plain NSView responds to none of setStyle:/setTintColor:/interactive.
	withPool(func() {
		obj := alloc("NSObject")
		defer release(obj)

		if applyGlassStyle(obj, glassStyleClear) {
			t.Fatal("NSObject unexpectedly responded to setStyle:")
		}
		if applyGlassCornerRadius(obj, 12) {
			t.Fatal("NSObject unexpectedly responded to setCornerRadius:")
		}
		if applyGlassTint(obj, &driver.Color{R: 10, G: 20, B: 30, A: 128}) {
			t.Fatal("NSObject unexpectedly responded to setTintColor:")
		}
		if applyGlassInteractive(obj, true) {
			t.Fatal("NSObject unexpectedly responded to interactive selector")
		}

		plain := msgInitRect(send(class("NSView"), "alloc"), sel("initWithFrame:"), NSRect{Size: NSSize{100, 40}})
		defer release(plain)

		if applyGlassStyle(plain, glassStyleClear) {
			t.Fatal("plain NSView unexpectedly responded to setStyle:")
		}
		if applyGlassTint(plain, &driver.Color{R: 10, G: 20, B: 30, A: 128}) {
			t.Fatal("plain NSView unexpectedly responded to setTintColor:")
		}
		if applyGlassInteractive(plain, true) {
			t.Fatal("plain NSView unexpectedly responded to interactive selector")
		}
	})
}

func TestWindowSetVibrancyInteractiveWithoutEffect(t *testing.T) {
	w := &window{}
	w.SetVibrancyInteractive(true)
	if !w.glassInteractive {
		t.Fatal("glassInteractive = false, want true")
	}
	// Non-glass effect must not trigger ObjC glass selectors.
	w.effect = 1
	w.glass = false
	w.SetVibrancyInteractive(false)
	if w.glassInteractive {
		t.Fatal("glassInteractive = true, want false")
	}
}

func TestNSGlassEffectViewLiveRuntime(t *testing.T) {
	if !GlassSupported() {
		t.Skip("NSGlassEffectView requires macOS 26+")
	}
	load()

	withPool(func() {
		v := msgInitRect(send(class("NSGlassEffectView"), "alloc"), sel("initWithFrame:"), NSRect{Size: NSSize{200, 80}})
		if v == 0 {
			t.Fatal("NSGlassEffectView initWithFrame: returned nil")
		}
		defer release(v)

		if !applyGlassStyle(v, glassStyleClear) {
			t.Fatal("applyGlassStyle(Clear) returned false on NSGlassEffectView")
		}
		if got := uintptr(sendInt(v, "style")); got != glassStyleClear {
			t.Fatalf("NSGlassEffectView.style = %d, want %d (Clear)", got, glassStyleClear)
		}
		if !applyGlassStyle(v, glassStyleRegular) {
			t.Fatal("applyGlassStyle(Regular) returned false on NSGlassEffectView")
		}
		if got := uintptr(sendInt(v, "style")); got != glassStyleRegular {
			t.Fatalf("NSGlassEffectView.style = %d, want %d (Regular)", got, glassStyleRegular)
		}

		if !applyGlassCornerRadius(v, 18) {
			t.Fatal("applyGlassCornerRadius returned false on NSGlassEffectView")
		}
		if got := msgFloat(v, sel("cornerRadius")); got != 18 {
			t.Fatalf("NSGlassEffectView.cornerRadius = %v, want 18", got)
		}

		tint := driver.Color{R: 32, G: 96, B: 192, A: 180}
		if !applyGlassTint(v, &tint) {
			t.Fatal("applyGlassTint returned false on NSGlassEffectView")
		}
		if send(v, "tintColor") == 0 {
			t.Fatal("NSGlassEffectView.tintColor was nil after setting tint")
		}
		if !applyGlassTint(v, nil) {
			t.Fatal("applyGlassTint(nil) returned false on NSGlassEffectView")
		}
		if send(v, "tintColor") != 0 {
			t.Fatal("NSGlassEffectView.tintColor was non-nil after clearing tint")
		}

		if applyGlassInteractive(v, true) {
			got := false
			if respondsTo(v, "effectIsInteractive") {
				got = sendBool(v, "effectIsInteractive")
			} else if respondsTo(v, "_effectIsInteractive") {
				got = sendBool(v, "_effectIsInteractive")
			}
			if !got {
				t.Fatal("NSGlassEffectView interactive = false after enabling")
			}
			if !applyGlassInteractive(v, false) {
				t.Fatal("applyGlassInteractive(false) returned false")
			}
			if respondsTo(v, "effectIsInteractive") && sendBool(v, "effectIsInteractive") {
				t.Fatal("NSGlassEffectView effectIsInteractive = true after disabling")
			}
		}

		if !configureGlassEffectView(v, driver.CompositorMaterialGlassClear, driver.CompositorFlagGlassInteractive, 14, &tint) {
			t.Fatal("configureGlassEffectView returned false")
		}
		if got := uintptr(sendInt(v, "style")); got != glassStyleClear {
			t.Fatalf("configured style = %d, want %d (Clear)", got, glassStyleClear)
		}
		if got := msgFloat(v, sel("cornerRadius")); got != 14 {
			t.Fatalf("configured cornerRadius = %v, want 14", got)
		}
	})
}
