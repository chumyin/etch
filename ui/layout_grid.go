package ui

import "math"

type gridTrackState struct {
	kind     TrackKind
	minVal   float32
	maxVal   float32
	fr       float32
	fitLimit float32
	size     float32
	pos      float32
	frozen   bool
}

type gridItemState struct {
	id          NodeID
	col         uint16
	row         uint16
	colSpan     uint16
	rowSpan     uint16
	hasCol      bool
	hasRow      bool
	prevX       float32
	prevY       float32
	prevW       float32
	prevH       float32
	baseline    float32
	sizeChanged bool
}

func (v *View) gridTemplates(g *coldGrid, isRow bool) []Track {
	if g == nil {
		return nil
	}
	if isRow {
		if g.rowLen == 0 {
			return nil
		}
		return v.gridTracks[g.rowOff : g.rowOff+uint32(g.rowLen)]
	}
	if g.colLen == 0 {
		return nil
	}
	return v.gridTracks[g.colOff : g.colOff+uint32(g.colLen)]
}

func (v *View) gridCellPlacement(ch NodeID) (colStart, rowStart, colSpan, rowSpan uint16) {
	colSpan = 1
	rowSpan = 1
	clIdx := v.nodes.at(int(ch)).coldLayout
	if clIdx == 0 {
		return 0, 0, 1, 1
	}
	exIdx := v.coldLayouts.at(int(clIdx)).extraIdx
	if exIdx == 0 {
		return 0, 0, 1, 1
	}
	ex := v.coldLayoutExtras.at(int(exIdx))
	if ex.gridColSpan > 1 {
		colSpan = ex.gridColSpan
	}
	if ex.gridRowSpan > 1 {
		rowSpan = ex.gridRowSpan
	}
	return ex.gridColStart, ex.gridRowStart, colSpan, rowSpan
}

func gridOccBitIdx(col, row, fixedDim int, colMajor bool) int {
	if colMajor {
		return col*fixedDim + row
	}
	return row*fixedDim + col
}

func (v *View) ensureGridOccBits(occBase, maxBit int) {
	needWords := (maxBit + 64) / 64
	haveWords := len(v.gridOccScratch) - occBase
	for haveWords < needWords {
		v.gridOccScratch = append(v.gridOccScratch, 0)
		haveWords++
	}
}

func (v *View) gridOccFree(occBase, col, row, colSpan, rowSpan, fixedDim int, colMajor bool) bool {
	for dr := range rowSpan {
		for dc := range colSpan {
			bit := gridOccBitIdx(col+dc, row+dr, fixedDim, colMajor)
			wIdx := occBase + bit/64
			if wIdx < len(v.gridOccScratch) && v.gridOccScratch[wIdx]&(uint64(1)<<(uint(bit)&63)) != 0 {
				return false
			}
		}
	}
	return true
}

func (v *View) gridOccMark(occBase, col, row, colSpan, rowSpan, fixedDim int, colMajor bool) {
	var maxBit int
	if colMajor {
		maxBit = (col+colSpan-1)*fixedDim + (row + rowSpan - 1)
	} else {
		maxBit = (row+rowSpan-1)*fixedDim + (col + colSpan - 1)
	}
	v.ensureGridOccBits(occBase, maxBit)
	for dr := range rowSpan {
		for dc := range colSpan {
			bit := gridOccBitIdx(col+dc, row+dr, fixedDim, colMajor)
			v.gridOccScratch[occBase+bit/64] |= uint64(1) << (uint(bit) & 63)
		}
	}
}

