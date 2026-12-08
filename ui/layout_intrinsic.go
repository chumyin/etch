package ui

import (
	"math"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/canvas"
)

// measureNode resolves intrinsic/constrained dimensions of id using the 4-slot LRU
// measure cache so nested containers stay O(N) instead of O(2^D).
func (v *View) measureNode(id NodeID, availW, availH float32, forceW, forceH, parentRTL bool) (w, h, baseline float32) {
	w, h, baseline, _, _ = v.measureNodeIndep(id, availW, availH, forceW, forceH, parentRTL)
	return w, h, baseline
}

func (v *View) measureNodeIndep(id NodeID, availW, availH float32, forceW, forceH, parentRTL bool) (w, h, baseline float32, indepW, indepH bool) {
	n := v.nodes.at(int(id))
	if n.isCollapsed() {
		return 0, 0, 0, true, true
	}
	if n.firstChild == 0 && n.coldLayout == 0 && n.coldPaint == 0 && n.layoutFlags == 0 &&
		n.kind != nodeText && n.kind != nodeScope {
		szW := n.sizeAt(0)
		szH := n.sizeAt(1)
		if forceW {
			w = max(availW, 0)
		} else {
			w = resolveAxis(szW, availW, false)
		}
		if forceH {
			h = max(availH, 0)
		} else {
			h = resolveAxis(szH, availH, false)
		}
		indepW = !forceW && szW.Kind != SizePercent && szW.Kind != SizeFill
		indepH = !forceH && szH.Kind != SizePercent && szH.Kind != SizeFill
		return w, h, 0, indepW, indepH
	}
	rtl := v.resolveRTL(id, parentRTL)
	var cacheFlags uint8 = memoValid
	if forceW {
		cacheFlags |= memoForceW
	}
	if forceH {
		cacheFlags |= memoForceH
	}
	if rtl {
		cacheFlags |= memoRTL
	}
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if cl.cacheGen == v.layoutGen {
			modeMask := cacheFlags & (memoForceW | memoForceH | memoRTL)
			if cl.measIdx != 0 {
				mc := v.coldMeasureCaches.at(int(cl.measIdx))
				for si := range int(mc.cacheLen) {
					sl := &mc.cache[si]
					if (sl.flags&(memoForceW|memoForceH|memoRTL)) != modeMask || sl.flags&memoValid == 0 {
						continue
					}
					wOK := sl.availW == availW || (!forceW && (sl.flags&memoIndepW != 0 || (sl.flags&memoFitW != 0 && availW >= sl.outW-1e-4 && availW <= sl.availW+1e-4)))
					if !wOK {
						continue
					}
					hOK := sl.availH == availH || (!forceH && sl.flags&memoIndepH != 0)
					if !hOK {
						continue
					}
					return sl.outW, sl.outH, sl.baseline, sl.flags&memoIndepW != 0, sl.flags&memoIndepH != 0
				}
			} else if cl.memoFlags&memoValid != 0 && (cl.memoFlags&(memoForceW|memoForceH|memoRTL)) == modeMask &&
				cl.memoAvailW == availW && cl.memoAvailH == availH {
				return n.rect[2], n.rect[3], cl.baseline, false, false
			}
		}
	}

	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, rtl)
	}
	var minW, minH, aspect float32
	maxW, maxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
	hasPctLimitW := false
	hasPctLimitH := false
	if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).extraIdx != 0 {
		ex := v.coldLayoutExtras.at(int(v.coldLayouts.at(int(n.coldLayout)).extraIdx))
		hasPctLimitW = ex.minW.Kind == SizePercent || ex.maxW.Kind == SizePercent
		hasPctLimitH = ex.minH.Kind == SizePercent || ex.maxH.Kind == SizePercent
		minW, maxW, minH, maxH, aspect = v.sizeLimits(id, availW, availH)
	}
	szW := n.sizeAt(0)
	szH := n.sizeAt(1)
	indepW = !forceW && szW.Kind != SizePercent && szW.Kind != SizeFill && !hasPctLimitW
	indepH = !forceH && szH.Kind != SizePercent && szH.Kind != SizeFill && !hasPctLimitH
	fitW := false

	if n.kind == nodeText {
		wFixed := forceW || szW.Kind == SizeFixed || szW.Kind == SizePercent
		hFixed := forceH || szH.Kind == SizeFixed || szH.Kind == SizePercent
		textAvailW := max(availW, 0)
		if forceW {
			textAvailW = min(max(max(availW, 0), minW), maxW)
		} else if wFixed {
			textAvailW = min(max(resolveAxis(szW, availW, false), minW), maxW)
		} else if maxW < textAvailW {
			textAvailW = maxW
		}
		mw, mh, tBase := v.measureTextNodeBase(id, max(textAvailW-insets.Left-insets.Right, 0), rtl)
		w = mw + insets.Left + insets.Right
		h = mh + insets.Top + insets.Bottom
		if forceW {
			w = max(availW, 0)
		} else if wFixed {
			w = resolveAxis(szW, availW, false)
		}
		if forceH {
			h = max(availH, 0)
		} else if hFixed {
			h = resolveAxis(szH, availH, false)
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
		baseline = insets.Top + tBase

		noWrap := n.coldText != 0 && v.textStyleEntry(v.coldTexts.at(int(n.coldText))).opts.NoWrap
		if !wFixed && !noWrap && aspect == 0 {
			if w < availW-0.5 && w < maxW-0.5 {
				fitW = true
			}
			indepW = false
			if !hFixed && !fitW {
				indepH = false
			}
		}
		if indepW {
			cacheFlags |= memoIndepW
		}
		if indepH {
			cacheFlags |= memoIndepH
		}
		if fitW {
			cacheFlags |= memoFitW
		}
		v.storeMeasureCache(id, availW, availH, w, h, baseline, cacheFlags)
		return w, h, baseline, indepW, indepH
	}

	wKnown := forceW || szW.Kind == SizeFixed || szW.Kind == SizePercent
	hKnown := forceH || szH.Kind == SizeFixed || szH.Kind == SizePercent
	w = -1
	h = -1
	if forceW {
		w = min(max(max(availW, 0), minW), maxW)
	} else if wKnown {
		w = min(max(resolveAxis(szW, availW, false), minW), maxW)
	}
	if forceH {
		h = min(max(max(availH, 0), minH), maxH)
	} else if hKnown {
		h = min(max(resolveAxis(szH, availH, false), minH), maxH)
	}
	if w >= 0 && h >= 0 {
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, true, true)
		if indepW {
			cacheFlags |= memoIndepW
		}
		if indepH {
			cacheFlags |= memoIndepH
		}
		v.storeMeasureCache(id, availW, availH, w, h, 0, cacheFlags)
		return w, h, 0, indepW, indepH
	}

	var gap [2]float32
	if n.coldLayout != 0 {
		gap = v.coldLayouts.at(int(n.coldLayout)).gap
	}

	innerAvailW := max(min(availW, maxW)-insets.Left-insets.Right, 0)
	innerAvailH := max(min(availH, maxH)-insets.Top-insets.Bottom, 0)
	if w >= 0 {
		innerAvailW = max(w-insets.Left-insets.Right, 0)
	}
	if h >= 0 {
		innerAvailH = max(h-insets.Top-insets.Bottom, 0)
	}

	var cwSum, chSum, cwMax, chMax, firstBase float32
	firstBase = -1
	cnt := 0
	wFixedOwn := szW.Kind == SizeFixed && !forceW && !hasPctLimitW
	hFixedOwn := szH.Kind == SizeFixed && !forceH && !hasPctLimitH
	switch n.kind {
	case nodeWrap:
		var lineW, lineH, wrapMaxW, wrapTotH float32
		lineCnt := 0
		lineCount := 0
		allChildrenIndepW := true
		allChildrenIndepH := true
		for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
			if v.nodes.at(int(ch)).isCollapsed() || v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
				continue
			}
			cw, chSz, cb, ciW, ciH := v.measureNodeIndep(ch, innerAvailW, innerAvailH, false, false, rtl)
			allChildrenIndepW = allChildrenIndepW && ciW
			allChildrenIndepH = allChildrenIndepH && ciH
			if firstBase < 0 && cb > 0 {
				firstBase = insets.Top + cb
			}
			addW := cw
			if lineCnt > 0 {
				addW += gap[0]
			}
			if lineCnt > 0 && lineW+addW > innerAvailW+1e-4 {
				if lineW > wrapMaxW {
					wrapMaxW = lineW
				}
				if wrapTotH > 0 {
					wrapTotH += gap[1]
				}
				wrapTotH += lineH
				lineW = cw
				lineH = chSz
				lineCnt = 1
				lineCount++
			} else {
				lineW += addW
				if chSz > lineH {
					lineH = chSz
				}
				lineCnt++
				if lineCount == 0 {
					lineCount = 1
				}
			}
		}
		if lineCnt > 0 {
			if lineW > wrapMaxW {
				wrapMaxW = lineW
			}
			if wrapTotH > 0 {
				wrapTotH += gap[1]
			}
			wrapTotH += lineH
		}
		if w < 0 {
			w = wrapMaxW + insets.Left + insets.Right
		}
		if h < 0 {
			h = wrapTotH + insets.Top + insets.Bottom
		}
		if !wFixedOwn {
			if lineCount <= 1 && allChildrenIndepW && wrapMaxW < innerAvailW-0.5 && w < maxW-0.5 {
				fitW = true
			}
			indepW = false
		}
		if !hFixedOwn {
			indepH = indepH && allChildrenIndepH && (lineCount <= 1 && allChildrenIndepW)
		}

	case nodeGrid:
		gw, gh, gb := v.measureGrid(id, rtl, insets, innerAvailW, innerAvailH, w < 0, h < 0)
		if w < 0 {
			w = gw + insets.Left + insets.Right
		}
		if h < 0 {
			h = gh + insets.Top + insets.Bottom
		}
		if gb > 0 {
			firstBase = gb
		}
		if !wFixedOwn {
			indepW = false
		}
		if !hFixedOwn {
			indepH = false
		}

	default:
		if n.layoutFlags&layoutFlagCustom != 0 && n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).hookIdx != 0 {
			if custom := v.nodeHooks.at(int(v.coldLayouts.at(int(n.coldLayout)).hookIdx)).custom; custom != nil {
				cw, ch, cb, _ := v.layoutCustom(id, custom, rtl, insets, innerAvailW, innerAvailH, w < 0, h < 0, true)
				if w < 0 {
					w = cw + insets.Left + insets.Right
				}
				if h < 0 {
					h = ch + insets.Top + insets.Bottom
				}
				if cb > 0 {
					firstBase = cb
				}
				if !wFixedOwn {
					indepW = false
				}
				if !hFixedOwn {
					indepH = false
				}
				break
			}
		}
		allChildrenIndepW := true
		allChildrenIndepH := true
		for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
			if v.nodes.at(int(ch)).isCollapsed() || v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
				continue
			}
			cw, chSz, cb, ciW, ciH := v.measureNodeIndep(ch, innerAvailW, innerAvailH, false, false, rtl)
			allChildrenIndepW = allChildrenIndepW && ciW
			allChildrenIndepH = allChildrenIndepH && ciH
			if firstBase < 0 && cb > 0 {
				firstBase = insets.Top + cb
			}
			cwSum += cw
			chSum += chSz
			if cw > cwMax {
				cwMax = cw
			}
			if chSz > chMax {
				chMax = chSz
			}
			cnt++
		}
		if !wFixedOwn {
			indepW = indepW && allChildrenIndepW
			if aspect > 0 && !allChildrenIndepH {
				indepW = false
			}
		}
		if !hFixedOwn {
			indepH = indepH && allChildrenIndepH && allChildrenIndepW
		}
		switch n.kind {
		case nodeRow:
			if cnt > 1 && gap[0] > 0 {
				cwSum += gap[0] * float32(cnt-1)
			}
			if w < 0 {
				w = cwSum + insets.Left + insets.Right
			}
			if h < 0 {
				h = chMax + insets.Top + insets.Bottom
			}
		case nodeCol:
			if cnt > 1 && gap[1] > 0 {
				chSum += gap[1] * float32(cnt-1)
			}
			if w < 0 {
				w = cwMax + insets.Left + insets.Right
			}
			if h < 0 {
				h = chSum + insets.Top + insets.Bottom
			}
		default:
			if w < 0 {
				w = cwMax + insets.Left + insets.Right
			}
			if h < 0 {
				h = chMax + insets.Top + insets.Bottom
			}
		}
	}

	w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wKnown, hKnown)
	if aspect > 0 {
		if wKnown && !hKnown {
			indepH = indepW
		} else if hKnown && !wKnown {
			indepW = indepH
		}
	}
	if firstBase > 0 {
		baseline = firstBase
	}
	if indepW {
		cacheFlags |= memoIndepW
	}
	if indepH {
		cacheFlags |= memoIndepH
	}
	if fitW {
		cacheFlags |= memoFitW
	}
	v.storeMeasureCache(id, availW, availH, w, h, baseline, cacheFlags)
	return w, h, baseline, indepW, indepH
}

