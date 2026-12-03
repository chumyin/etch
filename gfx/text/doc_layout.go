package text

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/scene"
)

// ParagraphStyle customizes typography, spacing, wrapping, margins, and inline
// spans for an individual paragraph shaped lazily by DocLayout. Zero fields
// inherit the DocLayout's base Params / Style.
type ParagraphStyle struct {
	Style       Style
	Indent      float32
	MarginLeft  float32
	MarginRight float32
	SpaceBefore float32
	SpaceAfter  float32
	Align       Align
	NoWrap      bool
	Spans       []Span
}

// ParagraphStyler supplies optional per-paragraph styling lazily when DocLayout
// shapes paragraph paraIdx. Callers only pay for paragraphs actually shaped.
type ParagraphStyler func(paraIdx int, paraText string) ParagraphStyle

type paraLayout struct {
	lines      []Line
	height     float64
	width      float32
	alignedBox float32
	lineEst    int
	runeLen    int
	shaped     bool
	dirty      bool
	editLayout *Layout
}

// DocLayout is a lazy, viewport-only paragraph layout engine backed by a Source
// and a Fenwick tree (Binary Indexed Tree) over per-paragraph heights.
// Unshaped paragraphs use O(1) deterministic height estimates and are only shaped
// when their Y bounds intersect EnsureWindow / ForEachVisibleLine.
type DocLayout struct {
	sys          *System
	src          *Source
	ownsSource   bool
	params       Params
	spans        []Span
	styler       ParagraphStyler
	gen          uint64
	srcVersion   uint64
	metrics      lineMetrics
	lineHeight   float32
	paras        []paraLayout
	bit          []float64 // 1-indexed Fenwick tree over paras[i].height
	totalLineEst int
	width        float32
	shapeOps     uint64
	shapedCount  int
	materialized *Layout
	matVersion   uint64
	matGen       uint64
}

// NewDocLayout constructs a lazy DocLayout backed by src (or seeded from params.Text when src == nil).
func NewDocLayout(sys *System, params Params, src *Source) *DocLayout {
	owns := false
	if src == nil {
		src = NewSource(params.Text)
		owns = true
	} else {
		// Align dirty tracking with the snapshot we initialize from.
		src.ConsumeDirtyRange()
	}
	storedParams := params
	storedParams.Text = ""
	d := &DocLayout{
		sys:        sys,
		src:        src,
		ownsSource: owns,
		params:     storedParams,
		spans:      DecodeSpans(params.Spans),
	}
	d.refreshMetrics()
	d.initFromSource()
	return d
}

// Source returns the underlying Source buffer.
func (d *DocLayout) Source() *Source {
	if d == nil {
		return nil
	}
	return d.src
}

// SetSource rebinds d to src and re-initializes the Fenwick height index lazily.
func (d *DocLayout) SetSource(src *Source) {
	if d == nil {
		return
	}
	if src == nil {
		src = NewSource("")
		d.ownsSource = true
	} else {
		d.ownsSource = false
		src.ConsumeDirtyRange()
	}
	if d.src == src {
		return
	}
	d.src = src
	d.materialized = nil
	d.initFromSource()
}

// Params returns the layout parameters (with Text cleared; read text via Source()).
func (d *DocLayout) Params() Params {
	if d == nil {
		return Params{}
	}
	return d.params
}

// SetParams updates layout formatting parameters and invalidates shaped paragraphs lazily.
func (d *DocLayout) SetParams(p Params) {
	if d == nil {
		return
	}
	if p.Text != "" && d.ownsSource {
		d.ApplyStringDiff(d.src.String(), p.Text)
	}
	p.Text = ""
	if d.params == p && (d.sys == nil || d.gen == d.sys.Generation()) {
		return
	}
	d.params = p
	d.spans = DecodeSpans(p.Spans)
	d.materialized = nil
	d.refreshMetrics()
	d.reestimateAll()
}

// SetParagraphStyler installs an optional lazy per-paragraph styler callback and
// invalidates cached paragraph shapes without eagerly invoking fn.
func (d *DocLayout) SetParagraphStyler(fn ParagraphStyler) {
	if d == nil {
		return
	}
	if d.styler == nil && fn == nil {
		return
	}
	d.styler = fn
	d.materialized = nil
	d.reestimateAll()
}

// InvalidateParagraphs marks [startPara, endPara) dirty so those paragraphs re-shape
// lazily on their next visible window or query without touching Fenwick estimates.
func (d *DocLayout) InvalidateParagraphs(startPara, endPara int) {
	if d == nil || len(d.paras) == 0 {
		return
	}
	startPara = max(startPara, 0)
	endPara = min(endPara, len(d.paras))
	if startPara >= endPara {
		return
	}
	for p := startPara; p < endPara; p++ {
		pl := &d.paras[p]
		if pl.shaped {
			d.shapedCount--
			pl.shaped = false
		}
		pl.dirty = true
		pl.editLayout = nil
	}
	d.materialized = nil
}