func makeGridTrackState(t Track) gridTrackState {
	switch t.Kind {
	case TrackKindFixed:
		fv := max(t.Min, 0)
		return gridTrackState{kind: TrackKindFixed, minVal: fv, maxVal: fv, size: fv}
	case TrackKindFr:
		fr := max(t.Min, 0)
		return gridTrackState{kind: TrackKindFr, maxVal: math.MaxFloat32, fr: fr}
	case TrackKindFitContent:
		lim := max(t.Max, 0)
		return gridTrackState{kind: TrackKindFitContent, maxVal: 0, fitLimit: lim}
	case TrackKindMinMax:
		mn := max(t.Min, 0)
		mx := max(t.Max, mn)
		return gridTrackState{kind: TrackKindMinMax, minVal: mn, maxVal: mx}
	default:
		return gridTrackState{kind: t.Kind}
	}
}

func distributeSpanDeficit(tracks []gridTrackState, start, span int, gap, want float32, preferFr bool) {
	if span <= 1 {
		return
	}
	var cur float32
	flexCount := 0
	for i := start; i < start+span; i++ {
		if i > start {
			cur += gap
		}
		cur += tracks[i].minVal
		if tracks[i].kind != TrackKindFixed && (!preferFr || tracks[i].kind == TrackKindFr || tracks[i].kind == TrackKindAuto || tracks[i].kind == TrackKindMinMax) {
			flexCount++
		}
	}
	rem := want - cur
	if rem <= 1e-4 {
		return
	}
	if flexCount == 0 {
		for i := start; i < start+span; i++ {
			if tracks[i].kind != TrackKindFixed {
				flexCount++
			}
		}
	}
	if flexCount == 0 {
		return
	}
	share := rem / float32(flexCount)
	for i := start; i < start+span; i++ {
		tr := &tracks[i]
		if tr.kind == TrackKindFixed {
			continue
		}
		if tr.kind == TrackKindMinMax {
			add := min(share, max(tr.maxVal-tr.minVal, 0))
			tr.minVal += add
			continue
		}
		if tr.kind == TrackKindFitContent {
			add := min(share, max(tr.fitLimit-tr.minVal, 0))
			tr.minVal += add
			if tr.minVal > tr.maxVal {
				tr.maxVal = tr.minVal
			}
			continue
		}
		tr.minVal += share
		if tr.minVal > tr.maxVal && tr.kind != TrackKindFr {
			tr.maxVal = tr.minVal
		}
	}
}

