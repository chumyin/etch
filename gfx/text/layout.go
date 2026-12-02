package text

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/scene"
)

// Style selects the font of a text.
type Style struct {
	// Family is a comma-separated list of font families, where "system-ui"
	// and "monospace" are the system's own; "" is the system UI font.
	Family string
	// Size in DIPs; 0 is 14.
	Size float32
	// Weight from 100 (thin) to 900 (black); 0 is 400.
	Weight int
	Italic bool
	// LineHeight is the height of a line as a multiple of Size; 0 takes
	// the font's own line spacing.
	LineHeight float32
	// LetterSpacing adds DIPs after every character; negative tightens.
	LetterSpacing float32
	// Features are OpenType features, comma separated: a tag turns one
	// on, and tag=value sets it, as "tnum, liga=0, salt=2".
	Features string
	// Lang is the language of the text, a BCP 47 tag as "ja" or
	// "zh-Hant": the system's text stack picks the glyphs of that
	// language, as the Han characters Chinese and Japanese write apart,
	// and falls back to fonts for it. Korean text breaks its lines
	// between words (keepWordsWhole). "" is the language of the System
	// (SetLanguage).
	Lang string
	// TabSize puts tab stops every TabSize spaces of the style's font,
	// letter spacing included, from the start of each line, as CSS's
	// tab-size, once System.UseTabSize was called; 0 leaves them where
	// the system's text stack puts them.
	TabSize float32

	// tabStop is the distance between tab stops in DIPs that TabSize
	// makes, which the System sets for engines as it shapes.
	tabStop float32
}

func (s Style) weight() int {
	if s.Weight <= 0 {
		return 400
	}
	return min(s.Weight, 999)
}

// FontSize returns the size in DIPs.
func (s Style) FontSize() float32 {
	if s.Size <= 0 {
		return 14
	}
	return s.Size
}

// Align is the horizontal alignment of the lines of a layout.
type Align uint8

const (
	// Start aligns lines to the left, or to the right in right-to-left
	// paragraphs.
	Start Align = iota
	Center
	End
	// Left and Right align lines so whatever their direction, as the
	// start and the end of an interface laid out right to left do.
	Left
	Right
)

// Params describe a text to lay out.
type Params struct {
	Text  string
	Style Style
	// Width wraps lines to this many DIPs; 0 or less only breaks lines at
	// newlines.
	Width float32
	// MaxLines truncates the text to that many lines, ending it with
	// Ellipsis ("…" when empty); 0 is unlimited.
	MaxLines int
	Ellipsis string
	// TruncateMiddle puts the Ellipsis of a text that MaxLines cuts in
	// the middle of its last line rather than at its end: the line keeps
	// as many of the graphemes it starts with and of those ending its
	// paragraph as fit Width beside the ellipsis, about as wide on each
	// side, as a path keeps its first folders and its file's name. Where
	// the paragraph fits, and only the text after it is cut, or without a
	// width, the ellipsis ends the line all the same. TruncateStart, with
	// it, cuts the start instead. It takes effect once
	// System.UseTruncateMiddle or UseTruncateStart was called.
	TruncateMiddle bool
	// TruncateStart puts the Ellipsis of a text that MaxLines cuts at the
	// start of its last line rather than at its end: the line keeps as
	// many of the graphemes ending its paragraph as fit Width beside the
	// ellipsis, as a path keeps its file's name and the folders nearest
	// it. Where the paragraph fits, and only the text after it is cut, or
	// without a width, the ellipsis ends the line all the same. With
	// TruncateMiddle too, the start is cut. It takes effect once
	// System.UseTruncateStart or UseTruncateMiddle was called.
	TruncateStart bool
	// NoWrap breaks lines only at newlines, aligning them within Width
	// all the same.
	NoWrap bool
	Align  Align
	// RTL makes paragraphs without a strongly directional character, as
	// numbers or an empty line, right to left, as in an interface laid out
	// right to left; the others read in the direction of their first
	// strongly directional character, as Unicode's bidirectional
	// algorithm finds it by default (rules P2 and P3), whichever this is.
	RTL bool
	// KeepSpaces keeps the advance of whitespace at the end of wrapped
	// lines, as text editors do.
	KeepSpaces bool
	// NoBreakWords only breaks lines between words, letting a long word
	// overflow the width instead of breaking it.
	NoBreakWords bool
	// Indent moves the first line of the text this many DIPs from the
	// start of its paragraph's direction, the left or the right, and
	// wraps it that much narrower, as CSS's text-indent; 0 or less is
	// none. The lines after a newline are not indented.
	Indent float32
	// Justify stretches every line that Width wraps to Width, the
	// whitespace ending it left out, by widening the spaces between its
	// words and the room after Han characters and kana, as browsers
	// justify text, once System.UseJustify was called. Align places the
	// last line of each paragraph, and a line with nothing to widen.
	Justify bool
	// Balance wraps each paragraph that Width wraps in lines of about the
	// same length, as CSS's text-wrap: balance does: in as many lines as
	// it takes, wrapped at the narrowest width that keeps them as many,
	// rather than full lines and a short last one. The lines are aligned
	// within Width all the same. A paragraph that MaxLines cuts wraps as
	// it would without it.
	Balance bool
	// Pretty keeps the last line of each paragraph that Width wraps from
	// holding a single word, as CSS's text-wrap: pretty does at least: the
	// line before gives it a word, wrapped as wide as that leaves them,
	// the lines before as they are. A paragraph that Balance balances or
	// MaxLines cuts wraps as it would without it. It takes effect once
	// System.UsePretty was called.
	Pretty bool
	// Spans styles runs of the text apart from Style, as EncodeSpans
	// writes them.
	Spans string
}

// Span styles the runes of a text before End, after those of the spans
// before it. What it sets replaces the Style of the layout; Italic only
// turns italics on.
type Span struct {
	End           int
	Family        string
	Size          float32
	Weight        int
	Italic        bool
	LetterSpacing float32
	// SpacingSet makes LetterSpacing the span's when zero too, rather
	// than the text's, as CSS's letter-spacing: 0 on an inline box.
	SpacingSet bool
	Features   string
	// Lang is the language of the runes, as Style.Lang; "" keeps the
	// text's.
	Lang string
	// ObjectWidth and ObjectHeight, when ObjectWidth is set, make each
	// rune of the span, an object replacement character (U+FFFC), an
	// inline object: a box that wide, standing that high on the baseline,
	// which lines break around and which draws no glyph, as an image in a
	// rich text's line (Glyph.Object). ObjectDescent extends the box that
	// far below the baseline, as math's subscripts and fractions go.
	ObjectWidth, ObjectHeight, ObjectDescent float32
	// BaselineShift raises the span's glyphs and objects that many DIPs
	// above the baseline, or lowers them when negative, as superscripts
	// and subscripts are; the line makes room for them.
	BaselineShift float32
	// PaddingX widens the span that many DIPs at both ends of each line's
	// piece of it, as the horizontal padding of CSS's inline boxes with
	// box-decoration-break: clone: the glyphs move in, and the line, which
	// breaks to fit it, is that much wider.
	PaddingX float32
	// PaddingStart widens the span that many DIPs more at the start of
	// each line's piece of it, past PaddingX, as CSS's
	// padding-inline-start: the left of a left-to-right piece, the right
	// of a right-to-left one. Room for an icon drawn before the span, a
	// link's site's.
	PaddingStart float32
}

// style returns the style of the span's runes in a text of style base.
func (sp Span) style(base Style) Style {
	s := base
	if sp.Family != "" {
		s.Family = sp.Family
	}
	if sp.Size > 0 {
		s.Size = sp.Size
	}
	if sp.Weight > 0 {
		s.Weight = sp.Weight
	}
	if sp.Italic {
		s.Italic = true
	}
	if sp.LetterSpacing != 0 || sp.SpacingSet {
		s.LetterSpacing = sp.LetterSpacing
	}
	if sp.Features != "" {
		s.Features = sp.Features
	}
	if sp.Lang != "" {
		s.Lang = sp.Lang
	}
	return s
}

// EncodeSpans writes spans for Params.Spans, which, as a string, keeps
// Params a value layouts are cached by.
func EncodeSpans(spans []Span) string {
	var b []byte
	str := func(s string) {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	for _, sp := range spans {
		b = binary.AppendUvarint(b, uint64(max(sp.End, 0)))
		str(sp.Family)
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.Size))
		b = binary.AppendUvarint(b, uint64(max(sp.Weight, 0)))
		// Italics, a letter spacing set, and whether a baseline shift and
		// a padding follow: other spans' keys stay short.
		var flags byte
		if sp.Italic {
			flags |= 1
		}
		if sp.BaselineShift != 0 {
			flags |= 2
		}
		if sp.SpacingSet {
			flags |= 4
		}
		if sp.PaddingX != 0 {
			flags |= 8
		}
		if sp.PaddingStart != 0 {
			flags |= 16
		}
		b = append(b, flags)
		if sp.BaselineShift != 0 {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.BaselineShift))
		}
		if sp.PaddingX != 0 {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.PaddingX))
		}
		if sp.PaddingStart != 0 {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.PaddingStart))
		}
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.LetterSpacing))
		str(sp.Features)
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.ObjectWidth))
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.ObjectHeight))
		if sp.ObjectWidth != 0 {
			// Only objects have a descent: other spans' keys stay short.
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.ObjectDescent))
		}
		str(sp.Lang)
	}
	return string(b)
}

// DecodeSpans reads what EncodeSpans wrote.
func DecodeSpans(s string) []Span {
	if s == "" {
		return nil
	}
	b := []byte(s)
	var out []Span
	uvarint := func() int {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			b = nil
			return 0
		}
		b = b[n:]
		return int(v)
	}
	str := func() string {
		n := uvarint()
		if n > len(b) {
			b = nil
			return ""
		}
		s := string(b[:n])
		b = b[n:]
		return s
	}
	f32 := func() float32 {
		if len(b) < 4 {
			b = nil
			return 0
		}
		v := math.Float32frombits(binary.LittleEndian.Uint32(b))
		b = b[4:]
		return v
	}
	for len(b) > 0 {
		var sp Span
		sp.End = uvarint()
		sp.Family = str()
		sp.Size = f32()
		sp.Weight = uvarint()
		var flags byte
		if len(b) > 0 {
			flags = b[0]
			b = b[1:]
		}
		sp.Italic = flags&1 != 0
		sp.SpacingSet = flags&4 != 0
		if flags&2 != 0 {
			sp.BaselineShift = f32()
		}
		if flags&8 != 0 {
			sp.PaddingX = f32()
		}
		if flags&16 != 0 {
			sp.PaddingStart = f32()
		}
		sp.LetterSpacing = f32()
		sp.Features = str()
		sp.ObjectWidth = f32()
		sp.ObjectHeight = f32()
		if sp.ObjectWidth != 0 {
			sp.ObjectDescent = f32()
		}
		sp.Lang = str()
		if b == nil {
			break
		}
		out = append(out, sp)
	}
	return out
}

// spansIn returns the spans of runes start to end of a text, with their
// ends relative to start.
func spansIn(spans []Span, start, end int) []Span {
	var out []Span
	from := 0
	for _, sp := range spans {
		s0 := from
		from = max(sp.End, from)
		if from <= start {
			continue
		}
		if s0 >= end {
			break
		}
		sp.End = min(from, end) - start
		out = append(out, sp)
	}
	return out
}