func diffUTF8Strings(oldText, newText string) (byteOff, delLen int, insert string, changed bool) {
	if oldText == newText {
		return 0, 0, "", false
	}
	nOld, nNew := len(oldText), len(newText)
	limit := min(nOld, nNew)
	pref := 0
	const chunk = 4096
	for pref+chunk <= limit && oldText[pref:pref+chunk] == newText[pref:pref+chunk] {
		pref += chunk
	}
	for pref < limit && oldText[pref] == newText[pref] {
		pref++
	}
	for pref > 0 && ((pref < nOld && !utf8.RuneStart(oldText[pref])) || (pref < nNew && !utf8.RuneStart(newText[pref]))) {
		pref--
	}

	maxSuff := min(nOld-pref, nNew-pref)
	suff := 0
	for suff+chunk <= maxSuff && oldText[nOld-suff-chunk:nOld-suff] == newText[nNew-suff-chunk:nNew-suff] {
		suff += chunk
	}
	for suff < maxSuff && oldText[nOld-1-suff] == newText[nNew-1-suff] {
		suff++
	}
	for suff > 0 && (!utf8.RuneStart(oldText[nOld-suff]) || !utf8.RuneStart(newText[nNew-suff])) {
		suff--
	}

	return pref, nOld - pref - suff, newText[pref : nNew-suff], true
}

// ApplyStringDiff incrementally updates an owned Source from oldText to newText
// via a UTF-8 safe prefix-suffix diff so single-paragraph edits avoid rebuilding
// the entire DocLayout, Fenwick index, or unaffected shaped paragraphs.
func (d *DocLayout) ApplyStringDiff(oldText, newText string) bool {
	if d == nil || !d.ownsSource {
		return false
	}
	if d.src == nil || d.src.ByteLen() != len(oldText) {
		d.src = NewSource(newText)
		d.materialized = nil
		d.initFromSource()
		return true
	}
	off, delLen, ins, changed := diffUTF8Strings(oldText, newText)
	if !changed {
		return false
	}
	d.src.Edit(off, delLen, ins)
	d.SyncSource()
	return true
}

// Version returns the latest synced Source version.
func (d *DocLayout) Version() uint64 {
	if d == nil || d.src == nil {
		return 0
	}
	return d.srcVersion
}

// ParagraphCount returns the number of paragraphs tracked by d.
func (d *DocLayout) ParagraphCount() int {
	if d == nil {
		return 0
	}
	return len(d.paras)
}

// ShapedCount returns how many paragraphs are currently shaped in memory.
func (d *DocLayout) ShapedCount() int {
	if d == nil {
		return 0
	}
	return d.shapedCount
}

// ShapeOps returns the cumulative number of paragraph shaping calls performed.
func (d *DocLayout) ShapeOps() uint64 {
	if d == nil {
		return 0
	}
	return d.shapeOps
}

// Width returns the maximum shaped line width in DIPs observed so far.
func (d *DocLayout) Width() float32 {
	if d == nil {
		return 0
	}
	return d.width
}

// TotalHeight returns the total document height in DIPs in O(log P).
func (d *DocLayout) TotalHeight() float32 {
	if d == nil || len(d.paras) == 0 {
		return 0
	}
	return float32(d.fenwickSum(len(d.paras)))
}

// LineCountEstimate returns the estimated (and shaped where available) total line count.
func (d *DocLayout) LineCountEstimate() int {
	if d == nil {
		return 0
	}
	return d.totalLineEst
}

// ParagraphY returns the starting Y coordinate in DIPs of paragraph i in O(log P).
func (d *DocLayout) ParagraphY(i int) float32 {
	if d == nil || i <= 0 || len(d.paras) == 0 {
		return 0
	}
	if i > len(d.paras) {
		i = len(d.paras)
	}
	return float32(d.fenwickSum(i))
}

// ParagraphHeight returns the current height (shaped or estimated) of paragraph i in DIPs.
func (d *DocLayout) ParagraphHeight(paraIdx int) float32 {
	if d == nil || paraIdx < 0 || paraIdx >= len(d.paras) {
		return 0
	}
	return float32(d.paras[paraIdx].height)
}

// ParagraphShaped reports whether paragraph paraIdx currently holds an up-to-date shape.
func (d *DocLayout) ParagraphShaped(paraIdx int) bool {
	if d == nil || paraIdx < 0 || paraIdx >= len(d.paras) {
		return false
	}
	pl := &d.paras[paraIdx]
	return pl.shaped && !pl.dirty
}

