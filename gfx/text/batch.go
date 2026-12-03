package text

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	preLayoutMinBatch = 16
	docParaMinBatch   = 64
)

// ConcurrentShaping reports whether parallel text shaping across isolated worker
// engines is supported and safe on this System.
func (s *System) ConcurrentShaping() bool {
	if s == nil || s.closed.Load() {
		return false
	}
	if box := s.engBox.Load(); box != nil {
		return box.concurrent
	}
	if s.ensureEngine() == nil {
		return false
	}
	box := s.engBox.Load()
	return box != nil && box.concurrent
}

func (s *System) newWorkerSystem(uiFamily string, hasRen bool, renCopy [3]string, lang string) *System {
	w := &System{
		id:       nextSystemID.Add(1),
		apart:    true,
		uiFamily: uiFamily,
		lang:     lang,
		closer:   closeWhenUnreachable,
		fonts:    map[Style]*Font{},
		layouts:  map[Params]*cached{},
		marks:    map[markKey]float32{},
		pool:     &AtlasPool{},
	}
	if hasRen {
		r := renCopy
		w.rendering = &r
	}
	return w
}

func (s *System) acquireBatchWorkers(n int, uiFamily string, hasRen bool, renCopy [3]string, lang string) []*System {
	s.workerMu.Lock()
	defer s.workerMu.Unlock()
	out := make([]*System, 0, n)
	for len(out) < n && len(s.workers) > 0 {
		last := len(s.workers) - 1
		w := s.workers[last]
		s.workers = s.workers[:last]
		if w != nil && !w.closed.Load() {
			out = append(out, w)
		}
	}
	for len(out) < n {
		out = append(out, s.newWorkerSystem(uiFamily, hasRen, renCopy, lang))
	}
	return out
}

func (s *System) releaseBatchWorkers(ws []*System) {
	if len(ws) == 0 {
		return
	}
	if s.closed.Load() {
		for _, w := range ws {
			if w != nil {
				w.CloseEngine()
			}
		}
		return
	}
	s.workerMu.Lock()
	const maxPooledWorkers = 16
	for _, w := range ws {
		if w == nil || w.closed.Load() {
			continue
		}
		if len(s.workers) < maxPooledWorkers {
			s.workers = append(s.workers, w)
		} else {
			w.CloseEngine()
		}
	}
	s.workerMu.Unlock()
}

func (s *System) closeWorkers() {
	s.workerMu.Lock()
	ws := s.workers
	s.workers = nil
	s.workerMu.Unlock()
	for _, w := range ws {
		if w != nil {
			w.CloseEngine()
		}
	}
}

// PreLayoutBatch warms s's layout cache in parallel for uncached Params when at
// least preLayoutMinBatch unique misses exist and concurrent shaping is supported.
func (s *System) PreLayoutBatch(params []Params) {
	if s == nil || len(params) < preLayoutMinBatch || s.closed.Load() || !s.ConcurrentShaping() {
		return
	}

	s.mu.Lock()
	if s.closed.Load() || s.hasPrivateFonts {
		s.mu.Unlock()
		return
	}
	s.takeAppFonts()
	uiFamily := s.uiFamily
	var renCopy [3]string
	hasRen := s.rendering != nil
	if hasRen {
		renCopy = *s.rendering
	}
	lang := s.lang
	gen := s.gen

	if s.batchSeen == nil {
		s.batchSeen = make(map[Params]struct{}, len(params))
	} else {
		clear(s.batchSeen)
	}
	misses := make([]Params, 0, len(params))
	for i := range params {
		p := params[i]
		if p.Text == "" {
			continue
		}
		if _, dup := s.batchSeen[p]; dup {
			continue
		}
		s.batchSeen[p] = struct{}{}
		if _, ok := s.layouts[p]; ok {
			continue
		}
		if p.Width > 0 {
			if uc, ok := s.layouts[unwrappedParams(p)]; ok && alike(&uc.layout, p) {
				continue
			}
		}
		misses = append(misses, cloneParamsStrings(p, true))
	}
	clear(s.batchSeen)
	s.mu.Unlock()

	if len(misses) < preLayoutMinBatch {
		return
	}

	nWorkers := min(runtime.GOMAXPROCS(0), 8, (len(misses)+3)/4)
	if nWorkers < 2 {
		for i := range misses {
			s.LayoutFrom(nil, misses[i])
		}
		return
	}

	workers := s.acquireBatchWorkers(nWorkers, uiFamily, hasRen, renCopy, lang)
	results := make([]*cached, len(misses))
	var next atomic.Uint32
	var wg sync.WaitGroup
	wg.Add(len(workers))
	for wi := range workers {
		w := workers[wi]
		go func() {
			defer wg.Done()
			w.takeAppFonts()
			for {
				idx := int(next.Add(1) - 1)
				if idx >= len(misses) {
					return
				}
				c := w.layout(misses[idx])
				c.bytes = layoutBytes(c)
				results[idx] = c
			}
		}()
	}
	wg.Wait()
	s.releaseBatchWorkers(workers)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() || s.gen != gen {
		return
	}
	s.made += uint64(len(misses))
	for _, c := range results {
		if c == nil {
			continue
		}
		if _, exists := s.layouts[c.layout.Params]; exists {
			continue
		}
		if c.bytes <= maxLayoutBytes || c.bytes <= maxLargeLayoutBytes && s.roomBesideLive(c.bytes) {
			for s.oldest != nil && (s.overLayoutBudget(c.bytes) || len(s.layouts) >= maxLayouts) {
				s.removeLayout(s.oldest)
			}
			c.layout.inCache = true
			s.layouts[c.layout.Params] = c
			s.layoutBytes += c.bytes
			s.useLayout(c)
		}
	}
}

