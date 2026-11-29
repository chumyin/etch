//go:build linux && !android && (amd64 || arm64)

package gl

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The functions of libepoxy and GL this package calls.
var (
	loadOnce sync.Once
	errLoad  error

	currentGDKContext func() uintptr // gdk_gl_context_get_current, when GDK is loaded

	// GTK's functions of a GtkGLArea's context, when GTK is loaded
	// (MakeAreaCurrent).
	gdkClearCurrent    func()                     // gdk_gl_context_clear_current
	gtkAreaContext     func(area uintptr) uintptr // gtk_gl_area_get_context
	gtkAreaMakeCurrent func(area uintptr)         // gtk_gl_area_make_current
	gtkAreaAttach      func(area uintptr)         // gtk_gl_area_attach_buffers

	glGetString            func(name uint32) uintptr
	glGetError             func() uint32
	glGetIntegerv          func(name uint32, data *int32)
	glGenTextures          func(n int32, out *uint32)
	glBindTexture          func(target, texture uint32)
	glActiveTexture        func(unit uint32)
	glTexImage2D           func(target uint32, level, internalFormat, w, h, border int32, format, typ uint32, pix unsafe.Pointer)
	glTexSubImage2D        func(target uint32, level, x, y, w, h int32, format, typ uint32, pix unsafe.Pointer)
	glTexParameteri        func(target, name uint32, v int32)
	glDeleteTextures       func(n int32, textures *uint32)
	glPixelStorei          func(name uint32, v int32)
	glDisable              func(cap uint32)
	glGenFramebuffers      func(n int32, out *uint32)
	glBindFramebuffer      func(target, fb uint32)
	glFramebufferTexture2D func(target, attachment, texTarget, texture uint32, level int32)
	glBlitFramebuffer      func(sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1 int32, mask, filter uint32)
)

func load() error {
	loadOnce.Do(func() {
		lib, err := purego.Dlopen("libepoxy.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			errLoad = fmt.Errorf("gl: cannot load libepoxy: %w", err)
			return
		}
		var missing []string
		// libepoxy exports a pointer for each GL function, to a stub that
		// finds the function of the current context when first called.
		gl := func(f any, name string) {
			sym, err := purego.Dlsym(lib, "epoxy_"+name)
			if err != nil || sym == 0 {
				missing = append(missing, name)
				return
			}
			purego.RegisterFunc(f, **(**uintptr)(unsafe.Pointer(&sym)))
		}
		gl(&glGetString, "glGetString")
		gl(&glGetError, "glGetError")
		gl(&glGetIntegerv, "glGetIntegerv")
		gl(&glGenTextures, "glGenTextures")
		gl(&glBindTexture, "glBindTexture")
		gl(&glActiveTexture, "glActiveTexture")
		gl(&glTexImage2D, "glTexImage2D")
		gl(&glTexSubImage2D, "glTexSubImage2D")
		gl(&glTexParameteri, "glTexParameteri")
		gl(&glDeleteTextures, "glDeleteTextures")
		gl(&glPixelStorei, "glPixelStorei")
		gl(&glDisable, "glDisable")
		gl(&glGenFramebuffers, "glGenFramebuffers")
		gl(&glBindFramebuffer, "glBindFramebuffer")
		gl(&glFramebufferTexture2D, "glFramebufferTexture2D")
		gl(&glBlitFramebuffer, "glBlitFramebuffer")
		if len(missing) > 0 {
			errLoad = fmt.Errorf("gl: libepoxy lacks %s", strings.Join(missing, ", "))
			return
		}
		direct(lib)
		// GDK is loaded in apps, where its context tells when GTK
		// realized the area again; tests make contexts of their own.
		if sym, err := purego.Dlsym(purego.RTLD_DEFAULT, "gdk_gl_context_get_current"); err == nil && sym != 0 {
			purego.RegisterFunc(&currentGDKContext, sym)
		}
		gtk := map[string]any{
			"gdk_gl_context_clear_current": &gdkClearCurrent, "gtk_gl_area_get_context": &gtkAreaContext,
			"gtk_gl_area_make_current": &gtkAreaMakeCurrent, "gtk_gl_area_attach_buffers": &gtkAreaAttach,
		}
		for name, f := range gtk {
			sym, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
			if err != nil || sym == 0 {
				gdkClearCurrent = nil // all or none
				break
			}
			purego.RegisterFunc(f, sym)
		}
	})
	return errLoad
}

// direct binds hot GL functions via purego.SyscallN through libepoxy's
// pointers so per-call reflection is skipped.
func direct(lib uintptr) {
	ptr := func(name string) *uintptr {
		sym, err := purego.Dlsym(lib, "epoxy_"+name)
		if err != nil || sym == 0 {
			return nil
		}
		return *(**uintptr)(unsafe.Pointer(&sym))
	}
	if p := ptr("glActiveTexture"); p != nil {
		glActiveTexture = func(unit uint32) { purego.SyscallN(*p, uintptr(unit)) }
	}
	if p := ptr("glBindTexture"); p != nil {
		glBindTexture = func(target, texture uint32) { purego.SyscallN(*p, uintptr(target), uintptr(texture)) }
	}
	if p := ptr("glDisable"); p != nil {
		glDisable = func(c uint32) { purego.SyscallN(*p, uintptr(c)) }
	}
}

// MakeAreaCurrent makes the context of a GtkGLArea current again, with the
// area's framebuffer bound, when it no longer is during the area's render
// signal, and reports whether OpenGL has a current context after. GTK
// makes the area's context current before the signal, but what a frame
// runs before it draws, as a window that a button's action creates, shows
// or hides, can leave another context current, or none: GDK's
// gdk_window_hide clears the current context of the window it hides, and
// disposing a context makes EGL's current one none. GDK remembers the
// context it last made current and does nothing when asked for it again,
// so the area's context is made current again past that memory: cleared
// first, then made current.
func MakeAreaCurrent(area uintptr) bool {
	if load() != nil {
		return false
	}
	if area == 0 || gdkClearCurrent == nil || currentGDKContext == nil {
		return hasContext()
	}
	ctx, has := gtkAreaContext(area), hasContext()
	if !needsRestore(ctx, currentGDKContext(), has) {
		return has
	}
	gdkClearCurrent()
	gtkAreaMakeCurrent(area)
	gtkAreaAttach(area)
	return hasContext()
}

// needsRestore reports whether the context of a GtkGLArea, area, must be
// made current again before drawing into the area: GDK has another
// context current, current, or OpenGL none at all, has false, whatever
// GDK thinks. An area without a context has none to make current.
func needsRestore(area, current uintptr, has bool) bool {
	return area != 0 && (current != area || !has)
}

func currentContext() uintptr {
	if currentGDKContext == nil {
		return 0
	}
	return currentGDKContext()
}

// hasContext reports whether a context is current, which GDK may think one
// is when OpenGL does not: libepoxy aborts the first call of most GL
// functions without one. glGetString it finds without.
func hasContext() bool { return glGetString(glVersion) != 0 }
