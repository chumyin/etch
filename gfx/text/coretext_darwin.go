//go:build darwin

package text

import (
	"fmt"
	"hash/maphash"
	"log"
	"runtime"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/go-text/typesetting/segmenter"
)

// Core Text lays out paragraphs: a typesetter finds the fonts, falls back
// to others for what a font lacks, shapes, and suggests line breaks, and
// Core Graphics rasterizes glyphs, in color for color fonts such as Apple
// Color Emoji, and the others with font smoothing, as AppKit draws text.
// The system font comes from NSFont, which knows its weights.

func newEngine() engine {
	e, err := newCoreText()
	if err != nil {
		log.Printf("etch: %v: text will not show", err)
		return &stubEngine{}
	}
	return e
}

func (e *coreText) concurrentRaster() bool { return true }

// Core Foundation, Core Text and Core Graphics structs passed by value.
type (
	cfRange           struct{ location, length int }
	cgPoint           struct{ x, y float64 }
	cgSize            struct{ w, h float64 }
	cgRect            struct{ x, y, w, h float64 }
	cgAffineTransform struct{ a, b, c, d, tx, ty float64 }

	ctParagraphStyleSetting struct {
		spec  uint32
		size  uintptr
		value unsafe.Pointer
	}
)

const (
	cfStringEncodingUTF8 = 0x08000100
	cfNumberSInt32Type   = 3
	cfNumberSInt64Type   = 4
	cfNumberFloat64Type  = 6

	ctFontUIFontSystem         = 2
	ctFontItalicTrait          = 1 << 0
	ctFontMonoSpaceTrait       = 1 << 10
	ctFontColorGlyphsTrait     = 1 << 13
	ctFontOrientationDefault   = 0
	ctRunStatusRightToLeft     = 1 << 0
	ctTabStopsSpec             = 4
	ctDefaultTabIntervalSpec   = 5
	ctBaseWritingDirectionSpec = 13

	cgImageAlphaOnly             = 7
	cgImageAlphaPremultipliedLst = 1
	cgBitmapByteOrder32Big       = 4 << 12
)