func resolveGridTracks(tracks []gridTrackState, avail float32, gap float32, hug bool, hasFr bool) float32 {
	n := len(tracks)
	if n == 0 {
		return 0
	}
	totalGaps := float32(0)
	if n > 1 && gap > 0 {
		totalGaps = gap * float32(n-1)
	}

	// 1. Assign base sizes for Fixed, intrinsic, and MinMax tracks.
	var nonFrBase, totalDesiredAuto float32
	var totalFr float32
	for i := range tracks {
		tr := &tracks[i]
		switch tr.kind {
		case TrackKindFixed:
			tr.size = tr.minVal
			nonFrBase += tr.size
		case TrackKindMinContent:
			tr.size = tr.minVal
			nonFrBase += tr.size
		case TrackKindMaxContent:
			tr.size = tr.maxVal
			nonFrBase += tr.size
		case TrackKindFitContent:
			tr.size = max(tr.minVal, min(tr.maxVal, tr.fitLimit))
			nonFrBase += tr.size
		case TrackKindMinMax:
			tr.size = tr.minVal
			nonFrBase += tr.size
			totalDesiredAuto += max(tr.maxVal-tr.minVal, 0)
		case TrackKindAuto:
			if hug {
				tr.size = tr.maxVal
			} else {
				tr.size = tr.maxVal
			}
			nonFrBase += tr.minVal
			totalDesiredAuto += max(tr.maxVal-tr.minVal, 0)
		case TrackKindFr:
			tr.size = tr.minVal
			totalFr += tr.fr
		}
	}

	// Adjust Auto tracks when constrained (!hug): shrink cleanly down to minVal if non-Fr overflows avail,
	// and if !hasFr allow MinMax tracks to grow toward maxVal within remaining free space.
	if !hug {
		remForAuto := max(avail-totalGaps-nonFrBase, 0)
		if hasFr {
			for i := range tracks {
				tr := &tracks[i]
				if tr.kind == TrackKindAuto {
					des := max(tr.maxVal-tr.minVal, 0)
					if totalDesiredAuto > remForAuto && totalDesiredAuto > 1e-4 {
						tr.size = tr.minVal + des*(remForAuto/totalDesiredAuto)
					} else {
						tr.size = tr.maxVal
					}
				} else if tr.kind == TrackKindMinMax {
					// Keep intrinsic content within [minVal, maxVal] while reserving remaining free space for Fr.
					tr.size = min(max(tr.minVal, min(tr.fitLimit, tr.maxVal)), tr.maxVal)
				}
			}
		} else {
			for i := range tracks {
				tr := &tracks[i]
				if tr.kind == TrackKindAuto || tr.kind == TrackKindMinMax {
					des := max(tr.maxVal-tr.minVal, 0)
					if totalDesiredAuto > remForAuto && totalDesiredAuto > 1e-4 {
						tr.size = tr.minVal + des*(remForAuto/totalDesiredAuto)
					} else {
						tr.size = tr.maxVal
					}
				}
			}
		}
	} else {
		for i := range tracks {
			tr := &tracks[i]
			if tr.kind == TrackKindMinMax {
				tr.size = min(max(tr.minVal, tr.fitLimit), tr.maxVal)
			}
		}
	}

	// 2. Resolve Fr tracks.
	var nonFrSum float32
	for i := range tracks {
		if tracks[i].kind != TrackKindFr {
			nonFrSum += tracks[i].size
		}
	}
	if totalFr > 0 {
		if hug {
			var frUnit float32
			for i := range tracks {
				tr := &tracks[i]
				if tr.kind == TrackKindFr && tr.fr > 0 {
					u := tr.maxVal
					if u == math.MaxFloat32 {
						u = 0
					}
					if tr.minVal/tr.fr > frUnit {
						frUnit = tr.minVal / tr.fr
					}
					if tr.fitLimit/tr.fr > frUnit {
						frUnit = tr.fitLimit / tr.fr
					}
				}
			}
			for i := range tracks {
				tr := &tracks[i]
				if tr.kind == TrackKindFr {
					tr.size = max(tr.minVal, tr.fr*frUnit)
				}
			}
		} else {
			rem := avail - totalGaps - nonFrSum
			if rem < 0 {
				rem = 0
			}
			// Freeze-and-redistribute for Fr tracks whose minimum size already exceeds proportional share.
			remFr := totalFr
			for iter := 0; iter < n; iter++ {
				if remFr <= 1e-4 {
					break
				}
				froze := false
				unit := rem / remFr
				for i := range tracks {
					tr := &tracks[i]
					if tr.kind == TrackKindFr && !tr.frozen && tr.fr*unit < tr.minVal {
						tr.frozen = true
						tr.size = tr.minVal
						rem = max(rem-tr.minVal, 0)
						remFr -= tr.fr
						froze = true
					}
				}
				if !froze {
					unit = 0
					if remFr > 1e-4 {
						unit = rem / remFr
					}
					for i := range tracks {
						tr := &tracks[i]
						if tr.kind == TrackKindFr && !tr.frozen {
							tr.size = tr.fr * unit
						}
					}
					break
				}
			}
		}
	}

	pos := float32(0)
	for i := range tracks {
		if i > 0 {
			pos += gap
		}
		tracks[i].pos = pos
		pos += tracks[i].size
	}
	return pos
}