// Layout is shaped and wrapped text. Positions are in DIPs relative to the
// top-left corner of the text.
type Layout struct {
	Params Params
	Runes  []rune
	Lines  []Line
	// Width is the width of the longest line, the first line's indent
	// included, Height the sum of the line heights.
	Width, Height float32
	// Params.Layout caches (boundaries) and Line.{carets, stops, upstream} are
	// populated lazily under lazyMu to permit concurrent hit testing/caret calls.
	lazyMu     unsafe.Pointer // *sync.Mutex
	boundaries []int          // retained whole-grapheme offsets for visual navigation
	decoCache  map[decoCacheKey][]Stroke
	// Truncated reports that MaxLines cut the text.
	Truncated bool
	gen       uint64
	validUTF8 bool
	inCache   bool
	fonts     []*Font
}

type decoCacheKey struct {
	li, i, j int
	scale    uint32
	d        Decoration
	thick    uint32
	offset   uint32
	hasOff   bool
}

func (l *Layout) lazyLocker() *sync.Mutex {
	p := atomic.LoadPointer(&l.lazyMu)
	if p != nil {
		return (*sync.Mutex)(p)
	}
	mu := new(sync.Mutex)
	if atomic.CompareAndSwapPointer(&l.lazyMu, nil, unsafe.Pointer(mu)) {
		return mu
	}
	return (*sync.Mutex)(atomic.LoadPointer(&l.lazyMu))
}

// Line is a line of a Layout.
type Line struct {
	// X, Y, Width and Height are the line's box; X includes the alignment.
	X, Y, Width, Height float32
	// Baseline is the y of the baseline; Ascent and Descent the extent of
	// the fonts above and below it.
	Baseline, Ascent, Descent float32
	// GlyphYOffset and GlyphClusterOffset are added when reading each entry of
	// Glyphs (via Line.GlyphY and Line.GlyphCluster) so incremental updates can
	// reuse untouched suffix lines in O(1) without cloning their Glyph slices.
	GlyphYOffset float32
	// padding is the room the padding of spans' pieces takes in the line
	// (Span.PaddingX).
	padding float32
	// RTL reports a right-to-left paragraph.
	RTL bool
	// Start and End are the line's runes; a newline ending it is not
	// included.
	Start, End         int
	GlyphClusterOffset int
	// Glyphs are in visual order, from the left, on every engine: X
	// ascends but for shaping offsets, and Cluster descends through a
	// right-to-left run (Glyph.RTL). The glyphs of a cluster are next to
	// each other.
	Glyphs []Glyph
	edit   *lineEdit
}

type lineEdit struct {
	carets   []float32
	stops    []caretStop
	upstream []float32
}

func (l *Line) ensureEdit() *lineEdit {
	if l.edit == nil {
		l.edit = new(lineEdit)
	}
	return l.edit
}

// GlyphY returns g's baseline Y position in layout coordinates.
func (l *Line) GlyphY(g Glyph) float32 { return g.Y + l.GlyphYOffset }

// GlyphCluster returns g's rune cluster index in the owning Layout, preserving
// negative sentinel values unchanged.
func (l *Line) GlyphCluster(g Glyph) int {
	if g.Cluster < 0 {
		return g.Cluster
	}
	return g.Cluster + l.GlyphClusterOffset
}

// Glyph is a positioned glyph.
type Glyph struct {
	Font *Font
	ID   uint32
	// Size is the font size in DIPs.
	Size float32
	// X is the glyph's drawing origin, including shaping offsets, Y its
	// baseline. Advance moves the pen independently of those offsets.
	X, Y    float32
	Advance float32
	// RTL marks a glyph of a right-to-left run, whose cluster's first
	// rune is on its right.
	RTL bool
	// Object marks the box of an inline object (Span.ObjectWidth), which
	// draws no glyph: what shows there is the caller's.
	Object bool
	// Cluster is the first rune of the glyph's cluster, Runes how many
	// runes the cluster holds; glyphs of the ellipsis have Runes 0.
	Cluster, Runes int
}

type engineBox struct {
	e          engine
	concurrent bool
}

// System lays out text and rasterizes glyphs with the system's own text
// engine. Use Shared.
type System struct {
	mu               sync.Mutex // guards layouts, fonts, shaping scratch, and decoration metrics (always lock before pool.mu)
	eng              engine
	concurrentRaster bool // initialized before engReady.Store(true)
	engReady         atomic.Bool
	engBox           atomic.Pointer[engineBox]
	closed           atomic.Bool
	lockedLayout     bool // protected by pool.mu across Lock/Unlock for non-concurrent engines
	// uiFamily is the family system-ui stands for where the engine does
	// not know it (SetUIFamily), and rendering the desktop's settings for
	// rasterizing text, if the app gave them (SetFontRendering).
	uiFamily  string
	rendering *[3]string
	// families are the system's font families as FontFamilies last listed
	// them, while listed; RegisterFont forgets them, counting familiesGen.
	families    []FontFamily
	listed      bool
	familiesGen uint64
	// lang is the language of texts whose style names none (SetLanguage).
	lang string
	// apart is a System New made, which takes the app's fonts
	// (RegisterAppFont) itself: appFonts of them so far.
	apart           bool
	sharedPool      bool
	hasPrivateFonts bool
	id              uint64
	appFonts        int
	// closer has the engine of a System New made close once the System is
	// unreachable (closeWhenUnreachable), so that apps that make none do
	// not link closing engines; closeNow closes it at once instead
	// (CloseEngine).
	closer   func(s *System)
	closeNow func()
	// fonts caches the font of each style.
	fonts map[Style]*Font

	// Layouts are kept by recency within a memory budget, not by how
	// many frames a scrolling window has drawn.
	layouts        map[Params]*cached
	oldest, newest *cached
	layoutBytes    int
	frame          uint64
	layoutTTL      uint64
	// made counts the layouts made (LayoutsMade), and gen the times the
	// system forgot its layouts (Generation).
	made, gen  uint64
	fontUseSeq atomic.Uint64

	// Fonts and glyph/shape atlases live in pool so multiple Systems (windows,
	// flyouts) on one GPU device can share warm glyph and color atlas pages.
	pool *AtlasPool
	// MaskAtlas, ShapeAtlas, and ColorAtlas expose the pool's paged atlases.
	MaskAtlas, ShapeAtlas, ColorAtlas *atlas.PagedAtlas
	// Buffers layouts reuse: the first runes of clusters (line), and the
	// advances and text of a line ending with an ellipsis (ellipsize).
	starts     []int
	advances   []float32
	ellipsized []rune
	// marks caches the width of the ellipsis of each style.
	marks map[markKey]float32
}

type markKey struct {
	style Style
	mark  string // Params.Ellipsis
	rtl   bool
	// space keys the advance of a space of the style instead (tabStop).
	space bool
}

// cached is a layout, with room for one line, as most layouts have, and
// the frame that used it last.
type cached struct {
	layout     Layout
	line       [1]Line
	used       uint64
	bytes      int
	prev, next *cached
}

var nextSystemID atomic.Uint64

var shared = sync.OnceValue(newSystem)

func newSystem() *System {
	return newSystemWithPool(nil)
}

func newSystemWithPool(pool *AtlasPool) *System {
	sharedPool := pool != nil
	if pool == nil {
		pool = NewAtlasPool(AtlasPoolOptions{})
	}
	return &System{
		id:         nextSystemID.Add(1),
		sharedPool: sharedPool,
		fonts:      map[Style]*Font{},
		layouts:    map[Params]*cached{},
		marks:      map[markKey]float32{},
		pool:       pool,
		MaskAtlas:  pool.Mask,
		ShapeAtlas: pool.Shape,
		ColorAtlas: pool.Color,
	}
}

// Pool returns the AtlasPool backing this System's glyph, shape, and color sheets.
func (s *System) Pool() *AtlasPool { return s.pool }

// Pin pins the page holding g against eviction and shrink until Unpin is called
// a matching number of times.
func (s *System) Pin(g GlyphImage) bool { return s.pool.Pin(g) }

// Unpin decrements the pin count on the page holding g.
func (s *System) Unpin(g GlyphImage) bool { return s.pool.Unpin(g) }

// Shared returns the process-wide text system.
func Shared() *System { return shared() }

// New returns a text system apart from the shared one with an isolated AtlasPool.
func New() *System {
	s := newSystemWithPool(nil)
	s.apart = true
	s.closer = closeWhenUnreachable
	return s
}

// NewWithPool returns a text system with its own layout caches that shares pool's
// glyph, shape, and color atlas pages with other Systems on the same GPU device.
func NewWithPool(pool *AtlasPool) *System {
	s := newSystemWithPool(pool)
	s.apart = true
	s.closer = closeWhenUnreachable
	return s
}

// Reuse readies a System New made, which a window drew in, for another
// window, as a Tester takes the one an earlier Tester left.
func (s *System) Reuse() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lang != "" {
		s.lang = ""
		s.gen++
		s.clearLayouts()
		clear(s.marks)
	}
	if k, ok := s.eng.(shapingKeeper); ok {
		k.releaseShaping()
	}
	s.frame += liveLayoutFrames
	if !s.sharedPool {
		s.pool.mu.Lock()
		s.pool.resetAllLocked()
		s.MaskAtlas, s.ShapeAtlas, s.ColorAtlas = s.pool.Mask, s.pool.Shape, s.pool.Color
		s.pool.mu.Unlock()
	} else {
		s.lang = ""
		clear(s.fonts)
	}
}

// appFonts are the fonts the app registered for all its text
// (RegisterAppFont), which each System New makes takes in turn, each
// once: register serializes RegisterAppFont, which leaves out a font
// already there.
var appFonts struct {
	mu       sync.Mutex
	register sync.Mutex
	fonts    []appFontData
}

type appFontData struct {
	data   []byte
	family string
}

// RegisterAppFont registers a font in Shared, as its RegisterFont does,
// and in every System New makes: before it lays out text, or at its next
// layout when it was made before. A Tester's window, which shapes in a
// System of its own, then draws the app's fonts as its windows do.
//
// Registering again the same data under the same family does nothing:
// each System, Shared too, would otherwise register it again, as a test
// package's Testers each would (#1902). The data is kept, and must not
// change afterwards.
func RegisterAppFont(data []byte, family string) error {
	appFonts.register.Lock()
	defer appFonts.register.Unlock()
	if hasAppFont(data, family) {
		return nil
	}
	if err := Shared().RegisterFont(data, family); err != nil {
		return err
	}
	appFonts.mu.Lock()
	appFonts.fonts = append(appFonts.fonts, appFontData{data, family})
	appFonts.mu.Unlock()
	return nil
}

// hasAppFont reports whether the app registered data under family
// already (RegisterAppFont).
func hasAppFont(data []byte, family string) bool {
	appFonts.mu.Lock()
	defer appFonts.mu.Unlock()
	return slices.ContainsFunc(appFonts.fonts, func(f appFontData) bool {
		return f.family == family && bytes.Equal(f.data, data)
	})
}

// takeAppFonts registers in a System New made the app's fonts registered
// since it last looked (RegisterAppFont). s.mu is held.
func (s *System) takeAppFonts() {
	if !s.apart {
		return
	}
	appFonts.mu.Lock()
	fonts := appFonts.fonts[s.appFonts:]
	s.appFonts = len(appFonts.fonts)
	appFonts.mu.Unlock()
	if len(fonts) == 0 {
		return
	}
	for _, f := range fonts {
		// Shared's engine read it already.
		_ = s.engine().register(f.data, f.family)
	}
	s.fontsChanged()
}