var ct struct {
	// Core Foundation
	release               func(obj uintptr)
	retain                func(obj uintptr) uintptr
	hash                  func(obj uintptr) uint
	equal                 func(a, b uintptr) bool
	stringWithCharacters  func(alloc uintptr, chars *uint16, n int) uintptr
	stringWithBytes       func(alloc uintptr, bytes *byte, n int, encoding uint32, external bool) uintptr
	stringGetLength       func(s uintptr) int
	stringGetCharacters   func(s uintptr, r cfRange, out *uint16)
	dictionaryCreate      func(alloc uintptr, keys, values *uintptr, n int, keyCallbacks, valueCallbacks uintptr) uintptr
	dictionaryGetValue    func(d, key uintptr) uintptr
	arrayGetCount         func(a uintptr) int
	arrayGetValueAtIndex  func(a uintptr, i int) uintptr
	setCreate             func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr
	arrayCreate           func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr
	numberCreate          func(alloc uintptr, typ int, value unsafe.Pointer) uintptr
	numberGetValue        func(n uintptr, typ int, value unsafe.Pointer) bool
	attributedString      func(alloc, str, attrs uintptr) uintptr
	attributedMutable     func(alloc uintptr, max int, attributed uintptr) uintptr
	attributedSubstring   func(alloc, attributed uintptr, r cfRange) uintptr
	attributedSet         func(attributed uintptr, r cfRange, name, value uintptr)
	dataCreate            func(alloc uintptr, bytes *byte, n int) uintptr
	keyCallbacks          uintptr
	valueCallbacks        uintptr
	setCallbacks          uintptr
	arrayCallbacks        uintptr
	fontAttributeName     uintptr
	paragraphStyleName    uintptr
	familyNameAttribute   uintptr
	traitsAttribute       uintptr
	weightTrait           uintptr
	symbolicTrait         uintptr
	srgbName              uintptr
	fontWithDescriptor    func(desc uintptr, size float64, matrix uintptr) uintptr
	uiFontForLanguage     func(typ uint32, size float64, language uintptr) uintptr
	fontWithTraits        func(font uintptr, size float64, matrix uintptr, value, mask uint32) uintptr
	fontWithAttrs         func(font uintptr, size float64, matrix, desc uintptr) uintptr
	descriptorWithAttrs   func(attrs uintptr) uintptr
	descriptorMatching    func(desc, mandatory uintptr) uintptr
	descriptorAttribute   func(desc, name uintptr) uintptr
	descriptorsFromData   func(data uintptr) uintptr
	availableFamilyNames  func() uintptr
	fontGetAscent         func(font uintptr) float64
	fontGetDescent        func(font uintptr) float64
	fontGetLeading        func(font uintptr) float64
	fontGetSize           func(font uintptr) float64
	fontGetMatrix         func(font uintptr) cgAffineTransform
	fontGetSymbolicTraits func(font uintptr) uint32
	fontGetUnderlinePos   func(font uintptr) float64
	fontGetUnderlineThick func(font uintptr) float64
	fontGetXHeight        func(font uintptr) float64
	fontGetCapHeight      func(font uintptr) float64
	fontGetUnitsPerEm     func(font uintptr) uint32
	fontCopyPostScript    func(font uintptr) uintptr
	fontCopyTable         func(font uintptr, tag uint32, options uint32) uintptr
	fontCreatePath        func(font uintptr, glyph uint16, matrix uintptr) uintptr
	dataGetLength         func(data uintptr) int
	dataGetBytePtr        func(data uintptr) *byte
	fontGetBoundingRects  func(font uintptr, orientation uint32, glyphs *uint16, rects *cgRect, n int) cgRect
	fontDrawGlyphs        func(font uintptr, glyphs *uint16, positions *cgPoint, n int, context uintptr)
	paragraphStyleCreate  func(settings *ctParagraphStyleSetting, n int) uintptr
	typesetterCreate      func(str uintptr) uintptr
	suggestLineBreak      func(typesetter uintptr, start int, width float64) int
	typesetterCreateLine  func(typesetter uintptr, r cfRange) uintptr
	lineGetGlyphRuns      func(line uintptr) uintptr
	lineGetStringRange    func(line uintptr) cfRange
	runGetGlyphCount      func(run uintptr) int
	runGetStringRange     func(run uintptr) cfRange
	runGetStatus          func(run uintptr) uint32
	runGetAttributes      func(run uintptr) uintptr
	runGetGlyphs          func(run uintptr, r cfRange, out *uint16)
	runGetPositions       func(run uintptr, r cfRange, out *cgPoint)
	runGetAdvances        func(run uintptr, r cfRange, out *cgSize)
	runGetStringIndices   func(run uintptr, r cfRange, out *int)

	// Optional: tracking (macOS 10.12) and OpenType features by tag
	// (macOS 10.13).
	trackingName    uintptr
	kernName        uintptr
	cascadeList     uintptr
	languageName    uintptr // kCTLanguageAttributeName, macOS 10.8
	featureSettings uintptr
	featureTag      uintptr
	featureValue    uintptr

	// Core Graphics
	colorSpaceWithName      func(name uintptr) uintptr
	colorSpaceDeviceRGB     func() uintptr
	bitmapContextCreate     func(data unsafe.Pointer, w, h, bitsPerComponent, bytesPerRow int, space uintptr, info uint32) uintptr
	contextRelease          func(ctx uintptr)
	contextSaveGState       func(ctx uintptr)
	contextRestoreGState    func(ctx uintptr)
	contextAntialias        func(ctx uintptr, on bool)
	contextSmoothFonts      func(ctx uintptr, on bool)
	contextAllowSubpixelPos func(ctx uintptr, on bool)
	contextSubpixelPos      func(ctx uintptr, on bool)
	contextAllowQuantize    func(ctx uintptr, on bool)
	contextQuantize         func(ctx uintptr, on bool)
	contextScaleCTM         func(ctx uintptr, sx, sy float64)
	contextSetFill          func(ctx uintptr, r, g, b, a float64)
	pathApply               func(path, info, fn uintptr)
	pathRelease             func(path uintptr)

	// Objective-C
	poolPush func() uintptr
	poolPop  func(pool uintptr)
}

