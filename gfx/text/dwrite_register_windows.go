//go:build windows && (amd64 || arm64)

package text

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

func (e *dwrite) register(data []byte, family string) error {
	e.long = nil
	if e.factory5 == 0 {
		return errors.New("etch: adding fonts needs Windows 10 version 1703 or later")
	}
	if len(data) == 0 {
		return errors.New("etch: no font data")
	}
	if e.loader == 0 {
		var loader uintptr
		if hr := call(e.factory5, factory5CreateInMemoryFontFileLoader, uintptr(unsafe.Pointer(&loader))); failed(hr) {
			return fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
		}
		if hr := call(e.factory, factoryRegisterFontFileLoader, loader); failed(hr) {
			release(loader)
			return fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
		}
		e.loader = loader
	}
	// With an owner, the loader keeps a pointer to the data rather than
	// a copy of it (fontData).
	owner := keepFontData(data)
	var file uintptr
	if hr := call(e.loader, loaderCreateInMemoryFontFileReference, e.factory, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), owner, uintptr(unsafe.Pointer(&file))); failed(hr) {
		return fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
	}
	set, err := e.fileSet(file)
	if err != nil {
		release(file)
		return err
	}
	var names []string
	if one, err := e.collectionOf(set); err == nil {
		names = familyNames(one)
		release(one)
	}
	if len(names) == 0 {
		release(set)
		release(file)
		return errors.New("etch: cannot add font: not a font DirectWrite reads")
	}
	// A family the app gives holds only the files registered under it, as
	// on macOS: their faces again, under it rather than their own family,
	// unless it is their own (#1224).
	font := appFont{file: file, names: names, gave: names}
	alias := names[0]
	if family != "" {
		font.gave = []string{family}
	}
	if family != "" && !strings.EqualFold(family, names[0]) {
		alias = family
		if a, ok := e.aliases[strings.ToLower(family)]; ok {
			alias = a
		}
		if font.given = givenFaces(set, alias); len(font.given) == 0 {
			release(set)
			release(file)
			return errors.New("etch: cannot add font under another family name")
		}
	}
	release(set)
	coll, err := e.newCollection(append(e.app, font))
	if err != nil {
		for _, f := range font.given {
			release(f.ref)
		}
		release(file)
		return err
	}
	e.app = append(e.app, font)
	release(e.custom)
	e.custom = coll
	for _, name := range names {
		e.aliases[strings.ToLower(name)] = name
	}
	if family != "" {
		e.aliases[strings.ToLower(family)] = alias
		// Listed under the name the app gave it, which is the one it uses.
		e.names = append(e.names, family)
	} else {
		e.names = append(e.names, names...)
	}
	for k, f := range e.formats {
		if k.custom {
			release(f)
			delete(e.formats, k)
		}
	}
	for k, f := range e.faces {
		if k.custom {
			release(f.face)
			delete(e.faces, k)
		}
	}
	for _, fb := range e.fallbacks {
		release(fb)
	}
	clear(e.fallbacks)
	clear(e.numbers)
	clear(e.wholes)
	clear(e.wrapFonts)
	return nil
}

// fontData keeps the data of the fonts engines register for the process,
// as the app's fonts last, for their in-memory loaders to read in place:
// without an owner, a loader copies the data, and each engine has a
// loader of its own, as each Tester's has, so a font took its size again
// in every Tester (#1902). The data stays where it is, pinned, and owner
// is the IUnknown each loader holds while it reads it: a COM object of Go
// whose methods are created once (callbacks are never freed), which counts
// its references but never lets go of the data.
var fontData struct {
	mu     sync.Mutex
	pinner runtime.Pinner
	pinned map[*byte]bool
	vtbl   [3]uintptr
	owner  fontOwner
}

type fontOwner struct {
	vtbl *[3]uintptr
	refs atomic.Int64
}

// keepFontData pins data for the process and returns the owner of it to
// give DirectWrite.
func keepFontData(data []byte) uintptr {
	fontData.mu.Lock()
	defer fontData.mu.Unlock()
	if fontData.pinned == nil {
		fontData.pinned = map[*byte]bool{}
		fontData.vtbl = [3]uintptr{
			syscall.NewCallback(fontOwnerQueryInterface),
			syscall.NewCallback(fontOwnerAddRef),
			syscall.NewCallback(fontOwnerRelease),
		}
		fontData.owner.vtbl = &fontData.vtbl
	}
	if p := &data[0]; !fontData.pinned[p] {
		fontData.pinner.Pin(p)
		fontData.pinned[p] = true
	}
	return uintptr(unsafe.Pointer(&fontData.owner))
}