// engine starts the system's text engine on first use. s.mu must be held.
func (s *System) engine() engine {
	if s.eng == nil {
		s.start(newEngine())
	} else if !s.engReady.Load() {
		s.concurrentRaster = isConcurrentRaster(s.eng)
		s.engBox.Store(&engineBox{e: s.eng, concurrent: s.concurrentRaster})
		s.engReady.Store(true)
	}
	return s.eng
}

// ensureEngine initializes s.eng if needed without requiring callers to hold s.mu.
// Returns nil after CloseEngine. Must never be called while holding pool.mu.
func (s *System) ensureEngine() engine {
	if s.closed.Load() {
		return nil
	}
	if box := s.engBox.Load(); box != nil {
		return box.e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return nil
	}
	return s.engine()
}

// start makes e the system's engine. The engine of a System New made
// closes once the System is unreachable (closer); Shared's lives as long
// as the process. s.mu must be held.
func (s *System) start(e engine) {
	s.eng = e
	s.concurrentRaster = isConcurrentRaster(e)
	if s.closer != nil {
		s.closer(s)
	}
	if u, ok := e.(uiFamilySetter); ok {
		u.setUIFamily(s.uiFamily)
	}
	if f, ok := e.(fontRenderer); ok && s.rendering != nil {
		r := s.rendering
		f.setFontRendering(r[0], r[1], r[2])
	}
	s.engBox.Store(&engineBox{e: e, concurrent: s.concurrentRaster})
	s.engReady.Store(true)
}

// maxFonts is how many Fonts an engine keeps before the System lets them
// go: a Font holds a font of the system at one size.
const maxFonts = 512

// fontForgetter is an engine whose Fonts the System lets go of when they
// are many. forgetFonts forgets the Fonts made so far without releasing
// their native fonts, which layouts kept elsewhere may still draw with;
// releaseFonts releases those of the Fonts nothing refers to anymore
// (nativeFonts).
type fontForgetter interface {
	fontCount() int
	forgetFonts()
	releaseFonts()
}

// engineCloser is an engine holding what a System New made gives back
// once unreachable: a Tester's window makes one, and a test binary
// hundreds, which on Linux kept as many Pango font maps, each with a
// thread of fontconfig's (#1902). close releases it on a cleanup
// goroutine of the runtime (closeWhenUnreachable), when nothing uses the
// engine anymore; the engine must not refer to its System, which would
// then stay reachable for good. Layouts kept elsewhere may still hold its
// Fonts (nativeFonts.closeFonts).
type engineCloser interface{ close() }

// closeWhenUnreachable has the engine of s closed once s is unreachable.
func closeWhenUnreachable(s *System) {
	if c, ok := s.eng.(engineCloser); ok {
		left := runtime.AddCleanup(s, closeEngine, c)
		s.closeNow = func() {
			left.Stop()
			closeEngine(c)
		}
	}
}

// CloseEngine closes the engine of a System New made at once, on the
// caller's goroutine, rather than once the System is unreachable on a
// cleanup goroutine of the runtime, as package ui does with the text
// systems of ended Testers it doesn't keep. Nothing may use the System
// after.
func (s *System) CloseEngine() {
	s.mu.Lock()
	s.pool.mu.Lock()
	s.closed.Store(true)
	s.engBox.Store(nil)
	s.engReady.Store(false)
	f := s.closeNow
	s.closeNow = nil
	if f != nil {
		f()
	}
	s.eng = nil
	s.pool.mu.Unlock()
	s.mu.Unlock()
}

// closeEngine closes an engine whose System is unreachable, one engine at
// a time (closing).
func closeEngine(e engineCloser) {
	closing.Lock()
	defer closing.Unlock()
	e.close()
}

// shapingKeeper is an engine that keeps what shaping a text took across
// frames: endFrame runs after each frame, and releaseShaping as windows go
// idle.
type shapingKeeper interface {
	endFrame()
	releaseShaping()
}

// uiFamilySetter is an engine that takes the family of the desktop's
// interface font from the app.
type uiFamilySetter interface{ setUIFamily(family string) }

// fontRenderer is an engine that takes the desktop's settings for
// rasterizing text from the app (platform.FontRendering).
type fontRenderer interface {
	setFontRendering(antialias, hinting, subpixels string)
}

// SetFontRendering sets how text is rasterized where the system's text
// stack does not know the desktop's settings, as Pango on Linux:
// antialiasing ("none", "gray" or "subpixel"), hinting ("none", "slight",
// "medium" or "full") and the order of the screen's subpixels ("rgb",
// "bgr", "vrgb" or "vbgr"), "" for the default. Other engines ignore it.
func (s *System) SetFontRendering(antialias, hinting, subpixels string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := [3]string{antialias, hinting, subpixels}
	if s.rendering != nil && *s.rendering == r {
		return
	}
	s.rendering = &r
	// An engine started already takes them now, and forgets what it drew.
	if f, ok := s.eng.(fontRenderer); ok {
		f.setFontRendering(antialias, hinting, subpixels)
		s.gen++
		clear(s.fonts)
		s.clearLayouts()
		clear(s.marks)
		s.pool.mu.Lock()
		if s.pool != nil {
			if s.pool.Mask != nil {
				s.pool.Mask.ForceReset()
			}
			if s.pool.Color != nil {
				s.pool.Color.ForceReset()
			}
			clear(s.pool.glyphs)
			s.pool.blankGlyphs = 0
			clear(s.pool.places)
			clear(s.pool.runs)
			s.pool.forgetLeftOutKind(scene.AtlasMask)
			s.pool.forgetLeftOutKind(scene.AtlasColor)
		}
		s.pool.mu.Unlock()
	}
}

// SetUIFamily sets the family "system-ui" stands for where the system's
// text stack does not know the desktop's interface font, as Pango on
// Linux, which finds fontconfig's default sans-serif. Other engines ignore
// it.
func (s *System) SetUIFamily(family string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if family == s.uiFamily {
		return
	}
	s.uiFamily = family
	// An engine started already takes it now, and forgets what it found.
	if u, ok := s.eng.(uiFamilySetter); ok {
		u.setUIFamily(family)
		s.gen++
		clear(s.fonts)
		s.clearLayouts()
		clear(s.marks)
	}
}

// SetLanguage sets the language of the texts whose Style names none, a
// BCP 47 tag, or "" for none: the system's text stack then picks glyphs
// and fallback fonts as it does by default, by the user's settings. The
// ui package sets the language the app shows. The layouts made before are
// made anew (Generation).
func (s *System) SetLanguage(tag string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tag == s.lang {
		return
	}
	s.lang = tag
	s.gen++
	s.clearLayouts()
	clear(s.marks)
}

// Language returns the language SetLanguage set.
func (s *System) Language() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lang
}

// SetLayoutTTL configures an optional idle frame TTL for cached layouts in s.
// Zero (the default) disables frame-count expiry so retained layouts rely on
// memory budgets and explicit ReleaseShaping/Forget calls.
func (s *System) SetLayoutTTL(frames uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.layoutTTL = frames
}

// RegisterFont adds a TrueType or OpenType font (or collection) to the
// fonts text can use, under family, or the font's own family name when
// family is empty.
func (s *System) RegisterFont(data []byte, family string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.engine().register(data, family); err != nil {
		return err
	}
	s.hasPrivateFonts = true
	s.fontsChanged()
	return nil
}

// fontsChanged forgets what the fonts registered so far made. s.mu is
// held.
func (s *System) fontsChanged() {
	// The system's families may hold the app's under their own names.
	s.families, s.listed = nil, false
	s.familiesGen++
	s.gen++
	clear(s.fonts)
	s.clearLayouts()
	clear(s.marks)
}

// A FontFamily is a font family text can use.
type FontFamily struct {
	Name string
	// Monospaced is whether its regular font gives every character the
	// same advance.
	Monospaced bool
	// Registered is whether the app registered it (RegisterFont).
	Registered bool
}

// FontFamilies lists the families text can use: the app's registered ones
// first, under the names it gave them, or their own when it gave none,
// then the system's, each once and sorted without regard to case. The
// system's are listed once, outside the lock, and kept until RegisterFont.
func (s *System) FontFamilies() []FontFamily {
	s.mu.Lock()
	s.takeAppFonts()
	app := s.engine().appFamilies()
	system, listed, gen := s.families, s.listed, s.familiesGen
	var list func() []FontFamily
	if !listed {
		list = s.eng.systemFamilies()
	}
	s.mu.Unlock()
	if !listed {
		if list != nil {
			system = list()
		}
		s.mu.Lock()
		if s.familiesGen == gen {
			s.families, s.listed = system, true
		}
		s.mu.Unlock()
	}
	seen := map[string]int{} // the index of each family, by lowercased name
	var out []FontFamily
	add := func(families []FontFamily, registered bool) {
		from := len(out)
		for _, f := range families {
			key := strings.ToLower(f.Name)
			i, ok := seen[key]
			switch {
			case f.Name == "":
			case !ok:
				f.Registered = registered
				seen[key] = len(out)
				out = append(out, f)
			case i >= from:
				// Fonts of one family, as its bold after its regular: it is
				// monospaced if one of them is.
				out[i].Monospaced = out[i].Monospaced || f.Monospaced
			}
		}
		slices.SortFunc(out[from:], func(a, b FontFamily) int {
			return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
		})
	}
	add(app, true)
	add(system, false)
	return out
}

// Preload starts the text engine and finds the system UI font, which the
// first layout otherwise waits for.
func (s *System) Preload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.font(Style{})
}

// forgetAll lets go of the fonts and what refers to them.
func (s *System) forgetAll(f fontForgetter) {
	s.gen++
	s.clearLayouts()
	clear(s.marks)
	clear(s.fonts)
	if !s.sharedPool {
		s.pool.mu.Lock()
		clear(s.pool.glyphs)
		s.pool.blankGlyphs = 0
		clear(s.pool.places)
		clear(s.pool.runs)
		s.pool.mu.Unlock()
	}
	f.forgetFonts()
}

// Forget lets go of what the System can make again: layouts, fonts, glyphs,
// as the system runs short of memory.
func (s *System) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.eng.(fontForgetter); ok {
		s.forgetAll(f)
		f.releaseFonts()
	}
}

// EndFrame forgets evicted fonts, oversized cached layouts, and optional TTL
// entries after each frame. Shared AtlasPool frame counters are stepped once by
// the pool owner via AtlasPool.EndFrame.
func (s *System) EndFrame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sharedPool {
		s.pool.EndFrame()
	}

	s.frame++
	if k, ok := s.eng.(shapingKeeper); ok {
		k.endFrame()
	}
	f, ok := s.eng.(fontForgetter)
	if ok {
		f.releaseFonts()
	}
	if ok && f.fontCount() > maxFonts {
		if trimmer, ok := s.eng.(fontTrimmer); ok {
			evicted := trimmer.trimFonts(3 * maxFonts / 4)
			if len(evicted) > 0 {
				gone := make(map[*Font]struct{}, len(evicted))
				for _, ef := range evicted {
					gone[ef] = struct{}{}
				}
				for k, sf := range s.fonts {
					if _, ok := gone[sf]; ok {
						delete(s.fonts, k)
					}
				}
				if s.pool != nil {
					s.pool.mu.Lock()
					s.pool.deleteFontEntriesLocked(evicted)
					s.pool.mu.Unlock()
				}
			}
		} else {
			s.forgetAll(f)
			return
		}
	}
	for s.oldest != nil && s.overLayoutBudget(0) {
		s.removeLayout(s.oldest)
	}
	if s.layoutTTL > 0 {
		for s.oldest != nil && s.frame-s.oldest.used > s.layoutTTL {
			s.removeLayout(s.oldest)
		}
	}
}