func loadCoreText() error {
	var missing []string
	lib := func(path string) uintptr {
		h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			missing = append(missing, path)
		}
		return h
	}
	bind := func(lib uintptr, fn any, name string) {
		sym, err := purego.Dlsym(lib, name)
		if err != nil || sym == 0 {
			missing = append(missing, name)
			return
		}
		purego.RegisterFunc(fn, sym)
	}
	// Constants are pointers to CFStringRefs, or callback structs.
	addr := func(lib uintptr, name string) uintptr {
		sym, err := purego.Dlsym(lib, name)
		if err != nil || sym == 0 {
			missing = append(missing, name)
		}
		return sym
	}
	value := func(lib uintptr, name string) uintptr {
		p := addr(lib, name)
		if p == 0 {
			return 0
		}
		return **(**uintptr)(unsafe.Pointer(&p))
	}
	cf := lib("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	text := lib("/System/Library/Frameworks/CoreText.framework/CoreText")
	cg := lib("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	objcLib := lib("/usr/lib/libobjc.A.dylib")
	if runtime.GOOS != "ios" {
		lib("/System/Library/Frameworks/AppKit.framework/AppKit") // NSFont
	}
	if len(missing) > 0 {
		return fmt.Errorf("cannot load %s", strings.Join(missing, ", "))
	}
	bindDirect(cf, text, cg, objcLib, addr)
	bind(cf, &ct.dataGetBytePtr, "CFDataGetBytePtr")
	bind(text, &ct.fontGetUnderlinePos, "CTFontGetUnderlinePosition")
	bind(text, &ct.fontGetUnderlineThick, "CTFontGetUnderlineThickness")
	bind(text, &ct.fontGetXHeight, "CTFontGetXHeight")
	bind(text, &ct.fontGetCapHeight, "CTFontGetCapHeight")
	ct.keyCallbacks = addr(cf, "kCFTypeDictionaryKeyCallBacks")
	ct.valueCallbacks = addr(cf, "kCFTypeDictionaryValueCallBacks")
	ct.setCallbacks = addr(cf, "kCFTypeSetCallBacks")
	ct.arrayCallbacks = addr(cf, "kCFTypeArrayCallBacks")
	ct.fontAttributeName = value(text, "kCTFontAttributeName")
	ct.paragraphStyleName = value(text, "kCTParagraphStyleAttributeName")
	ct.familyNameAttribute = value(text, "kCTFontFamilyNameAttribute")
	ct.traitsAttribute = value(text, "kCTFontTraitsAttribute")
	ct.weightTrait = value(text, "kCTFontWeightTrait")
	ct.symbolicTrait = value(text, "kCTFontSymbolicTrait")
	bind(text, &ct.fontWithDescriptor, "CTFontCreateWithFontDescriptor")
	bind(text, &ct.uiFontForLanguage, "CTFontCreateUIFontForLanguage")
	bind(text, &ct.fontWithTraits, "CTFontCreateCopyWithSymbolicTraits")
	bind(text, &ct.fontWithAttrs, "CTFontCreateCopyWithAttributes")
	bind(text, &ct.fontGetAscent, "CTFontGetAscent")
	bind(text, &ct.fontGetDescent, "CTFontGetDescent")
	bind(text, &ct.fontGetLeading, "CTFontGetLeading")
	bind(text, &ct.fontGetSize, "CTFontGetSize")
	bind(text, &ct.fontGetMatrix, "CTFontGetMatrix")
	bind(text, &ct.fontGetBoundingRects, "CTFontGetBoundingRectsForGlyphs")
	bind(text, &ct.suggestLineBreak, "CTTypesetterSuggestLineBreak")
	bind(cg, &ct.contextScaleCTM, "CGContextScaleCTM")
	bind(cg, &ct.contextSetFill, "CGContextSetRGBFillColor")
	if len(missing) > 0 {
		return fmt.Errorf("missing %s", strings.Join(missing, ", "))
	}
	optional := func(lib uintptr, name string) uintptr {
		if p, err := purego.Dlsym(lib, name); err == nil && p != 0 {
			return **(**uintptr)(unsafe.Pointer(&p))
		}
		return 0
	}
	ct.trackingName = optional(text, "kCTTrackingAttributeName")
	ct.kernName = optional(text, "kCTKernAttributeName")
	ct.cascadeList = optional(text, "kCTFontCascadeListAttribute")
	ct.languageName = optional(text, "kCTLanguageAttributeName")
	ct.featureSettings = optional(text, "kCTFontFeatureSettingsAttribute")
	ct.featureTag = optional(text, "kCTFontOpenTypeFeatureTag")
	ct.featureValue = optional(text, "kCTFontOpenTypeFeatureValue")
	initDelegates(text, optional)
	// Optional: adding fonts from memory (macOS 10.13), sRGB by name.
	if sym, err := purego.Dlsym(text, "CTFontManagerCreateFontDescriptorsFromData"); err == nil && sym != 0 {
		purego.RegisterFunc(&ct.descriptorsFromData, sym)
	}
	if sym, err := purego.Dlsym(cg, "CGColorSpaceCreateWithName"); err == nil && sym != 0 {
		purego.RegisterFunc(&ct.colorSpaceWithName, sym)
		if p, err := purego.Dlsym(cg, "kCGColorSpaceSRGB"); err == nil && p != 0 {
			ct.srgbName = **(**uintptr)(unsafe.Pointer(&p))
		}
	}
	return nil
}

// bindDirect binds the functions of Core Foundation, Core Text, Core Graphics
// and libobjc that take only integers, pointers, booleans, and CFRanges so
// they call through purego.SyscallN (one allocation instead of RegisterFunc's
// reflection overhead). Functions taking or returning floats/structs stay on
// RegisterFunc so FP register ABIs are preserved.
func bindDirect(cf, text, cg, objcLib uintptr, addr func(lib uintptr, name string) uintptr) {
	void1 := func(lib uintptr, name string) func(uintptr) {
		fn := addr(lib, name)
		return func(a uintptr) { purego.SyscallN(fn, a) }
	}
	ptr0 := func(lib uintptr, name string) func() uintptr {
		fn := addr(lib, name)
		return func() uintptr { r, _, _ := purego.SyscallN(fn); return r }
	}
	ptr1 := func(lib uintptr, name string) func(uintptr) uintptr {
		fn := addr(lib, name)
		return func(a uintptr) uintptr { r, _, _ := purego.SyscallN(fn, a); return r }
	}
	ptr2 := func(lib uintptr, name string) func(uintptr, uintptr) uintptr {
		fn := addr(lib, name)
		return func(a, b uintptr) uintptr { r, _, _ := purego.SyscallN(fn, a, b); return r }
	}
	boolSetter := func(lib uintptr, name string) func(uintptr, bool) {
		fn := addr(lib, name)
		return func(a uintptr, on bool) {
			var v uintptr
			if on {
				v = 1
			}
			purego.SyscallN(fn, a, v)
		}
	}

	ct.release = void1(cf, "CFRelease")
	ct.retain = ptr1(cf, "CFRetain")
	hash, equal := addr(cf, "CFHash"), addr(cf, "CFEqual")
	ct.hash = func(obj uintptr) uint { r, _, _ := purego.SyscallN(hash, obj); return uint(r) }
	ct.equal = func(a, b uintptr) bool { r, _, _ := purego.SyscallN(equal, a, b); return uint8(r) != 0 }
	stringWithCharacters := addr(cf, "CFStringCreateWithCharacters")
	ct.stringWithCharacters = func(alloc uintptr, chars *uint16, n int) uintptr {
		r, _, _ := purego.SyscallN(stringWithCharacters, alloc, uintptr(unsafe.Pointer(chars)), uintptr(n))
		return r
	}
	stringWithBytes := addr(cf, "CFStringCreateWithBytes")
	ct.stringWithBytes = func(alloc uintptr, bytes *byte, n int, encoding uint32, external bool) uintptr {
		var ext uintptr
		if external {
			ext = 1
		}
		r, _, _ := purego.SyscallN(stringWithBytes, alloc, uintptr(unsafe.Pointer(bytes)), uintptr(n), uintptr(encoding), ext)
		return r
	}
	stringGetLength := addr(cf, "CFStringGetLength")
	ct.stringGetLength = func(s uintptr) int { r, _, _ := purego.SyscallN(stringGetLength, s); return int(r) }
	stringGetCharacters := addr(cf, "CFStringGetCharacters")
	ct.stringGetCharacters = func(s uintptr, r cfRange, out *uint16) {
		purego.SyscallN(stringGetCharacters, s, uintptr(r.location), uintptr(r.length), uintptr(unsafe.Pointer(out)))
	}
	dictionaryCreate := addr(cf, "CFDictionaryCreate")
	ct.dictionaryCreate = func(alloc uintptr, keys, values *uintptr, n int, keyCallbacks, valueCallbacks uintptr) uintptr {
		r, _, _ := purego.SyscallN(dictionaryCreate, alloc, uintptr(unsafe.Pointer(keys)), uintptr(unsafe.Pointer(values)), uintptr(n), keyCallbacks, valueCallbacks)
		return r
	}
	ct.dictionaryGetValue = ptr2(cf, "CFDictionaryGetValue")
	arrayGetCount, arrayGetValueAtIndex := addr(cf, "CFArrayGetCount"), addr(cf, "CFArrayGetValueAtIndex")
	ct.arrayGetCount = func(a uintptr) int { r, _, _ := purego.SyscallN(arrayGetCount, a); return int(r) }
	ct.arrayGetValueAtIndex = func(a uintptr, i int) uintptr {
		r, _, _ := purego.SyscallN(arrayGetValueAtIndex, a, uintptr(i))
		return r
	}
	setCreate, arrayCreate := addr(cf, "CFSetCreate"), addr(cf, "CFArrayCreate")
	ct.setCreate = func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr {
		r, _, _ := purego.SyscallN(setCreate, alloc, uintptr(unsafe.Pointer(values)), uintptr(n), callbacks)
		return r
	}
	ct.arrayCreate = func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr {
		r, _, _ := purego.SyscallN(arrayCreate, alloc, uintptr(unsafe.Pointer(values)), uintptr(n), callbacks)
		return r
	}
	numberCreate, numberGetValue := addr(cf, "CFNumberCreate"), addr(cf, "CFNumberGetValue")
	ct.numberCreate = func(alloc uintptr, typ int, value unsafe.Pointer) uintptr {
		r, _, _ := purego.SyscallN(numberCreate, alloc, uintptr(typ), uintptr(value))
		return r
	}
	ct.numberGetValue = func(n uintptr, typ int, value unsafe.Pointer) bool {
		r, _, _ := purego.SyscallN(numberGetValue, n, uintptr(typ), uintptr(value))
		return uint8(r) != 0
	}
	dataCreate, dataGetLength := addr(cf, "CFDataCreate"), addr(cf, "CFDataGetLength")
	ct.dataCreate = func(alloc uintptr, bytes *byte, n int) uintptr {
		r, _, _ := purego.SyscallN(dataCreate, alloc, uintptr(unsafe.Pointer(bytes)), uintptr(n))
		return r
	}
	ct.dataGetLength = func(data uintptr) int { r, _, _ := purego.SyscallN(dataGetLength, data); return int(r) }
	attributedString, attributedMutable := addr(cf, "CFAttributedStringCreate"), addr(cf, "CFAttributedStringCreateMutableCopy")
	attributedSet := addr(cf, "CFAttributedStringSetAttribute")
	ct.attributedString = func(alloc, str, attrs uintptr) uintptr {
		r, _, _ := purego.SyscallN(attributedString, alloc, str, attrs)
		return r
	}
	ct.attributedMutable = func(alloc uintptr, max int, attributed uintptr) uintptr {
		r, _, _ := purego.SyscallN(attributedMutable, alloc, uintptr(max), attributed)
		return r
	}
	attributedSubstring := addr(cf, "CFAttributedStringCreateWithSubstring")
	ct.attributedSubstring = func(alloc, attributed uintptr, r cfRange) uintptr {
		s, _, _ := purego.SyscallN(attributedSubstring, alloc, attributed, uintptr(r.location), uintptr(r.length))
		return s
	}
	ct.attributedSet = func(attributed uintptr, r cfRange, name, value uintptr) {
		purego.SyscallN(attributedSet, attributed, uintptr(r.location), uintptr(r.length), name, value)
	}
	ct.availableFamilyNames = ptr0(text, "CTFontManagerCopyAvailableFontFamilyNames")
	ct.descriptorWithAttrs = ptr1(text, "CTFontDescriptorCreateWithAttributes")
	ct.descriptorMatching = ptr2(text, "CTFontDescriptorCreateMatchingFontDescriptor")
	ct.descriptorAttribute = ptr2(text, "CTFontDescriptorCopyAttribute")
	fontGetSymbolicTraits, fontGetUnitsPerEm := addr(text, "CTFontGetSymbolicTraits"), addr(text, "CTFontGetUnitsPerEm")
	ct.fontGetSymbolicTraits = func(font uintptr) uint32 {
		r, _, _ := purego.SyscallN(fontGetSymbolicTraits, font)
		return uint32(r)
	}
	ct.fontGetUnitsPerEm = func(font uintptr) uint32 {
		r, _, _ := purego.SyscallN(fontGetUnitsPerEm, font)
		return uint32(r)
	}
	fontCopyTable, fontCreatePath := addr(text, "CTFontCopyTable"), addr(text, "CTFontCreatePathForGlyph")
	ct.fontCopyPostScript = ptr1(text, "CTFontCopyPostScriptName")
	ct.fontCopyTable = func(font uintptr, tag uint32, options uint32) uintptr {
		r, _, _ := purego.SyscallN(fontCopyTable, font, uintptr(tag), uintptr(options))
		return r
	}
	ct.fontCreatePath = func(font uintptr, glyph uint16, matrix uintptr) uintptr {
		r, _, _ := purego.SyscallN(fontCreatePath, font, uintptr(glyph), matrix)
		return r
	}
	fontDrawGlyphs := addr(text, "CTFontDrawGlyphs")
	ct.fontDrawGlyphs = func(font uintptr, glyphs *uint16, positions *cgPoint, n int, context uintptr) {
		purego.SyscallN(fontDrawGlyphs, font, uintptr(unsafe.Pointer(glyphs)), uintptr(unsafe.Pointer(positions)), uintptr(n), context)
	}
	paragraphStyleCreate := addr(text, "CTParagraphStyleCreate")
	ct.paragraphStyleCreate = func(settings *ctParagraphStyleSetting, n int) uintptr {
		r, _, _ := purego.SyscallN(paragraphStyleCreate, uintptr(unsafe.Pointer(settings)), uintptr(n))
		return r
	}
	ct.typesetterCreate = ptr1(text, "CTTypesetterCreateWithAttributedString")
	typesetterCreateLine := addr(text, "CTTypesetterCreateLine")
	ct.typesetterCreateLine = func(typesetter uintptr, r cfRange) uintptr {
		line, _, _ := purego.SyscallN(typesetterCreateLine, typesetter, uintptr(r.location), uintptr(r.length))
		return line
	}
	ct.lineGetGlyphRuns = ptr1(text, "CTLineGetGlyphRuns")
	lineGetStringRange := addr(text, "CTLineGetStringRange")
	ct.lineGetStringRange = func(line uintptr) cfRange {
		loc, n, _ := purego.SyscallN(lineGetStringRange, line)
		return cfRange{int(loc), int(n)}
	}
	runGetGlyphCount, runGetStringRange := addr(text, "CTRunGetGlyphCount"), addr(text, "CTRunGetStringRange")
	runGetStatus := addr(text, "CTRunGetStatus")
	ct.runGetGlyphCount = func(run uintptr) int { r, _, _ := purego.SyscallN(runGetGlyphCount, run); return int(r) }
	ct.runGetStringRange = func(run uintptr) cfRange {
		loc, n, _ := purego.SyscallN(runGetStringRange, run)
		return cfRange{int(loc), int(n)}
	}
	ct.runGetStatus = func(run uintptr) uint32 { r, _, _ := purego.SyscallN(runGetStatus, run); return uint32(r) }
	ct.runGetAttributes = ptr1(text, "CTRunGetAttributes")
	runGetGlyphs, runGetPositions := addr(text, "CTRunGetGlyphs"), addr(text, "CTRunGetPositions")
	runGetAdvances, runGetStringIndices := addr(text, "CTRunGetAdvances"), addr(text, "CTRunGetStringIndices")
	ct.runGetGlyphs = func(run uintptr, r cfRange, out *uint16) {
		purego.SyscallN(runGetGlyphs, run, uintptr(r.location), uintptr(r.length), uintptr(unsafe.Pointer(out)))
	}
	ct.runGetPositions = func(run uintptr, r cfRange, out *cgPoint) {
		purego.SyscallN(runGetPositions, run, uintptr(r.location), uintptr(r.length), uintptr(unsafe.Pointer(out)))
	}
	ct.runGetAdvances = func(run uintptr, r cfRange, out *cgSize) {
		purego.SyscallN(runGetAdvances, run, uintptr(r.location), uintptr(r.length), uintptr(unsafe.Pointer(out)))
	}
	ct.runGetStringIndices = func(run uintptr, r cfRange, out *int) {
		purego.SyscallN(runGetStringIndices, run, uintptr(r.location), uintptr(r.length), uintptr(unsafe.Pointer(out)))
	}
	ct.colorSpaceDeviceRGB = ptr0(cg, "CGColorSpaceCreateDeviceRGB")
	bitmapContextCreate := addr(cg, "CGBitmapContextCreate")
	ct.bitmapContextCreate = func(data unsafe.Pointer, w, h, bitsPerComponent, bytesPerRow int, space uintptr, info uint32) uintptr {
		r, _, _ := purego.SyscallN(bitmapContextCreate, uintptr(data), uintptr(w), uintptr(h), uintptr(bitsPerComponent), uintptr(bytesPerRow), space, uintptr(info))
		return r
	}
	ct.contextRelease = void1(cg, "CGContextRelease")
	ct.contextSaveGState = void1(cg, "CGContextSaveGState")
	ct.contextRestoreGState = void1(cg, "CGContextRestoreGState")
	ct.contextAntialias = boolSetter(cg, "CGContextSetShouldAntialias")
	ct.contextSmoothFonts = boolSetter(cg, "CGContextSetShouldSmoothFonts")
	ct.contextAllowSubpixelPos = boolSetter(cg, "CGContextSetAllowsFontSubpixelPositioning")
	ct.contextSubpixelPos = boolSetter(cg, "CGContextSetShouldSubpixelPositionFonts")
	ct.contextAllowQuantize = boolSetter(cg, "CGContextSetAllowsFontSubpixelQuantization")
	ct.contextQuantize = boolSetter(cg, "CGContextSetShouldSubpixelQuantizeFonts")
	pathApply := addr(cg, "CGPathApply")
	ct.pathApply = func(path, info, fn uintptr) { purego.SyscallN(pathApply, path, info, fn) }
	ct.pathRelease = void1(cg, "CGPathRelease")
	ct.poolPush = ptr0(objcLib, "objc_autoreleasePoolPush")
	ct.poolPop = void1(objcLib, "objc_autoreleasePoolPop")
}

type coreText struct {
	shapeScratch
	nativeFonts
	styles [2]uintptr // paragraph styles: left-to-right, right-to-left
	srgb   uintptr
	smooth bool // the user leaves font smoothing on
	// bands caches where glyphs' outlines cross underlines (inkInBand),
	// by Font: a CTFont's address may be another's once it is released.
	bands map[bandKey][2]float32
	// tabStyles are paragraph styles with tab stops every so many points
	// (Style.TabSize), owned.
	tabStyles map[tabStyleKey]uintptr

	primary map[Style]uintptr // the CTFont of each style
	fonts   map[uint][]*Font  // by CFHash of their CTFont
	// native finds Fonts by their CTFont, which they retain until they
	// are unreachable (nativeFonts).
	native map[uintptr]*Font
	// oblique maps an upright Font to its synthetic italic variant. Both
	// are retained by fonts, and have distinct glyph/outline cache keys.
	oblique map[*Font]*Font
	// delegates size the inline objects of the text being laid out.
	delegates delegates
	// italic names an attribute that marks the runes of italic spans in a
	// text that is not italic, owned, so that Core Text ends a run where
	// italics start or stop even when both sides are in one font, as a
	// CJK font without an italic face. Any value marks them; it is its
	// own.
	italic uintptr
	// attrs are the attributes of strings in a font of primary, in each
	// direction, without tracking or kerning, owned.
	attrs map[attrsKey]uintptr
	// typesetters are those of text wrapped lately (shape), owned, and frame
	// counts the frames.
	typesetters map[typesetterKey]*keptTypesetter
	// long are the long texts last typeset (long_darwin.go).
	long []*longText
	// textSeed seeds the hashes of their keys.
	textSeed maphash.Seed

	// Reusable scratch contexts and FFI argument storage (guarded by System.mu).
	maskBuf, colorBuf []byte
	maskCtx, colorCtx uintptr
	glyphOut          []byte
	glyphID           uint16
	glyphRect         cgRect
	glyphPos          cgPoint
	// numbers holds what fonts shape numbers into (shapeNumber).
	numbers map[numberKey]*numberFont
	// wrapFonts holds what wrapping keeps for fonts (wrapKept).
	wrapFonts map[uintptr]*wrapFont
	frame     uint64
	// seg and breaks find where lines may break (lineBreaks).
	seg    segmenter.Segmenter
	breaks []bool

	// Buffers shape reuses: the text in UTF-16 with the rune of each code
	// unit, the attributes of the string, the code unit of each rune, and
	// what Core Text tells of a run.
	u16          []uint16
	index, at    []int
	keys, values []uintptr
	runIDs       []uint16
	runPoints    []cgPoint
	runAdvances  []cgSize
	runIndices   []int

	// registered holds the faces of each family, by lowercased name:
	// the faces the app gave it, or else the faces of their own family
	// that the app gave another (registerFaces).
	registered map[string][]registeredFace
	gaveFaces  map[string][]registeredFace
	ownFaces   map[string][]registeredFace
	// names are the families the app's fonts are listed under, one per
	// face: the name it gave them, or their own.
	names []string
}

type attrsKey struct {
	font uintptr
	rtl  bool
	lang string
}

type registeredFace struct {
	desc   uintptr
	weight float64 // -1 to 1
	italic bool
	mono   bool
}

// coreTextLoaded binds the functions of Core Text and its frameworks
// once, as engines are made apart, on the goroutine of each, and what
// one bound the others reuse.
var coreTextLoaded = sync.OnceValue(loadCoreText)

func newCoreText() (*coreText, error) {
	if err := coreTextLoaded(); err != nil {
		return nil, err
	}
	e := &coreText{
		primary:     map[Style]uintptr{},
		fonts:       map[uint][]*Font{},
		native:      map[uintptr]*Font{},
		oblique:     map[*Font]*Font{},
		attrs:       map[attrsKey]uintptr{},
		typesetters: map[typesetterKey]*keptTypesetter{},
		textSeed:    maphash.MakeSeed(),
		numbers:     map[numberKey]*numberFont{},
		wrapFonts:   map[uintptr]*wrapFont{},
		tabStyles:   map[tabStyleKey]uintptr{},
		registered:  map[string][]registeredFace{},
		gaveFaces:   map[string][]registeredFace{},
		ownFaces:    map[string][]registeredFace{},
		bands:       map[bandKey][2]float32{},
		italic:      cfString("EtchItalic"),
	}
	for i, dir := range [2]int8{0, 1} { // kCTWritingDirectionLeftToRight, RightToLeft
		d := dir
		s := ctParagraphStyleSetting{spec: ctBaseWritingDirectionSpec, size: 1, value: unsafe.Pointer(&d)}
		e.styles[i] = ct.paragraphStyleCreate(&s, 1)
		runtime.KeepAlive(&d)
	}
	if ct.colorSpaceWithName != nil && ct.srgbName != 0 {
		e.srgb = ct.colorSpaceWithName(ct.srgbName)
	}
	if e.srgb == 0 {
		e.srgb = ct.colorSpaceDeviceRGB()
	}
	// iOS smooths no text: it draws glyphs as Core Graphics does.
	e.smooth = runtime.GOOS != "ios" && fontSmoothing()
	return e, nil
}

// fontSmoothing reports whether the user leaves font smoothing on: AppKit
// turns it off when AppleFontSmoothing is 0, or not a number, which Core
// Graphics' bitmap contexts do not heed.
func fontSmoothing() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := ct.poolPush()
	defer ct.poolPop(pool)
	cls := objc.ID(objc.GetClass("NSUserDefaults"))
	if cls == 0 {
		return true
	}
	defaults := cls.Send(objc.RegisterName("standardUserDefaults"))
	key := cfString("AppleFontSmoothing")
	defer ct.release(key)
	if defaults.Send(objc.RegisterName("objectForKey:"), key) == 0 {
		return true
	}
	return objc.Send[int](defaults, objc.RegisterName("integerForKey:"), key) != 0
}

func cfString(s string) uintptr {
	if s == "" {
		return ct.stringWithBytes(0, nil, 0, cfStringEncodingUTF8, false)
	}
	p := unsafe.StringData(s)
	cf := ct.stringWithBytes(0, p, len(s), cfStringEncodingUTF8, false)
	runtime.KeepAlive(s)
	return cf
}

func goString(s uintptr) string {
	n := ct.stringGetLength(s)
	if n <= 0 {
		return ""
	}
	buf := make([]uint16, n)
	ct.stringGetCharacters(s, cfRange{0, n}, &buf[0])
	return string(utf16.Decode(buf))
}

func cfDictionary(keys, values []uintptr) uintptr {
	return ct.dictionaryCreate(0, &keys[0], &values[0], len(keys), ct.keyCallbacks, ct.valueCallbacks)
}

func cfFloat(v float64) uintptr { return ct.numberCreate(0, cfNumberFloat64Type, unsafe.Pointer(&v)) }