func (v *View) buildGridPlacement(parent NodeID, g *coldGrid) (itemBase, numCols, numRows int, colMajor bool) {
	itemBase = len(v.gridItemScratch)
	occBase := len(v.gridOccScratch)

	flow := GridFlowRow
	if g != nil {
		flow = g.flow
	}
	colMajor = flow == GridFlowColumn || flow == GridFlowColumnDense
	dense := flow == GridFlowRowDense || flow == GridFlowColumnDense

	expCols := 1
	expRows := 1
	if g != nil {
		if g.colLen > 0 {
			expCols = int(g.colLen)
		}
		if g.rowLen > 0 {
			expRows = int(g.rowLen)
		}
	}

	n := v.nodes.at(int(parent))
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isTransparentEmptyScope(ch) || v.isEffectiveFloat(ch) {
			continue
		}
		cs, rs, cw, rh := v.gridCellPlacement(ch)
		it := gridItemState{
			id:      ch,
			colSpan: cw,
			rowSpan: rh,
			hasCol:  cs > 0,
			hasRow:  rs > 0,
		}
		if cs > 0 {
			it.col = cs - 1
		}
		if rs > 0 {
			it.row = rs - 1
		}
		if int(it.col+it.colSpan) > expCols {
			expCols = int(it.col + it.colSpan)
		}
		if int(it.row+it.rowSpan) > expRows {
			expRows = int(it.row + it.rowSpan)
		}
		if !colMajor && int(it.colSpan) > expCols {
			expCols = int(it.colSpan)
		}
		if colMajor && int(it.rowSpan) > expRows {
			expRows = int(it.rowSpan)
		}
		v.gridItemScratch = append(v.gridItemScratch, it)
	}

	items := v.gridItemScratch[itemBase:]
	if len(items) == 0 {
		v.gridOccScratch = v.gridOccScratch[:occBase]
		return itemBase, 0, 0, colMajor
	}

	numCols = expCols
	numRows = expRows
	fixedDim := numCols
	if colMajor {
		fixedDim = numRows
	}

	// Pass 1: Definite 2D placements (both col & row explicit).
	for i := range items {
		it := &items[i]
		if it.hasCol && it.hasRow {
			c, r := int(it.col), int(it.row)
			cw, rh := int(it.colSpan), int(it.rowSpan)
			v.gridOccMark(occBase, c, r, cw, rh, fixedDim, colMajor)
			if c+cw > numCols {
				numCols = c + cw
			}
			if r+rh > numRows {
				numRows = r + rh
			}
		}
	}

	// Pass 2: Sparse or dense placement for remaining items.
	curCol, curRow := 0, 0
	for i := range items {
		it := &items[i]
		if it.hasCol && it.hasRow {
			continue
		}
		cw, rh := int(it.colSpan), int(it.rowSpan)
		if !colMajor {
			r := curRow
			c := curCol
			if dense {
				r, c = 0, 0
			}
			if it.hasRow {
				r = int(it.row)
				c = 0
			}
			if it.hasCol {
				c = int(it.col)
				if c < curCol && !dense && !it.hasRow {
					r++
				}
			}
			for {
				if it.hasCol {
					c = int(it.col)
					if c+cw <= numCols && v.gridOccFree(occBase, c, r, cw, rh, fixedDim, false) {
						break
					}
					r++
				} else {
					if c+cw > numCols {
						c = 0
						r++
						continue
					}
					if v.gridOccFree(occBase, c, r, cw, rh, fixedDim, false) {
						break
					}
					c++
				}
			}
			it.col, it.row = uint16(c), uint16(r)
			v.gridOccMark(occBase, c, r, cw, rh, fixedDim, false)
			if c+cw > numCols {
				numCols = c + cw
			}
			if r+rh > numRows {
				numRows = r + rh
			}
			if !dense {
				curRow = r
				curCol = c + cw
				if curCol >= numCols {
					curCol = 0
					curRow++
				}
			}
		} else {
			c := curCol
			r := curRow
			if dense {
				c, r = 0, 0
			}
			if it.hasCol {
				c = int(it.col)
				r = 0
			}
			if it.hasRow {
				r = int(it.row)
				if r < curRow && !dense && !it.hasCol {
					c++
				}
			}
			for {
				if it.hasRow {
					r = int(it.row)
					if r+rh <= numRows && v.gridOccFree(occBase, c, r, cw, rh, fixedDim, true) {
						break
					}
					c++
				} else {
					if r+rh > numRows {
						r = 0
						c++
						continue
					}
					if v.gridOccFree(occBase, c, r, cw, rh, fixedDim, true) {
						break
					}
					r++
				}
			}
			it.col, it.row = uint16(c), uint16(r)
			v.gridOccMark(occBase, c, r, cw, rh, fixedDim, true)
			if c+cw > numCols {
				numCols = c + cw
			}
			if r+rh > numRows {
				numRows = r + rh
			}
			if !dense {
				curCol = c
				curRow = r + rh
				if curRow >= numRows {
					curRow = 0
					curCol++
				}
			}
		}
	}
	v.gridOccScratch = v.gridOccScratch[:occBase]
	return itemBase, numCols, numRows, colMajor
}