type docParaJob struct {
	idx       int
	text      string
	spans     []Span
	continues bool
}

type docParaResult struct {
	lines []Line
	width float32
	y     float32
	box   float32
	runes int
}

// preShapeParagraphs shapes uncached DocLayout paragraphs in parallel across isolated worker engines.
func (d *DocLayout) preShapeParagraphs(todo []int) {
	if len(todo) < docParaMinBatch || d.sys == nil || d.sys.closed.Load() || !d.sys.ConcurrentShaping() {
		return
	}
	d.sys.mu.Lock()
	if d.sys.closed.Load() || d.sys.hasPrivateFonts {
		d.sys.mu.Unlock()
		return
	}
	d.sys.takeAppFonts()
	uiFamily := d.sys.uiFamily
	var renCopy [3]string
	hasRen := d.sys.rendering != nil
	if hasRen {
		renCopy = *d.sys.rendering
	}
	lang := d.sys.lang
	d.sys.mu.Unlock()

	jobs := make([]docParaJob, len(todo))
	for i, p := range todo {
		paraText := d.src.Paragraph(p)
		var paraSpans []Span
		if len(d.spans) > 0 {
			rStart, rEnd := d.src.ParagraphRuneRange(p)
			paraSpans = spansIn(d.spans, rStart, rEnd)
		}
		jobs[i] = docParaJob{
			idx:       p,
			text:      paraText,
			spans:     paraSpans,
			continues: p < len(d.paras)-1,
		}
	}

	nWorkers := min(runtime.GOMAXPROCS(0), 8, (len(jobs)+3)/4)
	if nWorkers < 2 {
		return
	}
	baseParams := d.params
	if baseParams.Style.Lang == "" {
		baseParams.Style.Lang = lang
	}

	workers := d.sys.acquireBatchWorkers(nWorkers, uiFamily, hasRen, renCopy, lang)
	res := make([]docParaResult, len(jobs))
	var next atomic.Uint32
	var wg sync.WaitGroup
	wg.Add(len(workers))
	for wi := range workers {
		w := workers[wi]
		go func() {
			defer wg.Done()
			w.takeAppFonts()
			w.engine().resetScratch()
			m := metricsOf(w.font(baseParams.Style), baseParams.Style)
			for {
				ji := int(next.Add(1) - 1)
				if ji >= len(jobs) {
					return
				}
				jb := jobs[ji]
				wp := baseParams
				wp.Text = ""
				if wp.Style.TabSize > 0 && strings.ContainsRune(jb.text, '\t') {
					wp.Style.tabStop = w.tabStop(wp.Style)
				}
				if jb.idx > 0 {
					wp.Indent = 0
				}
				paraRunes := []rune(jb.text)
				var y float32
				lines, _ := w.paragraph(nil, wp, jb.spans, paraRunes, 0, len(paraRunes), 0, jb.continues, m, &y)

				indent := float32(0)
				if jb.idx == 0 {
					indent = max(baseParams.Indent, 0)
				}
				var paraW float32
				for li := range lines {
					lw := lines[li].Width
					if jb.idx == 0 && li == 0 {
						lw += indent
					}
					if lw > paraW {
						paraW = lw
					}
				}
				box := baseParams.Width
				if box <= 0 {
					box = max(d.width, paraW)
				}
				justify := wp.Justify && wp.Width > 0 && !wp.NoWrap
				for li := range lines {
					alignIdx := 1
					if jb.idx == 0 && li == 0 {
						alignIdx = 0
					}
					last := li == len(lines)-1
					if alignLine(&lines[li], paraRunes, wp, alignIdx, box, indent, justify, last) {
						lw := lines[li].Width
						if jb.idx == 0 && li == 0 {
							lw += indent
						}
						if lw > paraW {
							paraW = lw
						}
					}
				}
				res[ji] = docParaResult{
					lines: lines,
					width: paraW,
					y:     y,
					box:   box,
					runes: len(paraRunes),
				}
			}
		}()
	}
	wg.Wait()
	d.sys.releaseBatchWorkers(workers)

	for ji, jb := range jobs {
		r := res[ji]
		pl := &d.paras[jb.idx]
		oldEst := pl.lineEst
		if !pl.shaped {
			d.shapedCount++
		}
		pl.lines = r.lines
		pl.height = float64(r.y)
		pl.width = r.width
		pl.alignedBox = r.box
		pl.lineEst = len(r.lines)
		pl.runeLen = r.runes
		pl.shaped = true
		pl.dirty = false
		pl.editLayout = nil
		d.totalLineEst += len(r.lines) - oldEst
		if r.width > d.width {
			d.width = r.width
		}
		d.shapeOps++
	}
	d.sys.mu.Lock()
	d.sys.made += uint64(len(jobs))
	d.sys.mu.Unlock()
	d.rebuildFenwick()
}