// ReleaseShaping lets go of what the engine keeps of text shaped lately, and
// shrinks oversized transient shape atlases while keeping glyph atlases warm.
func (s *System) ReleaseShaping() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, ok := s.eng.(shapingKeeper); ok {
		k.releaseShaping()
	}
	s.pool.mu.Lock()
	s.pool.shrinkShapeAtlasLocked()
	s.pool.mu.Unlock()
}

// TrimMemory releases shaping state and shrinks unpinned cold glyph, shape,
// and color atlas pages under memory pressure.
func (s *System) TrimMemory() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, ok := s.eng.(shapingKeeper); ok {
		k.releaseShaping()
	}
	s.pool.mu.Lock()
	s.pool.shrinkAtlasesLocked()
	s.pool.mu.Unlock()
}

// Layout shapes and wraps p.Text. The result is shared and must not be
// modified.
func (s *System) Layout(p Params) *Layout { return s.LayoutFrom(nil, p) }

// IntrinsicWidths computes p's min-content and max-content widths (in DIPs) in a
// single shaping pass cached in s for subsequent Layout / LayoutFrom calls.
func (s *System) IntrinsicWidths(p Params) (minW, maxW float32) {
	if s == nil || p.Text == "" {
		return 0, 0
	}
	up := unwrappedParams(p)
	up.MaxLines = 0
	l := s.Layout(up)
	if l == nil {
		return 0, 0
	}
	if l.Width > 0 && !math.IsNaN(float64(l.Width)) {
		maxW = l.Width
	}
	if p.NoWrap {
		return maxW, maxW
	}

	indent := max(p.Indent, 0)
	firstSegLine0 := true
	for li := range l.Lines {
		line := &l.Lines[li]
		var wordW float32
		flushWord := func() {
			if li == 0 && firstSegLine0 && indent > 0 {
				wordW += indent
				firstSegLine0 = false
			}
			if wordW > minW {
				minW = wordW
			}
			wordW = 0
		}
		for gi := range line.Glyphs {
			g := &line.Glyphs[gi]
			adv := g.Advance
			if math.IsNaN(float64(adv)) || adv < 0 {
				adv = 0
			}
			if g.Object {
				flushWord()
				wordW = adv
				flushWord()
				continue
			}
			var r rune
			if c := line.GlyphCluster(*g); c >= 0 && c < len(l.Runes) {
				r = l.Runes[c]
			}
			if unicode.IsSpace(r) {
				flushWord()
				if li == 0 && firstSegLine0 {
					firstSegLine0 = false
				}
				continue
			}
			if StandsAlone(r) && g.Runes <= 1 {
				flushWord()
				wordW = adv
				flushWord()
				continue
			}
			wordW += adv
		}
		flushWord()
	}
	if minW > maxW {
		minW = maxW
	}
	if minW < 0 || math.IsNaN(float64(minW)) {
		minW = 0
	}
	return minW, maxW
}

const largeIncrementalBypassBytes = 16 << 10

func realignCached(l *Layout, p Params) *cached {
	c := &cached{
		layout: Layout{
			Params:    l.Params,
			Runes:     l.Runes,
			Lines:     l.Lines,
			Width:     l.Width,
			Height:    l.Height,
			Truncated: l.Truncated,
			gen:       l.gen,
			validUTF8: l.validUTF8,
			fonts:     l.fonts,
		},
		bytes: int(unsafe.Sizeof(cached{})),
	}
	c.layout.Params.Width, c.layout.Params.Justify, c.layout.Params.Balance, c.layout.Params.Pretty = p.Width, p.Justify, p.Balance, p.Pretty
	c.bytes += realign(&c.layout, l)
	return c
}

// LayoutFrom lays out p as Layout does, from l, if not nil, a layout of the
// same text at another width, as a box growing or shrinking lays its text
// out at each width: where l wraps none of its lines and fits p's width, p
// lays out alike, its lines aligned anew, rather than shaped again; at the
// left of their box, it shares them. So does the text's layout without a
// width, once made.
func (s *System) LayoutFrom(l *Layout, p Params) *Layout {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takeAppFonts()
	if l != nil && l.gen == s.gen && len(p.Text) > largeIncrementalBypassBytes {
		if l.Params == p {
			return l
		}
		if l.inCache {
			if prevC, ok := s.layouts[l.Params]; ok {
				s.removeLayout(prevC)
			}
		}
		clonedP := cloneParamsStrings(p, false)
		if cInc := s.layoutIncremental(l, clonedP); cInc != nil {
			return &cInc.layout
		}
		if alike(l, p) {
			return &realignCached(l, clonedP).layout
		}
		c := s.layout(clonedP)
		return &c.layout
	}
	if c, ok := s.layouts[p]; ok {
		s.useLayout(c)
		return &c.layout
	}
	var c *cached
	var superseded *cached
	if l != nil && alike(l, p) {
		c = realignCached(l, p)
	} else {
		// Clone strings before caching so a cached excerpt never pins a larger backing string.
		clonedP := cloneParamsStrings(p, true)
		if l != nil {
			if cInc := s.layoutIncremental(l, clonedP); cInc != nil {
				c = cInc
				c.bytes = layoutBytes(c)
				if l.inCache {
					superseded = s.layouts[l.Params]
				}
			}
		}
		if c == nil {
			var u *cached
			if l == nil {
				if uc, ok := s.layouts[unwrappedParams(p)]; ok && p.Width > 0 && alike(&uc.layout, p) {
					s.useLayout(uc)
					u = uc
				}
			}
			if u != nil {
				c = realignCached(&u.layout, p)
			} else {
				c = s.layout(clonedP)
				c.bytes = layoutBytes(c)
			}
		}
	}
	if superseded != nil && superseded.bytes > 128<<10 {
		s.removeLayout(superseded)
	}
	// A large paragraph is kept only where it fits next to the layouts
	// recent frames used: evicting those for it would have the ordinary
	// labels and lines of other windows laid out again. Otherwise it still
	// lays out correctly, every time.
	if c.bytes <= maxLayoutBytes || c.bytes <= maxLargeLayoutBytes && s.roomBesideLive(c.bytes) {
		for s.oldest != nil && (s.overLayoutBudget(c.bytes) || len(s.layouts) >= maxLayouts) {
			s.removeLayout(s.oldest)
		}
		c.layout.inCache = true
		s.layouts[c.layout.Params] = c
		s.layoutBytes += c.bytes
		s.useLayout(c)
	}
	return &c.layout
}

func cloneParamsStrings(p Params, cloneText bool) Params {
	if cloneText && len(p.Text) <= 64<<10 {
		p.Text = strings.Clone(p.Text)
	}
	p.Spans = strings.Clone(p.Spans)
	p.Ellipsis = strings.Clone(p.Ellipsis)
	p.Style.Family = strings.Clone(p.Style.Family)
	p.Style.Features = strings.Clone(p.Style.Features)
	p.Style.Lang = strings.Clone(p.Style.Lang)
	return p
}

// alike reports whether p lays out as l, of the same text, but for where
// its alignment puts its lines (realign): l wraps none of them, MaxLines
// cuts none, and they fit p's width, or p does not wrap them.
func alike(l *Layout, p Params) bool {
	q := l.Params
	if q.MaxLines > 0 || unwrappedParams(q) != unwrappedParams(p) || !p.NoWrap && p.Width > 0 && l.Width > p.Width {
		return false
	}
	for _, line := range l.Lines {
		if line.End < len(l.Runes) && l.Runes[line.End] != '\n' {
			return false // wrapped
		}
	}
	return true
}

// realign moves the lines of n, a copy of l laid out at another width, as
// their alignment puts them in their box at that width, copying those it
// moves, and returns how many bytes it copied.
func realign(n, l *Layout) int {
	if len(l.Lines) == 0 {
		return 0
	}
	// Copy Line headers so lazy carets/stops/upstream caches never mutate l.
	n.Lines = slices.Clone(l.Lines)
	for i := range n.Lines {
		n.Lines[i].edit = nil
	}
	bytes := len(n.Lines) * int(unsafe.Sizeof(Line{}))
	box := func(p Params) float32 {
		if p.Width > 0 {
			return p.Width
		}
		return l.Width
	}
	from, to := box(l.Params), box(n.Params)
	if from == to {
		return bytes
	}
	for i := range l.Lines {
		d := alignedAt(l, i, n.Params, to) - alignedAt(l, i, l.Params, from)
		if d == 0 {
			continue
		}
		line := &n.Lines[i]
		line.X += d
		line.Glyphs = slices.Clone(line.Glyphs)
		for j := range line.Glyphs {
			line.Glyphs[j].X += d
		}
		bytes += len(line.Glyphs) * int(unsafe.Sizeof(Glyph{}))
	}
	return bytes
}

// alignedAt returns how far right of its box's left line i of l is, laid
// out with p in a box as wide as box, as layout aligns it.
func alignedAt(l *Layout, i int, p Params, box float32) float32 {
	line := &l.Lines[i]
	lo, hi := float32(0), box
	if indent := max(p.Indent, 0); i == 0 {
		if line.RTL {
			hi -= indent
		} else {
			lo += indent
		}
	}
	align := p.Align
	if line.RTL {
		switch align {
		case Start:
			align = End
		case End:
			align = Start
		}
	}
	switch align {
	case Center:
		return lo + (hi-lo-line.Width)/2
	case End, Right:
		return hi - line.Width
	}
	return lo
}

// unwrappedParams returns p without a width.
func unwrappedParams(p Params) Params {
	p.Width, p.Justify, p.Balance, p.Pretty = 0, false, false, false
	return p
}

// The memory estimate includes text, shaped glyphs and room for lazy caret
// geometry. A count limit also bounds the map for many very short labels.
// A layout above maxLayoutBytes is kept, up to maxLargeLayoutBytes, only
// within the live budget beside the layouts recent frames used.
const (
	liveLayoutFrames    = 8
	maxLiveLayoutBytes  = 64 << 20
	maxLayoutBytes      = 8 << 20
	maxLargeLayoutBytes = maxLiveLayoutBytes / 2
	maxLayouts          = 4096
)

// roomBesideLive tells whether n more bytes fit within the live budget by
// evicting only layouts no frame used within liveLayoutFrames. The list
// is in order of use, so those are the oldest.
func (s *System) roomBesideLive(n int) bool {
	free, count := maxLiveLayoutBytes-s.layoutBytes, len(s.layouts)
	for c := s.oldest; free < n || count >= maxLayouts; c = c.next {
		if c == nil || s.frame-c.used < liveLayoutFrames {
			return false
		}
		free, count = free+c.bytes, count-1
	}
	return true
}

// Above the ordinary budget, keep layouts used within a few global frames:
// otherwise sequential reuse of a larger working set evicts each layout just
// before its next use. The hard cap and entry limit still apply to live text.
// EndFrame also trims excess once later frames stop using it; no timer runs
// while all windows are idle.
func (s *System) overLayoutBudget(n int) bool {
	return s.layoutBytes+n > maxLiveLayoutBytes ||
		s.layoutBytes+n > maxLayoutBytes && s.oldest != nil && s.frame-s.oldest.used >= liveLayoutFrames
}