func (v *View) layoutGrid(parent NodeID, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedW, usedH, outBaseline float32, hasFloat bool) {
	return v.solveGrid(parent, rtl, insets, innerW, innerH, hugW, hugH, false)
}

func (v *View) measureGrid(parent NodeID, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedW, usedH, outBaseline float32) {
	w, h, base, _ := v.solveGrid(parent, rtl, insets, innerW, innerH, hugW, hugH, true)
	return w, h, base
}

func (v *View) solveGrid(parent NodeID, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH, measureOnly bool) (usedW, usedH, outBaseline float32, hasFloat bool) {
	n := v.nodes.at(int(parent))
	var g *coldGrid
	var colGap, rowGap float32
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		colGap = cl.gap[0]
		rowGap = cl.gap[1]
		if cl.gridIdx != 0 {
			g = &v.coldGrids[cl.gridIdx]
		}
	}
	mainAl := AlignStretch
	crossAl := AlignStretch
	if g != nil && g.flags&gridFlagAlignMain != 0 {
		mainAl = n.mainAlign()
	}
	if g != nil && g.flags&gridFlagAlignCross != 0 {
		crossAl = n.crossAlign()
	}

	// Collapse hidden children with SizeCollapsed and track whether floats exist.
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if !measureOnly && (cn.isCollapsed() || v.isTransparentEmptyScope(ch)) {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
		} else if v.isEffectiveFloat(ch) {
			hasFloat = true
		}
	}

	itemBase, numCols, numRows, _ := v.buildGridPlacement(parent, g)
	numItems := len(v.gridItemScratch) - itemBase
	if numItems == 0 {
		v.gridItemScratch = v.gridItemScratch[:itemBase]
		return 0, 0, 0, hasFloat
	}

	trackBase := len(v.gridTrackScratch)

	// Populate column & row track descriptors on scratch.
	colTmpls := v.gridTemplates(g, false)
	rowTmpls := v.gridTemplates(g, true)
	autoCol := TrackAuto()
	autoRow := TrackAuto()
	if g != nil {
		autoCol = g.autoCol
		autoRow = g.autoRow
	}
	hasColFr := false
	for c := range numCols {
		t := autoCol
		if c < len(colTmpls) {
			t = colTmpls[c]
		}
		if t.Kind == TrackKindFr {
			hasColFr = true
		}
		v.gridTrackScratch = append(v.gridTrackScratch, makeGridTrackState(t))
	}
	rowTrackOff := len(v.gridTrackScratch)
	hasRowFr := false
	for r := range numRows {
		t := autoRow
		if r < len(rowTmpls) {
			t = rowTmpls[r]
		}
		if t.Kind == TrackKindFr {
			hasRowFr = true
		}
		v.gridTrackScratch = append(v.gridTrackScratch, makeGridTrackState(t))
	}

	// Pass 1: Intrinsic column sizing (index into gridTrackScratch safely across recursive child calls).
	maxColSpan := 1
	for i := range numItems {
		it := v.gridItemScratch[itemBase+i]
		if int(it.colSpan) > maxColSpan {
			maxColSpan = int(it.colSpan)
		}
		trCol := v.gridTrackScratch[trackBase+int(it.col)]
		if it.colSpan == 1 && trCol.kind != TrackKindFixed && (hugW || trCol.kind != TrackKindFr) {
			minW, maxW := v.intrinsicWidths(it.id, innerH, rtl)
			szW := v.nodes.at(int(it.id)).sizeAt(0)
			if szW.Kind == SizePercent && !hugW {
				pw := resolveAxis(szW, innerW, false)
				minW, maxW = pw, pw
			}
			// Re-slice safely after recursive child call.
			tr := &v.gridTrackScratch[trackBase+int(it.col)]
			switch tr.kind {
			case TrackKindFr:
				if minW > tr.fitLimit {
					tr.fitLimit = minW
				}
				if maxW > tr.maxVal {
					tr.maxVal = maxW
				}
			case TrackKindMinMax:
				if minW > tr.minVal {
					tr.minVal = min(minW, tr.maxVal)
				}
				if maxW > tr.fitLimit {
					tr.fitLimit = min(maxW, tr.maxVal)
				}
			case TrackKindFitContent:
				if minW > tr.minVal {
					tr.minVal = minW
				}
				if maxW > tr.maxVal {
					tr.maxVal = maxW
				}
			default: // Auto, MinContent, MaxContent
				if minW > tr.minVal {
					tr.minVal = minW
				}
				if maxW > tr.maxVal {
					tr.maxVal = maxW
				}
			}
		}
	}
	for span := 2; span <= maxColSpan; span++ {
		for i := range numItems {
			it := v.gridItemScratch[itemBase+i]
			if int(it.colSpan) != span {
				continue
			}
			minW, maxW := v.intrinsicWidths(it.id, innerH, rtl)
			cols := v.gridTrackScratch[trackBase : trackBase+numCols]
			distributeSpanDeficit(cols, int(it.col), span, colGap, minW, false)
			// Also ensure Auto tracks can fit maxW when unconstrained.
			var curMax float32
			for c := int(it.col); c < int(it.col)+span; c++ {
				if c > int(it.col) {
					curMax += colGap
				}
				curMax += cols[c].maxVal
			}
			if maxW > curMax {
				autoCnt := 0
				for c := int(it.col); c < int(it.col)+span; c++ {
					if cols[c].kind == TrackKindAuto || cols[c].kind == TrackKindMaxContent {
						autoCnt++
					}
				}
				if autoCnt > 0 {
					add := (maxW - curMax) / float32(autoCnt)
					for c := int(it.col); c < int(it.col)+span; c++ {
						if cols[c].kind == TrackKindAuto || cols[c].kind == TrackKindMaxContent {
							cols[c].maxVal += add
						}
					}
				}
			}
		}
	}

	cols := v.gridTrackScratch[trackBase : trackBase+numCols]
	usedW = resolveGridTracks(cols, innerW, colGap, hugW, hasColFr)
	targetW := innerW
	if hugW {
		targetW = usedW
	}

	// Pass 2: Lay out / measure each item in its resolved column span width, collecting row sizes.
	v.preLayoutGridItems(v.gridItemScratch[itemBase:itemBase+numItems], v.gridTrackScratch[trackBase:trackBase+numCols], colGap, rtl)
	maxRowSpan := 1
	for i := range numItems {
		it := v.gridItemScratch[itemBase+i]
		if int(it.rowSpan) > maxRowSpan {
			maxRowSpan = int(it.rowSpan)
		}
		cols = v.gridTrackScratch[trackBase : trackBase+numCols]
		var spanW float32
		for c := int(it.col); c < int(it.col+it.colSpan); c++ {
			if c > int(it.col) {
				spanW += colGap
			}
			spanW += cols[c].size
		}
		cn := v.nodes.at(int(it.id))
		prevRect := cn.rect
		szW := v.effectiveAxis(it.id, 0)
		szH := v.effectiveAxis(it.id, 1)
		caH := mainAl
		if sa, ok := cn.alignSelf(); ok {
			caH = sa
		}
		fillW := szW.Kind == SizeFill || (caH == AlignStretch && szW.Kind == SizeAuto)

		var cw, chSz, cBase float32
		if measureOnly {
			cw, chSz, cBase = v.measureNode(it.id, spanW, innerH, fillW, false, rtl)
		} else {
			caV := crossAl
			if sa, ok := cn.alignSelf(); ok {
				caV = sa
			}
			fillH := szH.Kind == SizeFill || (caV == AlignStretch && szH.Kind == SizeAuto)
			// Only force fillH when row height is deterministic (`Fixed`), or keep unconstrained here and stretch on final placement?
			// Wait: measure/layout with `availH = rowH` if row is fixed, else `innerH`!
			rowHAvail := innerH
			forceRowH := false
			if it.rowSpan == 1 && v.gridTrackScratch[rowTrackOff+int(it.row)].kind == TrackKindFixed {
				rowHAvail = v.gridTrackScratch[rowTrackOff+int(it.row)].size
				forceRowH = fillH
			}
			v.layoutNodeAt(it.id, 0, 0, spanW, rowHAvail, fillW, forceRowH, false, rtl)
			cr := v.nodes.at(int(it.id)).rect
			cw, chSz = cr[2], cr[3]
			cBase = v.nodeBaseline(it.id)
			if cBase <= 0 {
				cBase = cr[3]
			}
		}
		_ = cw
		it.prevX, it.prevY, it.prevW, it.prevH = prevRect[0], prevRect[1], prevRect[2], prevRect[3]
		it.baseline = cBase
		it.sizeChanged = prevRect[2] != cw || prevRect[3] != chSz
		v.gridItemScratch[itemBase+i] = it

		if it.rowSpan == 1 {
			tr := &v.gridTrackScratch[rowTrackOff+int(it.row)]
			if tr.kind != TrackKindFixed {
				if chSz > tr.minVal {
					if tr.kind == TrackKindMinMax {
						tr.minVal = min(chSz, tr.maxVal)
						if chSz > tr.fitLimit {
							tr.fitLimit = min(chSz, tr.maxVal)
						}
					} else {
						tr.minVal = chSz
						tr.fitLimit = chSz
					}
				}
				if chSz > tr.maxVal && tr.kind != TrackKindMinMax && tr.kind != TrackKindFr {
					tr.maxVal = chSz
				}
			}
		}
	}

	rows := v.gridTrackScratch[rowTrackOff : rowTrackOff+numRows]
	for span := 2; span <= maxRowSpan; span++ {
		for i := range numItems {
			it := v.gridItemScratch[itemBase+i]
			if int(it.rowSpan) != span {
				continue
			}
			chSz := it.prevH
			if !measureOnly {
				chSz = v.nodes.at(int(it.id)).rect[3]
			}
			distributeSpanDeficit(rows, int(it.row), span, rowGap, chSz, false)
		}
	}
	usedH = resolveGridTracks(rows, innerH, rowGap, hugH, hasRowFr)

	// Re-measure first baseline across row 0 when AlignBaseline is active or measuring.
	firstRowBase := float32(0)
	var maxAscent, maxDescent float32
	hasRow0Base := false
	for i := range numItems {
		it := v.gridItemScratch[itemBase+i]
		if it.row == 0 {
			cn := v.nodes.at(int(it.id))
			ca := crossAl
			if sa, ok := cn.alignSelf(); ok {
				ca = sa
			}
			if ca == AlignBaseline {
				hasRow0Base = true
				if it.baseline > maxAscent {
					maxAscent = it.baseline
				}
				chSz := v.nodes.at(int(it.id)).rect[3]
				if measureOnly {
					chSz = it.prevH
				}
				if d := chSz - it.baseline; d > maxDescent {
					maxDescent = d
				}
			}
		}
	}
	if hasRow0Base {
		firstRowBase = insets.Top + maxAscent
		if !hasRowFr && numRows > 0 && rows[0].kind != TrackKindFixed && maxAscent+maxDescent > rows[0].size {
			delta := (maxAscent + maxDescent) - rows[0].size
			rows[0].size += delta
			for r := 1; r < numRows; r++ {
				rows[r].pos += delta
			}
			usedH += delta
		}
	} else {
		firstRowBase = insets.Top + v.gridItemScratch[itemBase].baseline
	}

	if measureOnly {
		v.gridTrackScratch = v.gridTrackScratch[:trackBase]
		v.gridItemScratch = v.gridItemScratch[:itemBase]
		return usedW, usedH, firstRowBase, hasFloat
	}

	// Pass 3: Final child placement within cell bounds + RTL mirroring.
	for i := range numItems {
		it := v.gridItemScratch[itemBase+i]
		cols = v.gridTrackScratch[trackBase : trackBase+numCols]
		rows = v.gridTrackScratch[rowTrackOff : rowTrackOff+numRows]

		cellX := cols[it.col].pos
		var spanW float32
		for c := int(it.col); c < int(it.col+it.colSpan); c++ {
			if c > int(it.col) {
				spanW += colGap
			}
			spanW += cols[c].size
		}
		if rtl {
			cellX = targetW - (cellX + spanW)
		}
		cellX += insets.Left

		cellY := insets.Top + rows[it.row].pos
		var spanH float32
		for r := int(it.row); r < int(it.row+it.rowSpan); r++ {
			if r > int(it.row) {
				spanH += rowGap
			}
			spanH += rows[r].size
		}

		cn := v.nodes.at(int(it.id))
		axH := mainAl
		axV := crossAl
		if sa, ok := cn.alignSelf(); ok {
			axH = sa
			axV = sa
		}
		if rtl {
			switch axH {
			case AlignStart:
				axH = AlignEnd
			case AlignEnd:
				axH = AlignStart
			}
		}

		// Re-layout child if vertical stretch/Fill needs exact final cell height (e.g. Fr row or AlignStretch).
		szH := v.effectiveAxis(it.id, 1)
		szW := v.effectiveAxis(it.id, 0)
		needReH := (szH.Kind == SizeFill || (axV == AlignStretch && szH.Kind == SizeAuto)) && cn.rect[3] != spanH
		needReW := (szW.Kind == SizeFill || (axH == AlignStretch && szW.Kind == SizeAuto)) && cn.rect[2] != spanW
		if needReH || needReW {
			v.layoutNodeAt(it.id, cellX, cellY, spanW, spanH, szW.Kind == SizeFill || (axH == AlignStretch && szW.Kind == SizeAuto), szH.Kind == SizeFill || (axV == AlignStretch && szH.Kind == SizeAuto), false, rtl)
			cn = v.nodes.at(int(it.id))
		}

		offX := float32(0)
		if cn.rect[2] < spanW {
			switch axH {
			case AlignCenter:
				offX = (spanW - cn.rect[2]) * 0.5
			case AlignEnd:
				offX = spanW - cn.rect[2]
			}
		}
		offY := float32(0)
		if axV == AlignBaseline && it.row == 0 && hasRow0Base {
			offY = maxAscent - it.baseline
		} else if cn.rect[3] < spanH {
			switch axV {
			case AlignCenter:
				offY = (spanH - cn.rect[3]) * 0.5
			case AlignEnd:
				offY = spanH - cn.rect[3]
			}
		}
		cn.rect[0] = cellX + offX
		cn.rect[1] = cellY + offY
		if it.sizeChanged || cn.rect[0] != it.prevX || cn.rect[1] != it.prevY {
			v.markLayoutCommitDirty(it.id)
		}
	}
	v.gridTrackScratch = v.gridTrackScratch[:trackBase]
	v.gridItemScratch = v.gridItemScratch[:itemBase]
	return usedW, usedH, firstRowBase, hasFloat
}