func (v *View) intrinsicWidths(id NodeID, availH float32, parentRTL bool) (minW, maxW float32) {
	n := v.nodes.at(int(id))
	if n.isCollapsed() {
		return 0, 0
	}
	rtl := v.resolveRTL(id, parentRTL)
	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, rtl)
	}
	var cMinW float32
	cMaxW := float32(math.MaxFloat32)
	if n.coldLayout != 0 {
		cMinW, cMaxW, _, _, _ = v.sizeLimits(id, math.MaxFloat32, availH)
	}

	if n.kind == nodeText && n.coldText != 0 {
		ct := v.coldTexts.at(int(n.coldText))
		if n.coldLayout != 0 && !ct.dirty && v.layoutGen != 0 {
			if mIdx := v.coldLayouts.at(int(n.coldLayout)).measIdx; mIdx != 0 {
				mc := v.coldMeasureCaches.at(int(mIdx))
				if mc.intrGen == v.layoutGen {
					return mc.intrMinW, mc.intrMaxW
				}
			}
		}
		if v.rt != nil && v.rt.Text != nil {
			p := v.textParamsForRTL(ct, 0, rtl)
			minTW, maxTW := v.rt.Text.IntrinsicWidths(p)
			minW = min(max(minTW+insets.Left+insets.Right, cMinW), cMaxW)
			maxW = min(max(maxTW+insets.Left+insets.Right, cMinW), cMaxW)
			if szW := n.sizeAt(0); szW.Kind == SizeFixed {
				fw := min(max(szW.Val, cMinW), cMaxW)
				minW, maxW = fw, fw
			}
			cl := v.allocColdLayout(n)
			mc := v.allocColdMeasureCache(cl)
			mc.intrMinW, mc.intrMaxW, mc.intrGen = minW, maxW, v.layoutGen
			return minW, maxW
		}
	}

	mw, _, _ := v.measureNode(id, math.MaxFloat32, availH, false, false, parentRTL)
	return mw, mw
}