// ParagraphAtY binary-lifts the Fenwick tree in O(log P) to find the paragraph containing y.
func (d *DocLayout) ParagraphAtY(y float32) int {
	n := len(d.paras)
	if n == 0 || y <= 0 {
		return 0
	}
	target := float64(y)
	idx := 0
	var acc float64
	bitMask := 1
	for bitMask<<1 <= n {
		bitMask <<= 1
	}
	for ; bitMask > 0; bitMask >>= 1 {
		next := idx + bitMask
		if next <= n && acc+d.bit[next] <= target {
			idx = next
			acc += d.bit[next]
		}
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func (d *DocLayout) refreshMetrics() {
	if d.sys != nil {
		a, desc, lh := d.sys.Metrics(d.params.Style)
		d.metrics = lineMetrics{ascent: a, descent: desc, lineHeight: lh}
		d.lineHeight = lh
		d.gen = d.sys.Generation()
	} else {
		d.metrics = metricsOf(nil, d.params.Style)
		d.lineHeight = d.metrics.lineHeight
	}
	if d.lineHeight <= 0 {
		d.lineHeight = d.params.Style.FontSize()
	}
}

func (d *DocLayout) initFromSource() {
	if d.src == nil {
		d.paras = nil
		d.bit = nil
		d.totalLineEst = 0
		d.width = 0
		d.shapedCount = 0
		return
	}
	n := d.src.ParagraphCount()
	d.paras = make([]paraLayout, n)
	d.totalLineEst = 0
	d.width = 0
	d.shapedCount = 0
	for i := 0; i < n; i++ {
		estLines, estH, rLen := d.estimateParagraph(i)
		d.paras[i] = paraLayout{
			height:  estH,
			lineEst: estLines,
			runeLen: rLen,
			dirty:   true,
		}
		d.totalLineEst += estLines
	}
	d.srcVersion = d.src.Version()
	d.rebuildFenwick()
}

func (d *DocLayout) reestimateAll() {
	if d.src == nil {
		return
	}
	n := d.src.ParagraphCount()
	if len(d.paras) != n {
		d.initFromSource()
		return
	}
	d.totalLineEst = 0
	d.width = 0
	d.shapedCount = 0
	for i := 0; i < n; i++ {
		estLines, estH, rLen := d.estimateParagraph(i)
		d.paras[i] = paraLayout{
			height:  estH,
			lineEst: estLines,
			runeLen: rLen,
			dirty:   true,
		}
		d.totalLineEst += estLines
	}
	d.srcVersion = d.src.Version()
	d.rebuildFenwick()
}

func (d *DocLayout) estimateParagraph(i int) (estLines int, estH float64, runeLen int) {
	bStart, bEnd := d.src.ParagraphByteRange(i)
	rStart, rEnd := d.src.ParagraphRuneRange(i)
	bLen := bEnd - bStart
	rLen := rEnd - rStart
	lh := float64(d.lineHeight)
	if rLen <= 0 || d.params.NoWrap || d.params.Width <= 0 {
		return 1, lh, rLen
	}
	avail := d.params.Width
	if i == 0 && d.params.Indent > 0 {
		avail = max(avail-d.params.Indent, d.params.Style.FontSize())
	}
	fontSize := d.params.Style.FontSize()
	avgCharW := fontSize * 0.47
	if bLen > rLen {
		nonASCII := min(float32(bLen-rLen)/float32(rLen), 1)
		avgCharW = fontSize * (0.47 + 0.43*nonASCII)
	}
	charsPerLine := max(int(avail/max(avgCharW, 1)), 1)
	lines := max((rLen+charsPerLine-1)/charsPerLine, 1)
	return lines, float64(lines) * lh, rLen
}

func (d *DocLayout) rebuildFenwick() {
	n := len(d.paras)
	if cap(d.bit) < n+1 {
		d.bit = make([]float64, n+1)
	} else {
		d.bit = d.bit[:n+1]
		clear(d.bit)
	}
	for i := 1; i <= n; i++ {
		d.bit[i] += d.paras[i-1].height
		if j := i + (i & -i); j <= n {
			d.bit[j] += d.bit[i]
		}
	}
}

func (d *DocLayout) fenwickAdd(idx int, delta float64) {
	n := len(d.paras)
	for i := idx + 1; i <= n; i += i & -i {
		d.bit[i] += delta
	}
}

func (d *DocLayout) fenwickSum(count int) float64 {
	if count <= 0 {
		return 0
	}
	if count > len(d.paras) {
		count = len(d.paras)
	}
	var sum float64
	for i := count; i > 0; i -= i & -i {
		sum += d.bit[i]
	}
	return sum
}

// SyncSourceDelta consumes any pending dirty paragraph range from Source, updates
// estimates and the Fenwick tree in O(delta + log P) for same-paragraph-count edits
// (or splices on splits/merges), and returns the affected paragraph range.
func (d *DocLayout) SyncSourceDelta() (startPara, oldEndPara, newEndPara int, changed bool) {
	if d == nil || d.src == nil {
		return 0, 0, 0, false
	}
	if d.sys != nil && d.sys.Generation() != d.gen {
		oldLen := len(d.paras)
		d.refreshMetrics()
		d.reestimateAll()
		d.src.ConsumeDirtyRange()
		d.materialized = nil
		return 0, oldLen, len(d.paras), true
	}
	startPara, oldEndPara, newEndPara, ok := d.src.ConsumeDirtyRange()
	if !ok {
		if d.srcVersion != d.src.Version() {
			oldLen := len(d.paras)
			d.materialized = nil
			d.initFromSource()
			return 0, oldLen, len(d.paras), true
		}
		return 0, 0, 0, false
	}
	d.srcVersion = d.src.Version()
	d.materialized = nil

	oldCount := oldEndPara - startPara
	newCount := newEndPara - startPara
	if startPara < 0 || oldEndPara > len(d.paras) || newEndPara > d.src.ParagraphCount() {
		oldLen := len(d.paras)
		d.initFromSource()
		return 0, oldLen, len(d.paras), true
	}

	if oldCount == newCount {
		for p := startPara; p < newEndPara; p++ {
			pl := &d.paras[p]
			if pl.shaped {
				d.shapedCount--
			}
			estLines, estH, rLen := d.estimateParagraph(p)
			d.totalLineEst += estLines - pl.lineEst
			deltaH := estH - pl.height
			*pl = paraLayout{
				height:  estH,
				lineEst: estLines,
				runeLen: rLen,
				dirty:   true,
			}
			if deltaH != 0 {
				d.fenwickAdd(p, deltaH)
			}
		}
		return startPara, oldEndPara, newEndPara, true
	}

	for p := startPara; p < oldEndPara; p++ {
		if d.paras[p].shaped {
			d.shapedCount--
		}
		d.totalLineEst -= d.paras[p].lineEst
	}
	rep := make([]paraLayout, newCount)
	for i := 0; i < newCount; i++ {
		estLines, estH, rLen := d.estimateParagraph(startPara + i)
		rep[i] = paraLayout{
			height:  estH,
			lineEst: estLines,
			runeLen: rLen,
			dirty:   true,
		}
		d.totalLineEst += estLines
	}
	d.paras = slices.Replace(d.paras, startPara, oldEndPara, rep...)
	d.rebuildFenwick()
	return startPara, oldEndPara, newEndPara, true
}

// SyncSource consumes any pending dirty paragraph range from Source, updates
// estimates and the Fenwick tree in O(delta + log P), and leaves offscreen
// paragraphs unshaped.
func (d *DocLayout) SyncSource() bool {
	_, _, _, changed := d.SyncSourceDelta()
	return changed
}

// EnsureWindow shapes only unshaped or dirty paragraphs whose Y bounds overlap [y0, y1).
func (d *DocLayout) EnsureWindow(y0, y1 float32) {
	if d == nil || d.sys == nil || d.src == nil {
		return
	}
	if d.src.Version() != d.srcVersion || d.src.hasDirty {
		d.SyncSource()
	}
	if d.sys.Generation() != d.gen {
		d.refreshMetrics()
		d.reestimateAll()
	}
	if len(d.paras) == 0 || y1 <= y0 || y1 <= 0 {
		return
	}
	totalH := d.TotalHeight()
	if totalH > 0 && y0 >= totalH {
		return
	}

	p0 := d.ParagraphAtY(y0)
	curY := d.fenwickSum(p0)

	// Cold multi-paragraph windows (>= docParaMinBatch unshaped paragraphs) shape in parallel.
	unshaped := 0
	scanY := curY
	for p := p0; p < len(d.paras); p++ {
		if float32(scanY) >= y1 {
			break
		}
		pl := &d.paras[p]
		if scanY+pl.height > float64(y0) && (!pl.shaped || pl.dirty) {
			unshaped++
		}
		scanY += pl.height
	}
	if unshaped >= docParaMinBatch && d.sys.ConcurrentShaping() {
		todo := make([]int, 0, unshaped)
		scanY = curY
		for p := p0; p < len(d.paras); p++ {
			if float32(scanY) >= y1 {
				break
			}
			pl := &d.paras[p]
			if scanY+pl.height > float64(y0) && (!pl.shaped || pl.dirty) {
				todo = append(todo, p)
			}
			scanY += pl.height
		}
		d.preShapeParagraphs(todo)
		curY = d.fenwickSum(p0)
	}

	locked := false
	defer func() {
		if locked {
			d.sys.mu.Unlock()
		}
	}()

	for p := p0; p < len(d.paras); p++ {
		if float32(curY) >= y1 {
			break
		}
		pl := &d.paras[p]
		if curY+pl.height <= float64(y0) {
			curY += pl.height
			continue
		}
		if !pl.shaped || pl.dirty {
			if !locked {
				d.sys.mu.Lock()
				locked = true
				d.sys.takeAppFonts()
				d.sys.engine().resetScratch()
			}
			d.shapeParaLocked(p)
		}
		curY += d.paras[p].height
	}
}

func (d *DocLayout) ensurePara(p int) {
	if d == nil || d.sys == nil || d.src == nil || p < 0 || p >= len(d.paras) {
		return
	}
	if d.src.Version() != d.srcVersion || d.src.hasDirty {
		d.SyncSource()
	}
	if d.sys.Generation() != d.gen {
		d.refreshMetrics()
		d.reestimateAll()
	}
	if p >= len(d.paras) {
		return
	}
	pl := &d.paras[p]
	if pl.shaped && !pl.dirty {
		return
	}
	d.sys.mu.Lock()
	d.sys.takeAppFonts()
	d.sys.engine().resetScratch()
	d.shapeParaLocked(p)
	d.sys.mu.Unlock()
}

func mergeParagraphStyle(base, over Style) (Style, bool) {
	out := base
	metricsChanged := false
	if over.Family != "" && over.Family != out.Family {
		out.Family = over.Family
		metricsChanged = true
	}
	if over.Size > 0 && over.Size != out.Size {
		out.Size = over.Size
		metricsChanged = true
	}
	if over.Weight > 0 && over.Weight != out.Weight {
		out.Weight = over.Weight
		metricsChanged = true
	}
	if over.Italic && !out.Italic {
		out.Italic = true
		metricsChanged = true
	}
	if over.LineHeight > 0 && over.LineHeight != out.LineHeight {
		out.LineHeight = over.LineHeight
		metricsChanged = true
	}
	if over.LetterSpacing != 0 {
		out.LetterSpacing = over.LetterSpacing
	}
	if over.TabSize > 0 {
		out.TabSize = over.TabSize
	}
	if over.Lang != "" {
		out.Lang = over.Lang
	}
	if over.Features != "" {
		out.Features = over.Features
	}
	return out, metricsChanged
}

func applyParagraphStyle(base Params, p int, ps ParagraphStyle, defaultLang string) (Params, bool) {
	wp := base
	wp.Text = ""
	wp.Spans = ""
	if p > 0 {
		wp.Indent = 0
	}
	if ps.Indent != 0 {
		wp.Indent = ps.Indent
	}
	if ps.Align != 0 {
		wp.Align = ps.Align
	}
	if ps.NoWrap {
		wp.NoWrap = true
	}
	if wp.Width > 0 && (ps.MarginLeft > 0 || ps.MarginRight > 0) {
		wp.Width = max(wp.Width-ps.MarginLeft-ps.MarginRight, 1)
	}
	var metricsChanged bool
	wp.Style, metricsChanged = mergeParagraphStyle(wp.Style, ps.Style)
	if wp.Style.Lang == "" {
		wp.Style.Lang = defaultLang
	}
	return wp, metricsChanged
}

func shiftStyledLines(lines []Line, ps ParagraphStyle, rawH, rawW float32) (h, w float32) {
	if ps.MarginLeft != 0 || ps.SpaceBefore != 0 {
		for i := range lines {
			ln := &lines[i]
			if ps.MarginLeft != 0 {
				ln.X += ps.MarginLeft
				for j := range ln.Glyphs {
					ln.Glyphs[j].X += ps.MarginLeft
				}
			}
			if ps.SpaceBefore != 0 {
				ln.Y += ps.SpaceBefore
				ln.Baseline += ps.SpaceBefore
				ln.GlyphYOffset += ps.SpaceBefore
			}
		}
	}
	return ps.SpaceBefore + rawH + ps.SpaceAfter, ps.MarginLeft + rawW
}

func (d *DocLayout) shapeParaLocked(p int) {
	pl := &d.paras[p]
	oldH := pl.height
	oldEst := pl.lineEst
	wasShaped := pl.shaped

	paraText := d.src.Paragraph(p)
	paraRunes := []rune(paraText)

	var (
		workP      Params
		m          lineMetrics
		paraSpans  []Span
		ps         ParagraphStyle
		hasStyler  = d.styler != nil
		hasMetrics bool
	)
	if !hasStyler {
		workP = d.params
		workP.Text = ""
		if workP.Style.Lang == "" {
			workP.Style.Lang = d.sys.lang
		}
		if p > 0 {
			workP.Indent = 0
		}
		m = d.metrics
		if len(d.spans) > 0 {
			rStart, rEnd := d.src.ParagraphRuneRange(p)
			paraSpans = spansIn(d.spans, rStart, rEnd)
		}
	} else {
		ps = d.styler(p, paraText)
		workP, hasMetrics = applyParagraphStyle(d.params, p, ps, d.sys.lang)
		if hasMetrics {
			m = metricsOf(d.sys.font(workP.Style), workP.Style)
		} else {
			m = d.metrics
		}
		if ps.Spans != nil {
			paraSpans = ps.Spans
		} else if len(d.spans) > 0 {
			rStart, rEnd := d.src.ParagraphRuneRange(p)
			paraSpans = spansIn(d.spans, rStart, rEnd)
		}
	}
	if workP.Style.TabSize > 0 && strings.ContainsRune(paraText, '\t') {
		workP.Style.tabStop = d.sys.tabStop(workP.Style)
	}

	var y float32
	continues := p < len(d.paras)-1
	lines, _ := d.sys.paragraph(nil, workP, paraSpans, paraRunes, 0, len(paraRunes), 0, continues, m, &y)

	indent := float32(0)
	if p == 0 || (hasStyler && ps.Indent != 0) {
		indent = max(workP.Indent, 0)
	}
	var paraW float32
	for i := range lines {
		w := lines[i].Width
		if i == 0 {
			w += indent
		}
		if w > paraW {
			paraW = w
		}
	}

	box := workP.Width
	if box <= 0 {
		availW := d.width
		if hasStyler {
			availW = max(d.width-ps.MarginLeft-ps.MarginRight, 0)
		}
		box = max(availW, paraW)
	}
	justify := workP.Justify && workP.Width > 0 && !workP.NoWrap
	for i := range lines {
		alignIdx := 1
		if (p == 0 || (hasStyler && ps.Indent != 0)) && i == 0 {
			alignIdx = 0
		}
		last := i == len(lines)-1
		if alignLine(&lines[i], paraRunes, workP, alignIdx, box, indent, justify, last) {
			w := lines[i].Width
			if i == 0 {
				w += indent
			}
			if w > paraW {
				paraW = w
			}
		}
	}

	if hasStyler {
		y, paraW = shiftStyledLines(lines, ps, y, paraW)
	}

	fonts := appendLineFonts(nil, lines)
	d.sys.touchLayoutFonts(fonts)

	if !wasShaped {
		d.shapedCount++
	}
	pl.lines = lines
	pl.height = float64(y)
	pl.width = paraW
	pl.alignedBox = box
	pl.lineEst = len(lines)
	pl.runeLen = len(paraRunes)
	pl.shaped = true
	pl.dirty = false
	pl.editLayout = nil

	d.totalLineEst += len(lines) - oldEst
	if paraW > d.width {
		d.width = paraW
	}
	d.shapeOps++
	d.sys.made++

	if delta := pl.height - oldH; delta != 0 {
		d.fenwickAdd(p, delta)
	}
}

func (d *DocLayout) maybeRealignPara(p int) {
	if d.params.Width > 0 {
		return
	}
	pl := &d.paras[p]
	if !pl.shaped || pl.alignedBox == d.width {
		return
	}
	if d.params.Align == Left {
		pl.alignedBox = d.width
		return
	}
	if d.params.Align == Start {
		hasRTL := false
		for i := range pl.lines {
			if pl.lines[i].RTL {
				hasRTL = true
				break
			}
		}
		if !hasRTL {
			pl.alignedBox = d.width
			return
		}
	}
	oldBox := pl.alignedBox
	newBox := d.width
	indent := float32(0)
	if p == 0 {
		indent = max(d.params.Indent, 0)
	}
	for i := range pl.lines {
		line := &pl.lines[i]
		loOld, hiOld := float32(0), oldBox
		loNew, hiNew := float32(0), newBox
		if p == 0 && i == 0 && indent > 0 {
			if line.RTL {
				hiOld -= indent
				hiNew -= indent
			} else {
				loOld += indent
				loNew += indent
			}
		}
		align := d.params.Align
		if line.RTL {
			switch align {
			case Start:
				align = End
			case End:
				align = Start
			}
		}
		var xOld, xNew float32
		switch align {
		case Center:
			xOld = loOld + (hiOld-loOld-line.Width)/2
			xNew = loNew + (hiNew-loNew-line.Width)/2
		case End, Right:
			xOld = hiOld - line.Width
			xNew = hiNew - line.Width
		default:
			xOld = loOld
			xNew = loNew
		}
		dx := xNew - xOld
		if dx != 0 {
			line.X += dx
			for j := range line.Glyphs {
				line.Glyphs[j].X += dx
			}
			line.edit = nil
			pl.editLayout = nil
		}
	}
	pl.alignedBox = newBox
}

// ForEachVisibleParagraph ensures paragraphs intersecting [y0, y1) are shaped
// and invokes fn with each paragraph's document-local Y offset and height in DIPs.
func (d *DocLayout) ForEachVisibleParagraph(y0, y1 float32, fn func(paraIdx int, paraY, paraH float32) bool) {
	if d == nil || fn == nil || len(d.paras) == 0 || y1 <= y0 || y1 <= 0 {
		return
	}
	d.EnsureWindow(y0, y1)
	totalH := d.TotalHeight()
	if totalH > 0 && y0 >= totalH {
		return
	}
	p0 := d.ParagraphAtY(y0)
	curY := d.fenwickSum(p0)
	for p := p0; p < len(d.paras); p++ {
		paraY := float32(curY)
		if paraY >= y1 {
			break
		}
		pl := &d.paras[p]
		if curY+pl.height > float64(y0) {
			d.maybeRealignPara(p)
			if !fn(p, paraY, float32(pl.height)) {
				return
			}
		}
		curY += pl.height
	}
}

// ForEachVisibleLine ensures visible paragraphs intersecting [y0, y1) are shaped
// and invokes fn for every visible line in order until fn returns false.
// lineIdx is the paragraph-local line index within paraIdx, and paraY is the
// paragraph's document-local Y offset in DIPs.
func (d *DocLayout) ForEachVisibleLine(y0, y1 float32, fn func(lineIdx int, paraIdx int, paraY float32, line *Line) bool) {
	if d == nil || fn == nil || len(d.paras) == 0 || y1 <= y0 || y1 <= 0 {
		return
	}
	d.EnsureWindow(y0, y1)
	totalH := d.TotalHeight()
	if totalH > 0 && y0 >= totalH {
		return
	}
	p0 := d.ParagraphAtY(y0)
	curY := d.fenwickSum(p0)
	for p := p0; p < len(d.paras); p++ {
		paraY := float32(curY)
		if paraY >= y1 {
			break
		}
		pl := &d.paras[p]
		if curY+pl.height > float64(y0) {
			d.maybeRealignPara(p)
			for li := range pl.lines {
				ln := &pl.lines[li]
				ly0 := paraY + ln.Y
				ly1 := ly0 + ln.Height
				if ly1 <= y0 {
					continue
				}
				if ly0 >= y1 {
					return
				}
				if !fn(li, p, paraY, ln) {
					return
				}
			}
		}
		curY += pl.height
	}
}

// ParagraphLines ensures paragraph paraIdx is shaped and returns its paragraph-local lines.
func (d *DocLayout) ParagraphLines(paraIdx int) []Line {
	if d == nil || paraIdx < 0 || paraIdx >= len(d.paras) {
		return nil
	}
	d.ensurePara(paraIdx)
	d.maybeRealignPara(paraIdx)
	return d.paras[paraIdx].lines
}

func (d *DocLayout) paraShim(paraIdx int) *Layout {
	pl := &d.paras[paraIdx]
	if pl.editLayout != nil && pl.editLayout.gen == d.gen {
		return pl.editLayout
	}
	paraText := d.src.Paragraph(paraIdx)
	var p Params
	if d.styler != nil {
		ps := d.styler(paraIdx, paraText)
		defaultLang := ""
		if d.sys != nil {
			defaultLang = d.sys.lang
		}
		p, _ = applyParagraphStyle(d.params, paraIdx, ps, defaultLang)
		if ps.Spans != nil {
			p.Spans = EncodeSpans(ps.Spans)
		} else if len(d.spans) > 0 {
			rStart, rEnd := d.src.ParagraphRuneRange(paraIdx)
			if localSpans := spansIn(d.spans, rStart, rEnd); len(localSpans) > 0 {
				p.Spans = EncodeSpans(localSpans)
			}
		}
	} else {
		p = d.params
		if paraIdx > 0 {
			p.Indent = 0
		}
		if len(d.spans) > 0 {
			rStart, rEnd := d.src.ParagraphRuneRange(paraIdx)
			localSpans := spansIn(d.spans, rStart, rEnd)
			if len(localSpans) > 0 {
				p.Spans = EncodeSpans(localSpans)
			} else {
				p.Spans = ""
			}
		} else {
			p.Spans = ""
		}
	}
	p.Text = paraText
	pl.editLayout = &Layout{
		Params:    p,
		Runes:     []rune(paraText),
		Lines:     pl.lines,
		Width:     pl.width,
		Height:    float32(pl.height),
		gen:       d.gen,
		validUTF8: utf8.ValidString(paraText),
	}
	return pl.editLayout
}

// LineAt returns the (paraIdx, lineIdx) holding document rune index runeIdx.
func (d *DocLayout) LineAt(runeIdx int) (paraIdx, lineIdx int) {
	if d == nil || d.src == nil || len(d.paras) == 0 {
		return -1, -1
	}
	runeIdx = max(0, min(runeIdx, d.src.RuneLen()))
	paraIdx = d.src.ParagraphAtRune(runeIdx)
	d.ensurePara(paraIdx)
	rStart, _ := d.src.ParagraphRuneRange(paraIdx)
	shim := d.paraShim(paraIdx)
	return paraIdx, shim.LineAt(runeIdx - rStart)
}

// CaretAt computes caret geometry (x, y, h) in document-local DIPs while shaping
// only the single paragraph containing pos.Index.
func (d *DocLayout) CaretAt(pos CaretPosition) (x, y, h float32) {
	if d == nil || d.src == nil || len(d.paras) == 0 {
		return 0, 0, 0
	}
	pos.Index = max(0, min(pos.Index, d.src.RuneLen()))
	paraIdx := d.src.ParagraphAtRune(pos.Index)
	d.ensurePara(paraIdx)
	d.maybeRealignPara(paraIdx)
	rStart, _ := d.src.ParagraphRuneRange(paraIdx)
	shim := d.paraShim(paraIdx)
	cx, cy, ch := shim.CaretAt(CaretPosition{Index: pos.Index - rStart, Affinity: pos.Affinity})
	return cx, d.ParagraphY(paraIdx) + cy, ch
}

// PositionAt hit-tests document coordinates (x, y) while shaping only the hit paragraph.
func (d *DocLayout) PositionAt(x, y float32) CaretPosition {
	if d == nil || d.src == nil || len(d.paras) == 0 {
		return CaretPosition{}
	}
	paraIdx := d.ParagraphAtY(y)
	d.ensurePara(paraIdx)
	d.maybeRealignPara(paraIdx)
	paraY := d.ParagraphY(paraIdx)
	shim := d.paraShim(paraIdx)
	localPos := shim.PositionAt(x, y-paraY)
	rStart, _ := d.src.ParagraphRuneRange(paraIdx)
	return CaretPosition{Index: rStart + localPos.Index, Affinity: localPos.Affinity}
}

// AppendLinePrimitives appends retained glyph primitives for (paraIdx, lineIdx)
// shifted by paraY in DIPs and using document rune offsets for ColorSpan resolution.
func (d *DocLayout) AppendLinePrimitives(dst []scene.Primitive, paraIdx, lineIdx int, paraY float32, layerID scene.LayerID, defaultParam scene.ParamID, defaultRGBA uint32, spans []ColorSpan, scale float32, shade Shade, opaque bool) []scene.Primitive {
	if d == nil || d.sys == nil || d.src == nil || paraIdx < 0 || paraIdx >= len(d.paras) {
		return dst
	}
	pl := &d.paras[paraIdx]
	if lineIdx < 0 || lineIdx >= len(pl.lines) {
		return dst
	}
	runeOff := 0
	if len(spans) > 0 {
		runeOff, _ = d.src.ParagraphRuneRange(paraIdx)
	}
	return d.sys.appendLinePrimitivesSpanned(dst, &pl.lines[lineIdx], runeOff, 0, paraY, layerID, defaultParam, defaultRGBA, spans, scale, shade, opaque)
}

// AppendParagraphPrimitives ensures paraIdx is shaped and appends retained glyph
// primitives for all lines in paraIdx at origin (ox, oy) using paragraph-local
// rune offsets for localSpans.
func (d *DocLayout) AppendParagraphPrimitives(dst []scene.Primitive, paraIdx int, ox, oy float32, layerID scene.LayerID, defaultParam scene.ParamID, defaultRGBA uint32, localSpans []ColorSpan, scale float32, shade Shade, opaque bool) []scene.Primitive {
	if d == nil || d.sys == nil || d.src == nil || paraIdx < 0 || paraIdx >= len(d.paras) {
		return dst
	}
	d.ensurePara(paraIdx)
	d.maybeRealignPara(paraIdx)
	pl := &d.paras[paraIdx]
	for li := range pl.lines {
		dst = d.sys.appendLinePrimitivesSpanned(dst, &pl.lines[li], 0, ox, oy, layerID, defaultParam, defaultRGBA, localSpans, scale, shade, opaque)
	}
	return dst
}

// AppendDecorations appends retained decoration primitives for glyph range [i, j)
// of (paraIdx, lineIdx) shifted by paraY in DIPs.
func (d *DocLayout) AppendDecorations(dst []scene.Primitive, paraIdx, lineIdx int, paraY float32, i, j int, layerID scene.LayerID, colorParam scene.ParamID, inlineRGBA uint32, scale float32, dec Decoration, ls LineStyle) []scene.Primitive {
	if d == nil || d.sys == nil || d.src == nil || paraIdx < 0 || paraIdx >= len(d.paras) {
		return dst
	}
	pl := &d.paras[paraIdx]
	if lineIdx < 0 || lineIdx >= len(pl.lines) {
		return dst
	}
	shim := d.paraShim(paraIdx)
	prev := len(dst)
	dst = d.sys.AppendDecorations(dst, shim, lineIdx, i, j, layerID, colorParam, inlineRGBA, scale, dec, ls)
	if paraY != 0 {
		for k := prev; k < len(dst); k++ {
			dst[k].Bounds[1] += paraY
		}
	}
	return dst
}

// AppendLineRangeRects appends visual highlight rectangles for document rune range
// [start, end) on (paraIdx, lineIdx), shifted by paraY in DIPs.
func (d *DocLayout) AppendLineRangeRects(dst []Rect, paraIdx, lineIdx int, paraY float32, start, end int) []Rect {
	if d == nil || d.src == nil || paraIdx < 0 || paraIdx >= len(d.paras) {
		return dst
	}
	pl := &d.paras[paraIdx]
	if lineIdx < 0 || lineIdx >= len(pl.lines) {
		return dst
	}
	rStart, _ := d.src.ParagraphRuneRange(paraIdx)
	shim := d.paraShim(paraIdx)
	prev := len(dst)
	dst = shim.AppendLineRangeRects(dst, lineIdx, start-rStart, end-rStart)
	if paraY != 0 {
		for k := prev; k < len(dst); k++ {
			dst[k].Y += paraY
		}
	}
	return dst
}

// AppendSelection appends visual selection rectangles for document rune range [start, end)
// restricted to paragraphs intersecting [y0, y1) (or all selected paragraphs when y1 <= y0).
func (d *DocLayout) AppendSelection(dst []Rect, start, end int, y0, y1 float32) []Rect {
	if d == nil || d.src == nil || len(d.paras) == 0 {
		return dst
	}
	if start > end {
		start, end = end, start
	}
	if start == end {
		return dst
	}
	pStart := d.src.ParagraphAtRune(start)
	pEnd := d.src.ParagraphAtRune(end)
	if y1 > y0 {
		d.EnsureWindow(y0, y1)
		wy0 := d.ParagraphAtY(y0)
		wy1 := d.ParagraphAtY(y1)
		pStart = max(pStart, wy0)
		pEnd = min(pEnd, wy1)
	}
	if pStart > pEnd {
		return dst
	}
	curY := d.fenwickSum(pStart)
	for p := pStart; p <= pEnd; p++ {
		paraY := float32(curY)
		if y1 > y0 && paraY >= y1 {
			break
		}
		d.ensurePara(p)
		d.maybeRealignPara(p)
		pl := &d.paras[p]
		if y1 <= y0 || curY+pl.height > float64(y0) {
			rStart, rEnd := d.src.ParagraphRuneRange(p)
			localStart := max(start-rStart, 0)
			localEnd := min(end-rStart, rEnd-rStart)
			on := p < len(d.paras)-1 && end > rEnd
			shim := d.paraShim(p)
			prev := len(dst)
			dst = shim.AppendSelection(dst, localStart, localEnd, on)
			if paraY != 0 {
				for k := prev; k < len(dst); k++ {
					dst[k].Y += paraY
				}
			}
		}
		curY += pl.height
	}
	return dst
}

// MaterializeLayout builds and returns a full *Layout containing all Runes and Lines
// for legacy callers requiring whole-document Layout slices.
func (d *DocLayout) MaterializeLayout() *Layout {
	if d == nil || d.src == nil {
		return nil
	}
	if d.src.Version() != d.srcVersion || d.src.hasDirty {
		d.SyncSource()
	}
	curGen := uint64(0)
	if d.sys != nil {
		curGen = d.sys.Generation()
	}
	if d.materialized != nil && d.matVersion == d.srcVersion && d.matGen == curGen {
		return d.materialized
	}

	fullP := d.params
	fullP.Text = d.src.String()

	if d.sys == nil {
		runes := []rune(fullP.Text)
		d.materialized = &Layout{
			Params:    fullP,
			Runes:     runes,
			validUTF8: utf8.ValidString(fullP.Text),
		}
		d.matVersion = d.srcVersion
		d.matGen = curGen
		return d.materialized
	}
	if d.params.MaxLines > 0 {
		d.materialized = d.sys.Layout(fullP)
		d.matVersion = d.srcVersion
		d.matGen = d.sys.Generation()
		return d.materialized
	}

	// Ensure every paragraph is shaped (reusing already-shaped paragraphs).
	if d.shapedCount < len(d.paras) || d.sys.Generation() != d.gen {
		if d.sys.Generation() != d.gen {
			d.refreshMetrics()
			d.reestimateAll()
		}
		d.sys.mu.Lock()
		d.sys.takeAppFonts()
		d.sys.engine().resetScratch()
		for p := range d.paras {
			if !d.paras[p].shaped || d.paras[p].dirty {
				d.shapeParaLocked(p)
			}
		}
		d.sys.mu.Unlock()
	}

	totalRunes := d.src.RuneLen()
	runes := make([]rune, 0, totalRunes)
	totalLines := 0
	for p := range d.paras {
		totalLines += len(d.paras[p].lines)
	}
	lines := make([]Line, 0, totalLines)

	var y float64
	var maxW float32
	var fonts []*Font
	for p := range d.paras {
		d.maybeRealignPara(p)
		pl := &d.paras[p]
		rStart := len(runes)
		if p > 0 {
			runes = append(runes, '\n')
			rStart = len(runes)
		}
		paraText := d.src.Paragraph(p)
		for _, r := range paraText {
			runes = append(runes, r)
		}
		paraY := float32(y)
		for i := range pl.lines {
			ln := pl.lines[i]
			ln.edit = nil
			ln.Start += rStart
			ln.End += rStart
			ln.Y += paraY
			ln.Baseline += paraY
			ln.GlyphYOffset += paraY
			ln.GlyphClusterOffset += rStart
			lines = append(lines, ln)
		}
		if pl.width > maxW {
			maxW = pl.width
		}
		y += pl.height
		fonts = appendLineFonts(fonts, pl.lines)
	}

	l := &Layout{
		Params:    fullP,
		Runes:     runes,
		Lines:     lines,
		Width:     maxW,
		Height:    float32(y),
		gen:       d.gen,
		validUTF8: utf8.ValidString(fullP.Text),
		fonts:     fonts,
	}
	d.materialized = l
	d.matVersion = d.srcVersion
	d.matGen = d.gen
	return l
}