func layoutBytes(c *cached) int {
	l, p := &c.layout, c.layout.Params
	n := int(unsafe.Sizeof(*c)+unsafe.Sizeof(p)) + len(p.Text) + len(p.Spans) + len(p.Ellipsis) + len(p.Style.Family) + len(p.Style.Features) + len(p.Style.Lang)
	n += cap(l.Runes) * int(unsafe.Sizeof(rune(0)))
	if cap(l.Lines) > 1 {
		n += cap(l.Lines) * int(unsafe.Sizeof(Line{}))
	}
	// Selection can create boundaries, caret positions and visual stops
	// after insertion; reserve their room before caching the layout.
	n += (len(l.Runes) + 1) * int(unsafe.Sizeof(int(0)))
	for _, line := range l.Lines {
		n += cap(line.Glyphs) * int(unsafe.Sizeof(Glyph{}))
		n += (line.End - line.Start + 1) * 2 * int(unsafe.Sizeof(float32(0))+unsafe.Sizeof(caretStop{}))
	}
	return n
}

func (s *System) unlinkLayout(c *cached) {
	if c.prev != nil {
		c.prev.next = c.next
	} else {
		s.oldest = c.next
	}
	if c.next != nil {
		c.next.prev = c.prev
	} else {
		s.newest = c.prev
	}
	// Returned layouts may outlive the cache. Do not let them retain it.
	c.prev, c.next = nil, nil
}

func (s *System) useLayout(c *cached) {
	c.used = s.frame
	if s.newest == c {
		return
	}
	if c.prev != nil || c.next != nil || s.oldest == c {
		s.unlinkLayout(c)
	}
	c.prev = s.newest
	if s.newest != nil {
		s.newest.next = c
	} else {
		s.oldest = c
	}
	s.newest = c
}

func (s *System) removeLayout(c *cached) {
	c.layout.inCache = false
	s.unlinkLayout(c)
	delete(s.layouts, c.layout.Params)
	s.layoutBytes -= c.bytes
}

func (s *System) clearLayouts() {
	for s.oldest != nil {
		s.oldest.layout.inCache = false
		s.unlinkLayout(s.oldest)
	}
	clear(s.layouts)
	s.layoutBytes = 0
}

// LayoutsMade returns how many layouts the system has made, those Layout
// found in its cache left out.
func (s *System) LayoutsMade() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.made
}

// Generation returns a number that changes whenever the system forgets
// its layouts, as it lets go of its fonts (EndFrame) or takes other ones:
// the layouts it returned before are then to be made anew. Until then they
// still draw, with the fonts they were made with.
func (s *System) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// Shape lays out p.Text as Layout does, but caches nothing, for text that
// its caller keeps or rarely draws twice. The result belongs to the
// caller.
func (s *System) Shape(p Params) *Layout {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takeAppFonts()
	return &s.layout(p).layout
}

// Metrics returns the ascent, descent and default line height of a style.
func (s *System) Metrics(style Style) (ascent, descent, lineHeight float32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takeAppFonts()
	m := metricsOf(s.font(style), style)
	return m.ascent, m.descent, m.lineHeight
}

// CapHeight returns the cap height of a style's font, 0 where its engine
// gives none.
func (s *System) CapHeight(style Style) float32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takeAppFonts()
	return s.font(style).CapHeight
}

// font returns the font of a style.
func (s *System) font(style Style) *Font {
	key := Style{Family: style.Family, Size: style.FontSize(), Weight: style.weight(), Italic: style.Italic}
	if f, ok := s.fonts[key]; ok {
		if f != nil {
			atomic.StoreUint64(&f.lastUsed, s.fontUseSeq.Add(1))
		}
		return f
	}
	key.Family = strings.Clone(style.Family)
	f := s.engine().font(key)
	var rend [3]string
	if s.rendering != nil {
		rend = *s.rendering
	}
	var priv uint64
	if s.hasPrivateFonts {
		priv = s.id
	}
	if f != nil {
		atomic.StoreUint64(&f.lastUsed, s.fontUseSeq.Add(1))
		f.face = glyphFaceKey{
			style:      key,
			uiFamily:   s.uiFamily,
			rendering:  rend,
			privateSys: priv,
			sizeBits:   math.Float32bits(f.Size),
			color:      f.color,
			valid:      true,
		}
	}
	if len(s.fonts) >= 1024 {
		clear(s.fonts)
	}
	s.fonts[key] = f
	return f
}

// lineMetrics are the vertical metrics of a style's lines.
type lineMetrics struct {
	ascent, descent, lineHeight float32
}

func metricsOf(f *Font, style Style) lineMetrics {
	size := style.FontSize()
	m := lineMetrics{ascent: size * 0.8, descent: size * 0.2}
	gap := float32(0)
	if f != nil && f.Ascent > 0 {
		m.ascent, m.descent, gap = f.Ascent, f.Descent, max(f.LineGap, 0)
	}
	m.lineHeight = m.ascent + m.descent + gap
	if style.LineHeight > 0 {
		m.lineHeight = style.LineHeight * size
	}
	return m
}

func (s *System) layout(p Params) *cached {
	s.made++
	s.engine().resetScratch()
	m := metricsOf(s.font(p.Style), p.Style)
	runes := []rune(p.Text)
	var spans []Span
	if p.Spans != "" {
		spans = DecodeSpans(p.Spans)
	}
	c := &cached{layout: Layout{Params: p, Runes: runes, gen: s.gen, validUTF8: utf8.ValidString(p.Text)}}
	l := &c.layout
	// The layout keeps its parameters as they came; the engine shapes in
	// the system's language where they name none.
	if p.Style.Lang == "" {
		p.Style.Lang = s.lang
	}
	if p.Style.TabSize > 0 && strings.ContainsRune(p.Text, '\t') {
		p.Style.tabStop = s.tabStop(p.Style)
	}
	l.Lines = c.line[:0]
	y := float32(0)
	for start := 0; start <= len(runes); {
		end := start
		for end < len(runes) && runes[end] != '\n' {
			end++
		}
		maxLines := 0
		if p.MaxLines > 0 {
			maxLines = p.MaxLines - len(l.Lines)
		}
		var truncated bool
		l.Lines, truncated = s.paragraph(l.Lines, p, spans, runes, start, end, maxLines, end < len(runes), m, &y)
		if truncated {
			l.Truncated = true
			break
		}
		start = end + 1
	}
	indent := max(p.Indent, 0)
	for i, line := range l.Lines {
		if i == 0 {
			line.Width += indent
		}
		l.Width = max(l.Width, line.Width)
	}
	l.Height = y
	// Align each line within the wrap width, or the longest line, the
	// first beside its indent.
	box := l.Width
	if p.Width > 0 {
		box = p.Width
	}
	justify, justified := p.Justify && p.Width > 0 && !p.NoWrap, false
	useSeq := s.fontUseSeq.Add(1)
	var priv uint64
	if s.hasPrivateFonts {
		priv = s.id
	}
	var rend [3]string
	if s.rendering != nil {
		rend = *s.rendering
	}
	var lastFont *Font
	for i := range l.Lines {
		line := &l.Lines[i]
		lo, hi := float32(0), box
		if i == 0 {
			if line.RTL {
				hi -= indent
			} else {
				lo += indent
			}
		}
		align := p.Align
		if line.RTL {
			switch align {
			case Start:
				align = End
			case End:
				align = Start
			}
		}
		var dx float32
		// The last line of a paragraph, and a line an ellipsis ends, keep
		// the alignment.
		last := line.End == len(runes) || runes[line.End] == '\n' || l.Truncated && i == len(l.Lines)-1
		if justify && !last {
			if left, ok := justifyLine(line, runes, hi-lo); ok {
				// Its words fill the room, whatever its whitespace's end.
				align, lo, justified = Left, lo-left, true
			}
		}
		switch align {
		case Center:
			dx = lo + (hi-lo-line.Width)/2
		case End, Right:
			dx = hi - line.Width
		default:
			dx = lo
		}
		if dx != 0 {
			line.X += dx
			for j := range line.Glyphs {
				line.Glyphs[j].X += dx
			}
		}
		for j := range line.Glyphs {
			f := line.Glyphs[j].Font
			if f == nil || f == lastFont {
				continue
			}
			lastFont = f
			if !slices.Contains(l.fonts, f) {
				l.fonts = append(l.fonts, f)
			}
		}
	}
	for _, f := range l.fonts {
		atomic.StoreUint64(&f.lastUsed, useSeq)
		if f.face.valid {
			if priv != 0 {
				f.face.privateSys = priv
			}
			if s.rendering != nil {
				f.face.rendering = rend
			}
		}
	}
	if justified {
		// The lines stretched are as wide as the width, or wider by the
		// whitespace they keep.
		for i, line := range l.Lines {
			if i == 0 {
				line.Width += indent
			}
			l.Width = max(l.Width, line.Width)
		}
	}
	return c
}

func sameIncrementalShapeParams(a, b Params) bool {
	a.Text, b.Text = "", ""
	a.Spans, b.Spans = "", ""
	return a == b
}

func commonSpanPrefixSuffix(a, b []Span, na, nb int) (head, tail int) {
	if len(a) == 0 && len(b) == 0 {
		return na, na
	}
	at := func(spans []Span, n, pos int) (Span, int) {
		i := spanIndex(spans, pos)
		if i == len(spans) {
			return Span{}, n - pos
		}
		sp := spans[i]
		left := sp.End - pos
		sp.End = 0
		return sp, left
	}
	atRev := func(spans []Span, pos int) (Span, int) {
		i := spanIndex(spans, pos)
		if i == len(spans) {
			last := 0
			if len(spans) > 0 {
				last = spans[len(spans)-1].End
			}
			return Span{}, pos - last + 1
		}
		sp := spans[i]
		start := 0
		if i > 0 {
			start = spans[i-1].End
		}
		sp.End = 0
		return sp, pos - start + 1
	}
	n := min(na, nb)
	for head < n {
		sa, la := at(a, na, head)
		sb, lb := at(b, nb, head)
		if sa != sb {
			break
		}
		head += max(min(la, lb), 1)
	}
	head = min(head, n)
	rem := n - head
	for tail < rem {
		sa, la := atRev(a, na-1-tail)
		sb, lb := atRev(b, nb-1-tail)
		if sa != sb {
			break
		}
		tail += max(min(la, lb), 1)
	}
	tail = min(tail, rem)
	return head, tail
}