func fontOwnerQueryInterface(this, iid, out uintptr) uintptr {
	if *(*guid)(ptr(iid)) == iidIUnknown {
		fontOwnerAddRef(this)
		*(*uintptr)(ptr(out)) = this
		return 0
	}
	*(*uintptr)(ptr(out)) = 0
	return errNoInterface
}

func fontOwnerAddRef(this uintptr) uintptr {
	return uintptr(uint32((*fontOwner)(ptr(this)).refs.Add(1)))
}

func fontOwnerRelease(this uintptr) uintptr {
	return uintptr(uint32((*fontOwner)(ptr(this)).refs.Add(-1)))
}

// newCollection returns a font collection of the app's fonts.
func (e *dwrite) newCollection(fonts []appFont) (uintptr, error) {
	set, err := e.newFontSet(fonts)
	if err != nil {
		return 0, err
	}
	defer release(set)
	return e.collectionOf(set)
}

// fileSet returns a font set of the faces of a font file.
func (e *dwrite) fileSet(file uintptr) (uintptr, error) {
	var builder, set uintptr
	if hr := call(e.factory5, factory5CreateFontSetBuilder, uintptr(unsafe.Pointer(&builder))); failed(hr) {
		return 0, fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
	}
	defer release(builder)
	if hr := call(builder, builderAddFontFile, file); failed(hr) {
		return 0, fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
	}
	if hr := call(builder, builderCreateFontSet, uintptr(unsafe.Pointer(&set))); failed(hr) {
		return 0, fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
	}
	return set, nil
}

// newFontSet returns a font set of the app's fonts: each under its own
// families, but for those the app gives other fonts, and again under the
// family the app gave it. So a family the app gives holds only the files
// it gave it, and the faces of a family that declare the same weight, as
// Selawik's Light and Semilight, are told apart whichever the app
// registers first (#1224).
func (e *dwrite) newFontSet(fonts []appFont) (uintptr, error) {
	taken := map[string]bool{}
	for _, f := range fonts {
		for _, name := range f.gave {
			taken[strings.ToLower(name)] = true
		}
	}
	var builder, set uintptr
	if hr := call(e.factory5, factory5CreateFontSetBuilder, uintptr(unsafe.Pointer(&builder))); failed(hr) {
		return 0, fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
	}
	defer release(builder)
	var own []givenFace // faces under the own families a font keeps
	defer func() {
		for _, f := range own {
			release(f.ref)
		}
	}()
	add := func(given []givenFace) error {
		for _, f := range given {
			props := make([]dwFontProperty, len(f.props))
			for i, p := range f.props {
				props[i] = dwFontProperty{p.id, &utf16z(p.value)[0], &utf16z(p.locale)[0]}
			}
			hr := call(builder, builderAddFontFaceReference, f.ref, uintptr(unsafe.Pointer(&props[0])), uintptr(len(props)))
			runtime.KeepAlive(props)
			if failed(hr) {
				return fmt.Errorf("etch: cannot add font under another family name (HRESULT %#08x)", uint32(hr))
			}
		}
		return nil
	}
	for _, f := range fonts {
		gave := func(name string) bool {
			return slices.ContainsFunc(f.gave, func(g string) bool { return strings.EqualFold(g, name) })
		}
		keep := slices.DeleteFunc(slices.Clone(f.names), func(name string) bool { return taken[strings.ToLower(name)] && !gave(name) })
		if len(keep) == len(f.names) {
			if hr := call(builder, builderAddFontFile, f.file); failed(hr) {
				return 0, fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
			}
		} else if len(keep) > 0 {
			one, err := e.fileSet(f.file)
			if err != nil {
				return 0, err
			}
			for _, name := range keep {
				faces := givenFaces(one, name)
				own = append(own, faces...)
				if err := add(faces); err != nil {
					release(one)
					return 0, err
				}
			}
			release(one)
		}
		if err := add(f.given); err != nil {
			return 0, err
		}
	}
	if hr := call(builder, builderCreateFontSet, uintptr(unsafe.Pointer(&set))); failed(hr) {
		return 0, fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
	}
	return set, nil
}

// collectionOf returns the font collection of a font set.
func (e *dwrite) collectionOf(set uintptr) (uintptr, error) {
	var coll uintptr
	if hr := call(e.factory5, factory3CreateFontCollectionFromFontSet, set, uintptr(unsafe.Pointer(&coll))); failed(hr) {
		return 0, fmt.Errorf("etch: cannot add font (HRESULT %#08x)", uint32(hr))
	}
	return coll, nil
}