func (v *View) effectiveDir(id NodeID) Dir {
	for cur := id; cur != 0 && int(cur) < v.nodes.len(); cur = v.nodes.at(int(cur)).parent {
		if d := v.nodes.at(int(cur)).dir(); d != DirAuto {
			return d
		}
	}
	if v.surf != nil && v.surf.Env().RightToLeft {
		return DirRTL
	}
	return DirLTR
}

func (v *View) textParamsFor(id NodeID, ct *coldText, maxW float32) text.Params {
	return v.textParamsForRTL(ct, maxW, v.effectiveDir(id) == DirRTL)
}

func (v *View) textParamsForRTL(ct *coldText, maxW float32, rtl bool) text.Params {
	str := ct.str
	se := v.textStyleEntry(ct)
	spansStr := se.opts.Spans
	if ex := v.coldTextExtraOf(ct); ex != nil {
		if ex.encodedSpans != "" {
			spansStr = ex.encodedSpans
		}
	}
	maxLines := se.opts.MaxLines
	if maxLines <= 0 && se.opts.NoWrap && se.opts.Truncate != TruncateNone {
		maxLines = 1
	}
	if se.opts.NoWrap && se.opts.Truncate == TruncateNone &&
		((!rtl && se.opts.Align == text.Start) || se.opts.Align == text.Left) {
		maxW = 0
	}
	style := se.style
	if ts := v.textScale(); ts != 1 {
		base := style.Size
		if base <= 0 {
			base = 14
		}
		style.Size = base * ts
		if spansStr != "" {
			if spans := text.DecodeSpans(spansStr); len(spans) > 0 {
				changed := false
				for i := range spans {
					if spans[i].Size > 0 {
						spans[i].Size *= ts
						changed = true
					}
				}
				if changed {
					spansStr = text.EncodeSpans(spans)
				}
			}
		}
	}
	return text.Params{
		Text:           str,
		Style:          style,
		Width:          maxW,
		MaxLines:       maxLines,
		Ellipsis:       se.opts.Ellipsis,
		TruncateMiddle: se.opts.Truncate == TruncateMiddle,
		TruncateStart:  se.opts.Truncate == TruncateStart,
		NoWrap:         se.opts.NoWrap,
		NoBreakWords:   se.opts.NoBreakWords,
		Align:          se.opts.Align,
		Justify:        se.opts.Justify,
		Balance:        se.opts.Balance,
		Pretty:         se.opts.Pretty,
		Indent:         se.opts.Indent,
		RTL:            rtl,
		Spans:          spansStr,
	}
}