// layoutIncremental reuses unchanged '\n'-delimited prefix and suffix paragraphs
// from prev when p edits only a localized subset of paragraphs under matching
// style/width/alignment rules.
func (s *System) layoutIncremental(prev *Layout, p Params) *cached {
	if prev == nil || prev.gen != s.gen || len(prev.Lines) <= 1 || len(prev.Runes) == 0 ||
		p.MaxLines > 0 || prev.Truncated || !sameIncrementalShapeParams(prev.Params, p) {
		return nil
	}
	if p.Width <= 0 && p.Align != Left && p.Align != Start {
		return nil
	}
	if p.Width <= 0 && p.Align == Start {
		for i := range prev.Lines {
			if prev.Lines[i].RTL {
				return nil
			}
		}
	}
	oldStr := prev.Params.Text
	newStr := p.Text
	if oldStr == newStr && prev.Params.Spans == p.Spans {
		return nil
	}
	if !strings.ContainsRune(oldStr, '\n') || !strings.ContainsRune(newStr, '\n') {
		return nil
	}
	if !prev.validUTF8 && len(oldStr) != 0 && !utf8.ValidString(oldStr) {
		return nil
	}

	nb := min(len(oldStr), len(newStr))
	hb := 0
	for hb+8 <= nb && oldStr[hb:hb+8] == newStr[hb:hb+8] {
		hb += 8
	}
	for hb < nb && oldStr[hb] == newStr[hb] {
		hb++
	}
	midStartByte := hb
	for midStartByte > 0 && oldStr[midStartByte-1] != '\n' {
		midStartByte--
	}

	sb := 0
	rem := nb - midStartByte
	endO, endN := len(oldStr), len(newStr)
	for sb+8 <= rem && oldStr[endO-sb-8:endO-sb] == newStr[endN-sb-8:endN-sb] {
		sb += 8
	}
	for sb < rem && oldStr[endO-1-sb] == newStr[endN-1-sb] {
		sb++
	}
	oldUnchangedByte := len(oldStr) - sb
	oldTailByte := len(oldStr)
	for pos := oldUnchangedByte; pos < len(oldStr); pos++ {
		if oldStr[pos] == '\n' {
			if pos+1 < len(oldStr) {
				oldTailByte = pos + 1
			}
			break
		}
	}
	tailBytes := len(oldStr) - oldTailByte
	newTailByte := len(newStr) - tailBytes
	if newTailByte < midStartByte || oldTailByte < midStartByte {
		return nil
	}
	if prev.validUTF8 {
		if newTailByte > midStartByte && !utf8.ValidString(newStr[midStartByte:newTailByte]) {
			return nil
		}
	} else if !utf8.ValidString(newStr) {
		return nil
	}

	midStart := 0
	if midStartByte > 0 {
		midStart = utf8.RuneCountInString(oldStr[:midStartByte])
	}
	if midStart > len(prev.Runes) || (midStart > 0 && prev.Runes[midStart-1] != '\n') {
		return nil
	}
	tailRunes := 0
	if tailBytes > 0 {
		tailRunes = utf8.RuneCountInString(oldStr[oldTailByte:])
	}
	oldTailStart := len(prev.Runes) - tailRunes
	if tailRunes > 0 && (oldTailStart <= midStart || oldTailStart >= len(prev.Runes) || prev.Runes[oldTailStart-1] != '\n') {
		oldTailStart = len(prev.Runes)
		tailRunes = 0
		oldTailByte = len(oldStr)
		newTailByte = len(newStr)
		tailBytes = 0
	}

	midRunes := []rune(newStr[midStartByte:newTailByte])
	newRunes := make([]rune, midStart+len(midRunes)+tailRunes)
	copy(newRunes[:midStart], prev.Runes[:midStart])
	copy(newRunes[midStart:], midRunes)
	copy(newRunes[midStart+len(midRunes):], prev.Runes[oldTailStart:])
	newTailStart := midStart + len(midRunes)

	var oldSpans, newSpans []Span
	if prev.Params.Spans != "" {
		oldSpans = DecodeSpans(prev.Params.Spans)
	}
	if p.Spans != "" {
		newSpans = DecodeSpans(p.Spans)
	}
	if len(oldSpans) > 0 || len(newSpans) > 0 {
		sHead, sTail := commonSpanPrefixSuffix(oldSpans, newSpans, len(prev.Runes), len(newRunes))
		for midStart > sHead {
			midStart--
			for midStart > 0 && prev.Runes[midStart-1] != '\n' {
				midStart--
			}
		}
		if tailRunes > 0 {
			minOldTail := len(prev.Runes) - sTail
			for oldTailStart < minOldTail || oldTailStart <= midStart {
				for oldTailStart < len(prev.Runes) && prev.Runes[oldTailStart-1] != '\n' {
					oldTailStart++
				}
				if oldTailStart >= minOldTail && oldTailStart > midStart {
					break
				}
				oldTailStart++
				if oldTailStart >= len(prev.Runes) {
					break
				}
			}
			if oldTailStart >= len(prev.Runes) || prev.Runes[oldTailStart-1] != '\n' {
				oldTailStart = len(prev.Runes)
				tailRunes = 0
			} else {
				tailRunes = len(prev.Runes) - oldTailStart
			}
			newTailStart = len(newRunes) - tailRunes
		}
	}

	prefixLineEnd := 0
	if midStart > 0 {
		prefixLineEnd, _ = slices.BinarySearchFunc(prev.Lines, midStart, func(l Line, target int) int {
			if l.Start < target {
				return -1
			}
			return 1
		})
		if prefixLineEnd == 0 || prev.Lines[prefixLineEnd-1].End != midStart-1 {
			return nil
		}
	}

	suffixLineStart := len(prev.Lines)
	hasSuffix := tailRunes > 0 && oldTailStart > midStart
	if hasSuffix {
		suffixLineStart, _ = slices.BinarySearchFunc(prev.Lines, oldTailStart, func(l Line, target int) int {
			if l.Start < target {
				return -1
			}
			return 1
		})
		if suffixLineStart <= prefixLineEnd || suffixLineStart >= len(prev.Lines) || prev.Lines[suffixLineStart].Start != oldTailStart {
			hasSuffix = false
			suffixLineStart = len(prev.Lines)
		}
	}
	if prefixLineEnd == 0 && !hasSuffix {
		return nil
	}

	s.made++
	s.engine().resetScratch()
	m := metricsOf(s.font(p.Style), p.Style)

	workP := p
	if workP.Style.Lang == "" {
		workP.Style.Lang = s.lang
	}
	if workP.Style.TabSize > 0 && strings.ContainsRune(p.Text, '\t') {
		workP.Style.tabStop = s.tabStop(workP.Style)
	}

	c := &cached{layout: Layout{Params: p, Runes: newRunes, gen: s.gen, validUTF8: true}}
	l := &c.layout
	lines := make([]Line, 0, prefixLineEnd+max(len(prev.Lines)-suffixLineStart, 0)+8)

	var y float32
	if prefixLineEnd > 0 {
		lines = append(lines, prev.Lines[:prefixLineEnd]...)
		for i := range lines {
			lines[i].edit = nil
		}
		lastPre := &lines[prefixLineEnd-1]
		y = lastPre.Y + lastPre.Height
	}

	midFirstLine := len(lines)
	if hasSuffix {
		midEnd := newTailStart - 1
		for start := midStart; start <= midEnd; {
			end := start
			for end < midEnd && newRunes[end] != '\n' {
				end++
			}
			lines, _ = s.paragraph(lines, workP, newSpans, newRunes, start, end, 0, true, m, &y)
			start = end + 1
		}
	} else {
		for start := midStart; start <= len(newRunes); {
			end := start
			for end < len(newRunes) && newRunes[end] != '\n' {
				end++
			}
			lines, _ = s.paragraph(lines, workP, newSpans, newRunes, start, end, 0, end < len(newRunes), m, &y)
			start = end + 1
		}
	}
	midLastLine := len(lines)

	indent := max(workP.Indent, 0)
	if midFirstLine == 0 && len(lines) > 0 {
		l.Width = max(l.Width, lines[0].Width+indent)
	}
	for i := 0; i < prefixLineEnd; i++ {
		w := lines[i].Width
		if i == 0 {
			w += indent
		}
		l.Width = max(l.Width, w)
	}
	for i := midFirstLine; i < midLastLine; i++ {
		w := lines[i].Width
		if i == 0 {
			w += indent
		}
		l.Width = max(l.Width, w)
		if p.Width <= 0 && workP.Align == Start && lines[i].RTL {
			// Fallback if middle paragraphs introduced RTL under unconstrained Start alignment.
			return s.layout(p)
		}
	}

	box := l.Width
	if workP.Width > 0 {
		box = workP.Width
	}
	justify := workP.Justify && workP.Width > 0 && !workP.NoWrap
	for i := midFirstLine; i < midLastLine; i++ {
		line := &lines[i]
		lo, hi := float32(0), box
		if i == 0 {
			if line.RTL {
				hi -= indent
			} else {
				lo += indent
			}
		}
		align := workP.Align
		if line.RTL {
			switch align {
			case Start:
				align = End
			case End:
				align = Start
			}
		}
		var dx float32
		last := line.End == len(newRunes) || newRunes[line.End] == '\n'
		if justify && !last {
			if left, ok := justifyLine(line, newRunes, hi-lo); ok {
				align, lo = Left, lo-left
				l.Width = max(l.Width, line.Width)
			}
		}
		switch align {
		case Center:
			dx = lo + (hi-lo-line.Width)/2
		case End, Right:
			dx = hi - line.Width
		default:
			dx = lo
		}
		if dx != 0 {
			line.X += dx
			for j := range line.Glyphs {
				line.Glyphs[j].X += dx
			}
		}
	}

	if hasSuffix {
		suffix := prev.Lines[suffixLineStart:]
		dRunes := newTailStart - oldTailStart
		dy := y - suffix[0].Y
		for i := range suffix {
			sl := suffix[i]
			sl.edit = nil
			sl.Start += dRunes
			sl.End += dRunes
			sl.Y += dy
			sl.Baseline += dy
			sl.GlyphYOffset += dy
			sl.GlyphClusterOffset += dRunes
			l.Width = max(l.Width, sl.Width)
			y = sl.Y + sl.Height
			lines = append(lines, sl)
		}
	}

	// Touch font residency timestamps once per distinct layout font instead of
	// rescanning every glyph across untouched prefix/suffix paragraphs.
	useSeq := s.fontUseSeq.Add(1)
	var priv uint64
	if s.hasPrivateFonts {
		priv = s.id
	}
	var rend [3]string
	if s.rendering != nil {
		rend = *s.rendering
	}
	fonts := slices.Clone(prev.fonts)
	if len(fonts) == 0 && len(prev.Lines) > 0 {
		var seen *Font
		for i := range prev.Lines {
			for j := range prev.Lines[i].Glyphs {
				f := prev.Lines[i].Glyphs[j].Font
				if f == nil || f == seen {
					continue
				}
				seen = f
				if !slices.Contains(fonts, f) {
					fonts = append(fonts, f)
				}
			}
		}
	}
	var lastFont *Font
	for i := midFirstLine; i < midLastLine; i++ {
		for j := range lines[i].Glyphs {
			f := lines[i].Glyphs[j].Font
			if f == nil || f == lastFont {
				continue
			}
			lastFont = f
			if !slices.Contains(fonts, f) {
				fonts = append(fonts, f)
			}
		}
	}
	for _, f := range fonts {
		atomic.StoreUint64(&f.lastUsed, useSeq)
		if f.face.valid {
			if priv != 0 {
				f.face.privateSys = priv
			}
			if s.rendering != nil {
				f.face.rendering = rend
			}
		}
	}
	l.fonts = fonts

	l.Lines = lines
	l.Height = y
	return c
}

// tabStop returns the distance between the tab stops of a style, TabSize
// spaces of its font.
func (s *System) tabStop(style Style) float32 {
	n := style.TabSize
	style.TabSize, style.tabStop = 0, 0
	key := markKey{style: style, space: true}
	space, ok := s.marks[key]
	if !ok {
		for _, l := range s.engine().shape([]rune{' '}, style, nil, 0, false, false) {
			space += advance(l)
		}
		if len(s.marks) >= 256 {
			clear(s.marks)
		}
		s.marks[key] = space
	}
	if space <= 0 {
		space = style.FontSize() / 4
	}
	return space * n
}