// givenFaces returns the faces of a font set under a family the app gives
// them: each with its own properties, its weight, stretch and style among
// them, but for its family names, which are family.
func givenFaces(set uintptr, family string) []givenFace {
	var out []givenFace
	for i := range uint32(call(set, setGetFontCount)) {
		var ref uintptr
		if failed(call(set, setGetFontFaceReference, uintptr(i), uintptr(unsafe.Pointer(&ref)))) {
			continue
		}
		f := givenFace{ref: ref}
		for id := uint32(propertyWWSFamilyName); id <= propertyTypographicFaceName; id++ {
			switch id {
			case propertyWWSFamilyName, propertyTypographicFamilyName, propertyWin32FamilyName:
				f.props = append(f.props, fontProperty{id, family, "en-us"})
				continue
			}
			var exists int32
			var strs uintptr
			if failed(call(set, setGetPropertyValues, uintptr(i), uintptr(id), uintptr(unsafe.Pointer(&exists)), uintptr(unsafe.Pointer(&strs)))) || strs == 0 {
				continue // as the typographic face name before Windows 10 1709
			}
			for j := range uint32(call(strs, stringsGetCount)) {
				f.props = append(f.props, fontProperty{id,
					localizedString(strs, j, stringsGetStringLength, stringsGetString),
					localizedString(strs, j, stringsGetLocaleNameLength, stringsGetLocaleName)})
			}
			release(strs)
		}
		out = append(out, f)
	}
	return out
}

// appFamilies lists the families of the app's fonts, monospaced when
// their regular font in the app's collection is.
func (e *dwrite) appFamilies() []FontFamily {
	if len(e.names) == 0 {
		return nil
	}
	mono := map[string]bool{} // by the family's own name
	for _, f := range collectionFamilies(e.custom) {
		mono[f.Name] = f.Monospaced
	}
	out := make([]FontFamily, len(e.names))
	for i, name := range e.names {
		out[i] = FontFamily{Name: name, Monospaced: mono[e.aliases[strings.ToLower(name)]]}
	}
	return out
}

// systemFamilies lists the system collection's families, which hold none
// of the app's, monospaced when their regular font IDWriteFont1 (Windows 8
// and later) calls so: DirectWrite's shared factory is thread-safe.
func (e *dwrite) systemFamilies() func() []FontFamily {
	coll := e.system
	if coll == 0 {
		return nil
	}
	call(coll, comAddRef)
	return func() []FontFamily {
		defer release(coll)
		return collectionFamilies(coll)
	}
}

// familyNames returns the English names of a collection's families.
func familyNames(coll uintptr) []string {
	var names []string
	eachFamily(coll, func(fam uintptr, name string) { names = append(names, name) })
	return names
}

// collectionFamilies returns the families of a collection, by their
// English names.
func collectionFamilies(coll uintptr) []FontFamily {
	var out []FontFamily
	eachFamily(coll, func(fam uintptr, name string) {
		out = append(out, FontFamily{Name: name, Monospaced: monospaced(fam)})
	})
	return out
}

// eachFamily calls fn with each family of a collection and its English
// name.
func eachFamily(coll uintptr, fn func(fam uintptr, name string)) {
	if coll == 0 {
		return
	}
	n := uint32(call(coll, collectionGetFontFamilyCount))
	for i := range n {
		var fam, strs uintptr
		if failed(call(coll, collectionGetFontFamily, uintptr(i), uintptr(unsafe.Pointer(&fam)))) {
			continue
		}
		if !failed(call(fam, familyGetFamilyNames, uintptr(unsafe.Pointer(&strs)))) {
			if name := englishName(strs); name != "" {
				fn(fam, name)
			}
			release(strs)
		}
		release(fam)
	}
}

// monospaced reports whether a family's regular font is monospaced.
func monospaced(fam uintptr) bool {
	var font uintptr
	if failed(call(fam, familyGetFirstMatchingFont, 400, fontStretchNormal, dwStyle(false), uintptr(unsafe.Pointer(&font)))) {
		return false
	}
	defer release(font)
	font1 := queryInterface(font, &iidIDWriteFont1)
	if font1 == 0 {
		return false
	}
	defer release(font1)
	return call(font1, font1IsMonospacedFont) != 0
}

// englishName returns the English name of localized strings, or their
// first.
func englishName(strs uintptr) string {
	var index uint32
	var exists int32
	en := utf16z("en-us")
	call(strs, stringsFindLocaleName, uintptr(unsafe.Pointer(&en[0])), uintptr(unsafe.Pointer(&index)), uintptr(unsafe.Pointer(&exists)))
	if exists == 0 {
		index = 0
	}
	return localizedString(strs, index, stringsGetStringLength, stringsGetString)
}

// localizedString returns a string of localized strings, or its locale
// name, by the methods of its length and of it.
func localizedString(strs uintptr, index uint32, length, get int) string {
	var n uint32
	if failed(call(strs, length, uintptr(index), uintptr(unsafe.Pointer(&n)))) {
		return ""
	}
	buf := make([]uint16, n+1)
	if failed(call(strs, get, uintptr(index), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))) {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