func (v *View) measureTextNode(id NodeID, maxW float32) (w, h float32) {
	w, h, _ = v.measureTextNodeBase(id, maxW, v.effectiveDir(id) == DirRTL)
	return w, h
}

func (v *View) measureTextNodeBase(id NodeID, maxW float32, rtl bool) (w, h, baseline float32) {
	n := v.nodes.at(int(id))
	if n.coldText == 0 {
		return 0, 0, 0
	}
	ct := v.coldTexts.at(int(n.coldText))
	noWrap := v.textStyleEntry(ct).opts.NoWrap
	if ct.hasMeas && ct.lastMeasRTL == rtl &&
		(noWrap || ct.lastMeasAvailW == maxW || (ct.lastMeasAvailW > 0 && ct.lastMeasSingleLine && maxW >= ct.lastMeasW)) {
		ct.lastMaxW = maxW
		return ct.lastMeasW, ct.lastMeasH, ct.lastMeasBase
	}
	params := v.textParamsForRTL(ct, maxW, rtl)
	singleLine := false
	var src *text.Source
	if ex := v.coldTextExtraOf(ct); ex != nil {
		src = ex.src
	}
	if src != nil {
		if ct.block == nil {
			if v.rt == nil || v.rt.Text == nil {
				return 0, 0, 0
			}
			v.subTextShapesCold++
			ct.lastMaxW = maxW
			var tShape time.Time
			if v.surf != nil && v.surf.ProbeEnabled() {
				tShape = time.Now()
			}
			spec := canvas.TextBlockSpec{
				Params:     params,
				Source:     src,
				JoinedRuns: true,
			}
			if nPool := len(v.textBlockPool); nPool > 0 {
				tb := v.textBlockPool[nPool-1]
				v.textBlockPool[nPool-1] = nil
				v.textBlockPool = v.textBlockPool[:nPool-1]
				tb.Reinit(v.surf, spec)
				ct.block = tb
			} else {
				ct.block = canvas.NewTextBlock(v.surf, spec)
			}
			if !tShape.IsZero() {
				v.subTextShapeNS += time.Since(tShape).Nanoseconds()
			}
		} else {
			if ct.block.Source() != src {
				v.subTextShapesCold++
				ct.block.SetSource(src)
			}
			if ct.lastMaxW != maxW || ct.block.Params() != params {
				v.subTextShapesCold++
				ct.lastMaxW = maxW
				var tShape time.Time
				if v.surf != nil && v.surf.ProbeEnabled() {
					tShape = time.Now()
				}
				ct.block.SetParams(params)
				if !tShape.IsZero() {
					v.subTextShapeNS += time.Since(tShape).Nanoseconds()
				}
			}
			if ct.dirty {
				ct.block.NotifySourceEdit()
			}
		}
		w, h = ct.block.Size()
		if !ct.block.HasContent() && h == 0 && w == 0 {
			return 0, 0, 0
		}
		baseline = ct.block.FirstBaseline()
		ct.lastMaxW = maxW
		ct.lastMeasAvailW = maxW
		ct.lastMeasW = w
		ct.lastMeasH = h
		ct.lastMeasBase = baseline
		ct.lastMeasRTL = rtl
		ct.lastMeasSingleLine = false
		ct.hasMeas = true
		return w, h, baseline
	}
	if ct.block == nil {
		if v.rt == nil || v.rt.Text == nil {
			return 0, 0, 0
		}
		v.subTextShapesCold++
		var tShape time.Time
		if v.surf != nil && v.surf.ProbeEnabled() {
			tShape = time.Now()
		}
		w, h, baseline, singleLine = v.rt.Text.Measure(params)
		if !tShape.IsZero() {
			v.subTextShapeNS += time.Since(tShape).Nanoseconds()
		}
		if params.Text == "" && h == 0 && w == 0 {
			return 0, 0, 0
		}
		ct.lastMaxW = maxW
		ct.lastMeasAvailW = maxW
		ct.lastMeasW = w
		ct.lastMeasH = h
		ct.lastMeasBase = baseline
		ct.lastMeasRTL = rtl
		ct.lastMeasSingleLine = singleLine
		ct.hasMeas = true
		return w, h, baseline
	} else {
		if !ct.block.HasContent() || ct.dirty || ct.lastMaxW != maxW || ct.block.Params() != params {
			v.subTextShapesCold++
			ct.lastMaxW = maxW
			var tShape time.Time
			if v.surf != nil && v.surf.ProbeEnabled() {
				tShape = time.Now()
			}
			ct.block.SetParams(params)
			if !tShape.IsZero() {
				v.subTextShapeNS += time.Since(tShape).Nanoseconds()
			}
		}
	}
	w, h = ct.block.Size()
	if !ct.block.HasContent() && h == 0 && w == 0 {
		return 0, 0, 0
	}
	baseline = ct.block.FirstBaseline()
	if dl := ct.block.DocLayout(); dl == nil {
		if l := ct.block.Layout(); l != nil {
			singleLine = len(l.Lines) <= 1
		}
	}
	ct.lastMeasAvailW = maxW
	ct.lastMeasW = w
	ct.lastMeasH = h
	ct.lastMeasBase = baseline
	ct.lastMeasRTL = rtl
	ct.lastMeasSingleLine = singleLine
	ct.hasMeas = true
	return w, h, baseline
}