// paragraph lays out runes[start:end], a paragraph without newlines, in at
// most maxLines lines (0 is unlimited) from *y down, appends them to out,
// and moves *y past it. It reports whether it cut the text, which
// continues after the paragraph when continues is set.
func (s *System) paragraph(out []Line, p Params, spans []Span, runes []rune, start, end, maxLines int, continues bool, m lineMetrics, y *float32) ([]Line, bool) {
	text := runes[start:end]
	// A carriage return before the newline is part of it.
	if n := len(text); n > 0 && text[n-1] == '\r' {
		text = text[:n-1]
	}
	rtl := isRTL(text, p.RTL)
	spans = spansIn(spans, start, start+len(text))
	var hy *hyphens
	if slices.Contains(text, softHyphen) {
		hy = &hyphens{e: s.engine(), style: p.Style, spans: spans}
	}
	var shaped []shapedLine
	indent := float32(0)
	if start == 0 {
		indent = max(p.Indent, 0)
	}
	if len(text) > 0 {
		width := max(p.Width, 0)
		if p.NoWrap {
			width = 0
		}
		shaped = s.breakLines(text, p.Style, spans, width, indent, rtl, p.NoBreakWords, hy)
		if p.Balance && width > 0 && len(shaped) > 1 && (maxLines <= 0 || len(shaped) <= maxLines) {
			shaped = s.balance(text, p, spans, width, indent, rtl, hy, shaped)
		} else if p.Pretty && width > 0 && len(shaped) > 1 && (maxLines <= 0 || len(shaped) <= maxLines) {
			shaped = s.prettyLines(text, p, spans, width, indent, rtl, hy, shaped)
		}
	}
	if len(shaped) == 0 {
		shaped = []shapedLine{{end: len(text)}}
	}
	// A paragraph ending with a line separator has an empty line after it:
	// the break moves the pen to a line of its own, which an editor shows
	// with the caret on it. Engines that already end the paragraph with an
	// empty line report one that starts at the text's end.
	if len(text) > 0 && text[len(text)-1] == '\u2028' && shaped[len(shaped)-1].start < len(text) {
		shaped = append(shaped, shapedLine{start: len(text), end: len(text)})
	}
	truncated := false
	if maxLines > 0 {
		overflows := len(shaped) > maxLines || len(shaped) == maxLines && continues
		if !overflows && len(shaped) == maxLines && p.Width > 0 {
			limit := p.Width
			if shaped[maxLines-1].start == 0 {
				limit -= indent
			}
			w, pad := linePaddedWidth(shaped[maxLines-1], text, spans, p.KeepSpaces)
			overflows = w+pad > 0 && w+pad > limit+1e-3
		}
		if overflows {
			from, width := shaped[maxLines-1].start, p.Width
			if from == 0 && width > 0 {
				// The first line, beside its indent.
				width -= indent
			}
			var last shapedLine
			if p.Width > 0 && width <= 0 {
				last = shapedLine{start: from, end: from, mark: from}
			} else {
				last = s.ellipsize(text, spans, from, p, width, rtl)
			}
			shaped = append(shaped[:maxLines-1:maxLines-1], last)
			truncated = true
		}
	}
	if hy != nil {
		for k := range shaped {
			broken := !truncated || k < len(shaped)-1
			shaped[k] = hy.place(shaped[k], text, broken && softBreak(shaped[k], text) >= 0, rtl)
		}
	}
	// The glyphs of the lines share one allocation.
	n := 0
	for _, sl := range shaped {
		n += glyphCount(sl)
	}
	var room []Glyph
	if n > 0 {
		room = make([]Glyph, n)
	}
	first := len(out)
	pads := padded(spans)
	for _, sl := range shaped {
		k := glyphCount(sl)
		out = append(out, line(p, text, sl, start, rtl, m, y, room[:0:k], &s.starts, spans))
		if pads {
			padLine(&out[len(out)-1], spans, start)
		}
		room = room[k:]
	}
	lines := out[first:]
	// Runes between lines, if an engine left any out, belong to the line
	// before.
	for i := 0; i < len(lines)-1; i++ {
		lines[i].End = max(lines[i].End, lines[i+1].Start)
	}
	if !truncated {
		lines[len(lines)-1].End = end
	}
	return out, truncated
}

// balanceStep is how close to the narrowest width keeping a paragraph's
// lines as many balance finds it, in DIPs.
const balanceStep = 0.25

// balance returns the lines of text, which shaped holds wrapped at width,
// wrapped at the narrowest width that keeps them as many, found by
// bisection: about ten layouts of the paragraph, once, as its layout is
// kept (Params.Balance).
func (s *System) balance(text []rune, p Params, spans []Span, width, indent float32, rtl bool, hy *hyphens, shaped []shapedLine) []shapedLine {
	n := len(shaped)
	// The lines hold all the glyphs, whose advances, but for those of
	// the whitespace ending lines, take no more room than n lines do.
	total := float32(0)
	for _, sl := range shaped {
		for _, run := range sl.runs {
			for _, g := range run.glyphs {
				total += g.Advance
			}
		}
	}
	lo, hi := min(total/float32(n)/2, width), width
	for hi-lo > balanceStep {
		mid := (lo + hi) / 2
		lines := s.breakLines(text, p.Style, spans, mid, indent, rtl, p.NoBreakWords, hy)
		if len(lines) <= n {
			hi, shaped = mid, lines
		} else {
			lo = mid
		}
	}
	return shaped
}

// prettyLines returns the lines of text, which shaped holds wrapped at width,
// with the last holding more than one word where the line before can give
// it one: those two lines wrapped again at the widest width at which the
// last holds more, found by bisection, as for balance, as long as they
// stay two; the lines before them stay as they are (Params.Pretty).
func (s *System) prettyLines(text []rune, p Params, spans []Span, width, indent float32, rtl bool, hy *hyphens, shaped []shapedLine) []shapedLine {
	n := len(shaped)
	if lineWords(text, shaped[n-1]) > 1 {
		return shaped
	}
	from := shaped[n-2].start
	if n > 2 {
		indent = 0 // only the first line is indented
	}
	rest, restSpans := text[from:], spansIn(spans, from, len(text))
	var restHy *hyphens
	if hy != nil {
		restHy = &hyphens{e: hy.e, style: hy.style, spans: restSpans}
	}
	// Narrower, the line before gives the last its words, until the two
	// take three lines: the widest width at which either happened.
	var best []shapedLine
	lo, hi := float32(1), width
	for hi-lo > balanceStep {
		mid := (lo + hi) / 2
		lines := s.breakLines(rest, p.Style, restSpans, mid, indent, rtl, p.NoBreakWords, restHy)
		if len(lines) == 0 {
			break
		}
		if len(lines) > 2 || lineWords(rest, lines[len(lines)-1]) > 1 {
			lo, best = mid, lines
		} else {
			hi = mid
		}
	}
	if len(best) != 2 || best[1].start == 0 || !hangs(rest[best[1].start-1]) {
		// The line before has no word to spare, only a part of one.
		return shaped
	}
	best = offsetLinesCopy(best, from)
	return append(shaped[:n-2:n-2], best...)
}

// lineWords returns how many words the line sl of text holds, up to two: its
// runs of runes between whitespace, the whitespace ending it left out.
func lineWords(text []rune, sl shapedLine) int {
	n, in := 0, false
	for _, r := range text[sl.start:min(sl.end, len(text))] {
		switch {
		case hangs(r):
			in = false
		case !in:
			in, n = true, n+1
			if n > 1 {
				return n
			}
		}
	}
	return n
}

// hangs reports whether r, ending a line, takes no room in it: any
// whitespace but a no-break space, which CSS neither collapses nor hangs.
func hangs(r rune) bool { return unicode.IsSpace(r) && r != '\u00a0' }

// glyphCount returns how many glyphs a shaped line has.
func glyphCount(sl shapedLine) int {
	n := 0
	for _, run := range sl.runs {
		n += len(run.glyphs)
	}
	return n
}

// line positions a line of the paragraph text, which starts at rune
// offset of the layout, with its top at *y, and moves *y past it. Its
// glyphs go to room, which has room for those of sl; buf is a buffer.
func line(p Params, text []rune, sl shapedLine, offset int, rtl bool, m lineMetrics, y *float32, room []Glyph, buf *[]int, spans []Span) Line {
	line := Line{Start: offset + sl.start, End: offset + sl.end, RTL: rtl, Ascent: m.ascent, Descent: m.descent}
	if cap(room) > 0 {
		line.Glyphs = room
	}
	// Whitespace ending a line takes no room, unless kept.
	trim := sl.end
	if !p.KeepSpaces {
		for trim > sl.start && hangs(text[trim-1]) {
			trim--
		}
	}
	size := p.Style.FontSize()
	x0 := float32(math.MaxFloat32)
	starts := *buf
	for _, run := range sl.runs {
		runSize := size
		if f := run.font; f != nil {
			line.Ascent = max(line.Ascent, f.Ascent)
			line.Descent = max(line.Descent, f.Descent)
			if f.Size > 0 {
				runSize = f.Size // a span of another size
			}
		}
		// A cluster holds the runes up to the next one of its run: the next
		// glyph's, as for most text, whose clusters ascend one to a glyph.
		ascending := clustersAscend(run.glyphs)
		if !ascending {
			starts = starts[:0]
			for _, g := range run.glyphs {
				if g.Cluster >= 0 {
					starts = append(starts, g.Cluster)
				} else {
					// The runes before the ellipsis end where it stands.
					starts = append(starts, sl.mark)
				}
			}
			slices.Sort(starts)
			starts = slices.Compact(starts)
		}
		for k, g := range run.glyphs {
			if g.Cluster < 0 { // the ellipsis
				g.Cluster = offset + sl.mark
			} else {
				if g.Cluster >= trim && g.Cluster < sl.end {
					continue
				}
				next := run.end
				if ascending {
					if k+1 < len(run.glyphs) {
						next = run.glyphs[k+1].Cluster
					}
				} else if i, _ := slices.BinarySearch(starts, g.Cluster); i+1 < len(starts) {
					next = starts[i+1]
				}
				g.Runes = max(next-g.Cluster, 1)
				if sp := spanAt(spans, g.Cluster); sp != nil {
					// A span shifted off the baseline takes its glyphs and
					// the room they need with it.
					shift := sp.BaselineShift
					switch {
					case sp.ObjectWidth > 0:
						// An inline object stands on the baseline, as high
						// as it is and as deep, whatever font its run took.
						g.Object, g.Advance, g.ID = true, sp.ObjectWidth, 0
						line.Ascent = max(line.Ascent, sp.ObjectHeight+shift)
						line.Descent = max(line.Descent, sp.ObjectDescent-shift)
					case shift != 0 && g.Font != nil:
						line.Ascent = max(line.Ascent, g.Font.Ascent+shift)
						line.Descent = max(line.Descent, g.Font.Descent-shift)
					}
					g.Y -= shift
				}
				g.Cluster += offset
			}
			g.Size = runSize
			x0 = min(x0, g.X)
			// Logical width follows the pen, not the glyphs' drawing
			// offsets. Pango may kern "11" by offsetting its second glyph
			// while keeping whole-pixel advances for line breaking.
			line.Width += g.Advance
			line.Glyphs = append(line.Glyphs, g)
		}
	}
	if len(line.Glyphs) == 0 {
		x0 = 0
	}
	line.Width = max(line.Width, 0)
	line.Height = max(m.lineHeight, line.Ascent+line.Descent)
	line.Y = *y
	line.Baseline = *y + (line.Height-line.Ascent-line.Descent)/2 + line.Ascent
	for i := range line.Glyphs {
		line.Glyphs[i].X -= x0
		line.Glyphs[i].Y += line.Baseline
	}
	*y += line.Height
	*buf = starts
	return line
}

// clustersAscend reports whether glyphs have a cluster each, ascending.
func clustersAscend(glyphs []Glyph) bool {
	last := -1
	for i := range glyphs {
		c := glyphs[i].Cluster
		if c <= last {
			return false
		}
		last = c
	}
	return true
}

// spanAt returns the span of rune i if it makes it an inline object or
// shifts it off the baseline, else nil.
func spanAt(spans []Span, i int) *Span {
	if len(spans) == 0 {
		return nil
	}
	k := spanIndex(spans, i)
	if k < len(spans) && (spans[k].ObjectWidth > 0 || spans[k].BaselineShift != 0) {
		return &spans[k]
	}
	return nil
}

// spanIndex returns the index of the span holding rune i, or len(spans)
// past them.
func spanIndex(spans []Span, i int) int {
	k, _ := slices.BinarySearchFunc(spans, i, func(sp Span, i int) int {
		if sp.End <= i {
			return -1
		}
		return 1
	})
	return k
}

// ellipsis ends text cut short, unless Params.Ellipsis gives another.
var ellipsis = []rune{'…'}

// ellipsize lays out the paragraph text from rune start on one line ending
// with an ellipsis: as many of its graphemes as fit width with it (all of
// them for 0), or nothing where width leaves no room for the ellipsis
// itself. With Params.TruncateMiddle or TruncateStart the ellipsis stands
// in the middle or at the start of the line instead, where ellipsizeInside
// finds room for it.
func (s *System) ellipsize(text []rune, spans []Span, start int, p Params, width float32, rtl bool) shapedLine {
	mark := markOf(p)
	var ellipsis float32
	if width > 0 {
		ellipsis = s.markWidth(p, mark, rtl)
		if ellipsis > width {
			return shapedLine{start: start, end: start, mark: start}
		}
	}
	if (p.TruncateMiddle || p.TruncateStart) && width > 0 {
		if l, ok := s.ellipsizeInside(text, spans, start, p, width, rtl); ok {
			return l
		}
	}
	e := s.engine()
	rest := text[start:]
	restSpans := spansIn(spans, start, len(text))
	cut := len(rest)
	var cuts []int
	if width > 0 {
		advances := s.clusterAdvances(rest, restSpans, p, rtl)
		var b Boundaries
		b.Reset(rest)
		w := float32(0)
		cut = 0
		// The padding of the spans' pieces before the cut, and the span of
		// the last, which the ellipsis ends.
		pads, k := padded(restSpans), -1
		for cut < len(rest) {
			next := b.NextGrapheme(cut)
			gw := float32(0)
			for _, a := range advances[cut:next] {
				gw += a
			}
			j := k
			if pads {
				if j = spanIndex(restSpans, cut); j != k {
					gw += padEnd(restSpans, k) + padBegin(restSpans, j)
				}
			}
			if w+gw+padEnd(restSpans, j)+ellipsis > width {
				break
			}
			cuts = append(cuts, cut)
			w += gw
			k = j
			cut = next
		}
	}
	for cut > 0 && unicode.IsSpace(rest[cut-1]) {
		cut--
	}
	shapeCut := func(cut int) shapedLine {
		t := append(append(s.ellipsized[:0], rest[:cut]...), mark...)
		s.ellipsized = t
		out := shapedLine{start: start, end: start + cut, mark: start + cut}
		// The ellipsis takes the style of the text it ends.
		tSpans := spansIn(restSpans, 0, cut)
		if n := len(tSpans); n > 0 && tSpans[n-1].End == cut {
			tSpans[n-1].End += len(mark)
		}
		for _, l := range e.shape(t, p.Style, tSpans, 0, rtl, false) {
			for _, run := range l.runs {
				run.start, run.end = start+min(run.start, cut), start+min(run.end, cut)
				for i := range run.glyphs {
					if g := &run.glyphs[i]; g.Cluster >= cut {
						g.Cluster = -1
					} else {
						g.Cluster += start
					}
				}
				out.runs = append(out.runs, run)
			}
		}
		return out
	}
	out := shapeCut(cut)
	if width > 0 {
		for {
			w, pad := linePaddedWidth(out, text, spans, p.KeepSpaces)
			if w+pad <= width+1e-3 {
				break
			}
			if cut == 0 {
				return shapedLine{start: start, end: start, mark: start}
			}
			for len(cuts) > 0 && cuts[len(cuts)-1] >= cut {
				cuts = cuts[:len(cuts)-1]
			}
			if len(cuts) > 0 {
				cut = cuts[len(cuts)-1]
				cuts = cuts[:len(cuts)-1]
			} else {
				cut = 0
			}
			for cut > 0 && unicode.IsSpace(rest[cut-1]) {
				cut--
			}
			out = shapeCut(cut)
		}
	}
	return out
}

// ellipsizeInside lays out the paragraph text from rune start on one line
// with an ellipsis in its middle (Params.TruncateMiddle): as many of the
// graphemes starting it and ending it as fit width with the ellipsis
// between them, each going to the side that is the narrower so far, as
// long as it fits. With Params.TruncateStart the line keeps none of
// those starting it, which puts the ellipsis at its start. The line
// holds the runes the ellipsis hides. It reports false where all of them
// fit, which leaves the ellipsis to end the line.
func (s *System) ellipsizeInside(text []rune, spans []Span, start int, p Params, width float32, rtl bool) (shapedLine, bool) {
	rest := text[start:]
	restSpans := spansIn(spans, start, len(text))
	mark := markOf(p)
	room := width - s.markWidth(p, mark, rtl)
	advances := s.clusterAdvances(rest, restSpans, p, rtl)
	var b Boundaries
	b.Reset(rest)
	g := b.graphemes // the start of each grapheme, then len(rest)
	pads := padded(restSpans)
	// The span of grapheme i, where spans pad their pieces.
	span := func(i int) int {
		if !pads {
			return -1
		}
		return spanIndex(restSpans, g[i])
	}
	// The padding between graphemes of spans j and k: the end of j's piece
	// and the start of k's, or none within a span.
	between := func(j, k int) float32 {
		if j == k {
			return 0
		}
		return padEnd(restSpans, j) + padBegin(restSpans, k)
	}
	advance := func(i int) float32 {
		w := float32(0)
		for _, a := range advances[g[i]:g[i+1]] {
			w += a
		}
		return w
	}
	// The line keeps graphemes [0, head) and [tail, n), as wide as headW
	// and tailW with the padding within them, and those of the spans of
	// head's last and tail's first, hk and tk, around the ellipsis.
	n := len(g) - 1
	head, tail := 0, n
	headW, tailW := float32(0), float32(0)
	hk, tk := -1, -1
	for head < tail {
		hj, tj := span(head), span(tail-1)
		hw := headW + advance(head) + between(hk, hj)
		tw := tailW + advance(tail-1) + between(tj, tk)
		headFits := !p.TruncateStart && hw+tailW+between(hj, tk) <= room
		tailFits := headW+tw+between(hk, tj) <= room
		if headFits && (headW <= tailW || !tailFits) {
			headW, hk, head = hw, hj, head+1
		} else if tailFits {
			tailW, tk, tail = tw, tj, tail-1
		} else {
			break
		}
	}
	shapeInside := func(head, tail int) (shapedLine, bool) {
		// The ellipsis takes the place of the spaces beside it.
		cut, resume := g[head], g[tail]
		for cut > 0 && unicode.IsSpace(rest[cut-1]) {
			cut--
		}
		for resume < len(rest) && unicode.IsSpace(rest[resume]) {
			resume++
		}
		if head == tail || resume == len(rest) {
			return shapedLine{}, false
		}
		t := append(append(append(s.ellipsized[:0], rest[:cut]...), mark...), rest[resume:]...)
		s.ellipsized = t
		// The ellipsis takes the style of the text before it, or of the text
		// after it where it starts the line, as it takes that of the text it
		// ends at the end of one; the text after it keeps its own.
		shift := cut + len(mark)
		tSpans := spansIn(restSpans, 0, cut)
		after := spansIn(restSpans, resume, len(rest))
		if k := len(tSpans); k > 0 && tSpans[k-1].End == cut {
			tSpans[k-1].End = shift
		} else if len(after) > 0 && cut > 0 {
			tSpans = append(tSpans, Span{End: shift})
		}
		for _, sp := range after {
			sp.End += shift
			tSpans = append(tSpans, sp)
		}
		out := shapedLine{start: start, end: len(text), mark: start + cut}
		// A rune of t, as one of the paragraph: those of the ellipsis are at
		// the runes it hides.
		at := func(i int) int {
			if i <= cut {
				return start + i
			}
			return start + resume + max(i-shift, 0)
		}
		for _, l := range s.engine().shape(t, p.Style, tSpans, 0, rtl, false) {
			for _, run := range l.runs {
				run.start, run.end = at(run.start), at(run.end)
				for i := range run.glyphs {
					if g := &run.glyphs[i]; g.Cluster >= cut && g.Cluster < shift {
						g.Cluster = -1
					} else {
						g.Cluster = at(g.Cluster)
					}
				}
				out.runs = append(out.runs, run)
			}
		}
		return out, true
	}
	for {
		out, ok := shapeInside(head, tail)
		if !ok {
			return shapedLine{}, false
		}
		w, pad := linePaddedWidth(out, text, spans, p.KeepSpaces)
		if w+pad <= width+1e-3 {
			return out, true
		}
		switch {
		case head > 0 && (tail == n || headW >= tailW):
			head--
			headW -= advance(head)
		case tail < n:
			tailW -= advance(tail)
			tail++
		default:
			return shapedLine{}, false
		}
	}
}

// markOf returns the ellipsis of a text, "…" unless Params.Ellipsis gives
// another.
func markOf(p Params) []rune {
	if p.Ellipsis != "" {
		return []rune(p.Ellipsis)
	}
	return ellipsis
}

// markWidth returns the advance of mark, the ellipsis of p, kept for its
// style and direction.
func (s *System) markWidth(p Params, mark []rune, rtl bool) float32 {
	key := markKey{style: p.Style, mark: p.Ellipsis, rtl: rtl}
	w, ok := s.marks[key]
	if !ok {
		for _, l := range s.engine().shape(mark, p.Style, nil, 0, rtl, false) {
			w = max(w, advance(l))
		}
		if len(s.marks) >= 256 {
			clear(s.marks)
		}
		s.marks[key] = w
	}
	return w
}

// clusterAdvances returns the advance of each cluster of text, shaped on
// one line, at its first rune, in a buffer of the system.
func (s *System) clusterAdvances(text []rune, spans []Span, p Params, rtl bool) []float32 {
	s.advances = slices.Grow(s.advances[:0], len(text))[:len(text)]
	advances := s.advances
	clear(advances)
	for _, l := range s.engine().shape(text, p.Style, spans, 0, rtl, false) {
		for _, run := range l.runs {
			for _, g := range run.glyphs {
				if g.Cluster >= 0 && g.Cluster < len(text) {
					advances[g.Cluster] += g.Advance
				}
			}
		}
	}
	return advances
}

// advance returns the width a shaped line's glyphs take.
func advance(l shapedLine) float32 {
	var width float32
	for _, run := range l.runs {
		for _, g := range run.glyphs {
			width += g.Advance
		}
	}
	return max(width, 0)
}

// isRTL reports whether a paragraph is right-to-left: whether its first
// strongly directional rune is, else neutral.
func isRTL(para []rune, neutral bool) bool {
	for _, r := range para {
		switch {
		case unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko, unicode.Samaritan, unicode.Mandaic, unicode.Adlam):
			return true
		case unicode.IsLetter(r):
			return false
		}
	}
	return neutral
}
