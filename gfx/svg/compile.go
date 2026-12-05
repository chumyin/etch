package svg

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
)

const (
	maxUseDepth      = 16
	maxGradientChain = 8
)

var unsupportedElements = map[string]bool{
	"filter":        true,
	"mask":          true,
	"pattern":       true,
	"foreignobject": true,
	"image":         true,
	"textpath":      true,
	"switch":        true,
	"a":             false,
}

func parseSVG(data []byte, basic bool) (*Doc, error) {
	xd, err := parseXML(data)
	if err != nil {
		return nil, err
	}
	rep := &unsupportedReport{}
	var sh styleSheet
	if !basic {
		sh = collectStyleSheets(xd.root, rep)
	} else {
		scanBasicAttrs(xd.root, rep)
	}

	if !basic {
		cascadeStyles(xd.root, sh, false)
	} else {
		cascadeBasicStyles(xd.root)
	}

	doc := &Doc{}
	rootVB, hasVB, rw, rh, align, mos := parseSVGDimensions(xd.root)
	doc.viewBox = rootVB
	doc.hasViewBox = hasVB
	doc.w = rw
	doc.h = rh
	doc.align = align
	doc.meetOrSlice = mos

	c := &compiler{
		xd:    xd,
		rep:   rep,
		basic: basic,
	}
	doc.ops = c.compileRoot(xd.root, rootVB)
	doc.pathCount = c.pathCount
	doc.textCount = c.textCount
	doc.usesCurrentColor = c.usesCurrent

	if !basic && sh.hasScheme {
		cascadeStyles(xd.root, sh, true)
		cd := &compiler{
			xd:    xd,
			rep:   rep,
			basic: basic,
		}
		doc.darkOps = cd.compileRoot(xd.root, rootVB)
		doc.usesCurrentColor = doc.usesCurrentColor || cd.usesCurrent
	}

	reportUnsupportedNodes(xd.root, rep, basic)
	doc.unsupported = rep.sorted()
	return doc, nil
}

func scanBasicAttrs(n *xmlNode, rep *unsupportedReport) {
	if n == nil || n.name == "#text" {
		return
	}
	for k, v := range n.attrs {
		if svgProperties[k] {
			n.props = append(n.props, cssDecl{name: k, val: strings.TrimSpace(v)})
		}
	}
	if s, ok := n.attr("style"); ok {
		for _, d := range parseCSSDecls(s) {
			if strings.Contains(d.val, "var(") {
				rep.add("var()")
				continue
			}
			n.props = append(n.props, d)
		}
	}
	for _, ch := range n.children {
		scanBasicAttrs(ch, rep)
	}
}

func cascadeBasicStyles(n *xmlNode) {
	if n == nil || n.name == "#text" {
		return
	}
	n.resolved = make(map[string]string, len(n.props)+8)
	n.own = make(map[string]bool, len(n.props))
	for _, d := range n.props {
		n.resolved[d.name] = d.val
		n.own[d.name] = true
	}
	if n.parent != nil {
		for k, pv := range n.parent.resolved {
			if inheritedProperties[k] {
				if _, set := n.resolved[k]; !set {
					n.resolved[k] = pv
				}
			}
		}
	}
	for _, ch := range n.children {
		cascadeBasicStyles(ch)
	}
}

func reportUnsupportedNodes(n *xmlNode, rep *unsupportedReport, basic bool) {
	if n == nil || n.name == "#text" {
		return
	}
	if unsupportedElements[n.name] {
		rep.add("<" + n.name + ">")
	}
	for _, prop := range []string{"mask", "filter"} {
		if v, ok := n.attr(prop); ok {
			if lv := strings.ToLower(strings.TrimSpace(v)); lv != "" && lv != "none" {
				rep.add(prop)
			}
		}
		if !basic {
			if v, ok := n.resolved[prop]; ok {
				if lv := strings.ToLower(strings.TrimSpace(v)); lv != "" && lv != "none" {
					rep.add(prop)
				}
			}
		}
	}
	for _, ch := range n.children {
		reportUnsupportedNodes(ch, rep, basic)
	}
}

func parseSVGDimensions(root *xmlNode) (vb geom.RectF, hasVB bool, w, h float32, align Align, mos MeetOrSlice) {
	align = AlignXMidYMid
	mos = AspectMeet
	if parStr, ok := root.attr("preserveaspectratio"); ok {
		if a, m, valid := ParsePreserveAspectRatio(parStr); valid {
			align, mos = a, m
		}
	}

	if vbStr, ok := root.attr("viewbox"); ok {
		if parsed, okVB := parseViewBoxAttr(vbStr); okVB {
			vb = parsed
			hasVB = true
		}
	}

	var wVal, hVal float64
	var hasW, hasH bool
	if ws, ok := root.attr("width"); ok && !strings.HasSuffix(strings.TrimSpace(ws), "%") {
		if v, okL := parseLength(ws, 300, 16); okL && v > 0 {
			wVal, hasW = v, true
		}
	}
	if hs, ok := root.attr("height"); ok && !strings.HasSuffix(strings.TrimSpace(hs), "%") {
		if v, okL := parseLength(hs, 150, 16); okL && v > 0 {
			hVal, hasH = v, true
		}
	}

	switch {
	case hasW && hasH:
		w, h = float32(wVal), float32(hVal)
	case hasW && hasVB && vb.W > 0:
		w = float32(wVal)
		h = float32(wVal * vb.H / vb.W)
	case hasH && hasVB && vb.H > 0:
		h = float32(hVal)
		w = float32(hVal * vb.W / vb.H)
	case hasVB:
		w, h = float32(vb.W), float32(vb.H)
	case hasW:
		w, h = float32(wVal), 150
	case hasH:
		w, h = 300, float32(hVal)
	default:
		w, h = 300, 150
	}

	if !hasVB {
		vb = geom.RectF{X: 0, Y: 0, W: float64(w), H: float64(h)}
	}
	return vb, hasVB, w, h, align, mos
}

func parseViewBoxAttr(s string) (geom.RectF, bool) {
	vals := parseLengthList(s, 1, 16)
	if len(vals) != 4 || vals[2] <= 0 || vals[3] <= 0 {
		return geom.RectF{}, false
	}
	return geom.RectF{X: float64(vals[0]), Y: float64(vals[1]), W: float64(vals[2]), H: float64(vals[3])}, true
}

type compiler struct {
	xd          *xmlDoc
	rep         *unsupportedReport
	basic       bool
	ops         []drawOp
	pathCount   int
	textCount   int
	usesCurrent bool
	useStack    []string
}

func (c *compiler) compileRoot(root *xmlNode, vb geom.RectF) []drawOp {
	c.ops = make([]drawOp, 0, 16)
	for _, ch := range root.children {
		c.compileNode(ch, vb, 16, nil)
	}
	return c.ops
}

func (c *compiler) resolveProp(n *xmlNode, override map[string]string, key string) string {
	if len(override) > 0 {
		if n != nil && n.own[key] {
			if v, ok := n.resolved[key]; ok {
				return v
			}
		}
		if v, ok := override[key]; ok {
			return v
		}
	}
	if n != nil && len(n.resolved) > 0 {
		if v, ok := n.resolved[key]; ok {
			return v
		}
	}
	return ""
}

func (c *compiler) compileNode(n *xmlNode, vp geom.RectF, fontPx float64, override map[string]string) {
	if n == nil || n.name == "#text" {
		return
	}
	switch n.name {
	case "defs", "style", "symbol", "lineargradient", "radialgradient",
		"clippath", "marker", "title", "desc", "metadata", "filter", "mask", "pattern":
		return
	}
	if strings.EqualFold(c.resolveProp(n, override, "display"), "none") {
		return
	}

	startLen := len(c.ops)

	pushedTransform := false
	if tfStr, ok := n.attr("transform"); ok && strings.TrimSpace(tfStr) != "" {
		if m, err := ParseTransform(tfStr); err == nil && !paint.IsIdentityMat2D(m) {
			c.ops = append(c.ops, drawOp{kind: opPushTransform, mat: m})
			pushedTransform = true
		}
	}

	pushedOpacity := false
	if opStr := c.resolveProp(n, override, "opacity"); opStr != "" {
		if opv, ok := parseUnitFloat(opStr); ok && opv < 1 {
			if opv <= 0 {
				c.ops = c.ops[:startLen]
				return
			}
			c.ops = append(c.ops, drawOp{kind: opPushOpacity, opacity: opv})
			pushedOpacity = true
		}
	}

	pushedClip := false
	if cpVal := c.resolveProp(n, override, "clip-path"); cpVal != "" && !strings.EqualFold(cpVal, "none") {
		if id, _, ok := parseURLRef(cpVal); ok {
			if cpNode := c.xd.ids[id]; cpNode != nil && cpNode.name == "clippath" {
				pushedClip = c.emitClipPath(cpNode, vp, fontPx)
			}
		}
	}

	bodyStart := len(c.ops)

	// Update active font-size for nested em units.
	curFontPx := fontPx
	if fs := c.resolveProp(n, override, "font-size"); fs != "" {
		if v, ok := parseLength(fs, fontPx, fontPx); ok && v > 0 {
			curFontPx = v
		}
	}

	hidden := strings.EqualFold(c.resolveProp(n, override, "visibility"), "hidden") ||
		strings.EqualFold(c.resolveProp(n, override, "visibility"), "collapse")

	switch n.name {
	case "g", "a":
		for _, ch := range n.children {
			c.compileNode(ch, vp, curFontPx, override)
		}
	case "svg":
		c.compileNestedSVG(n, vp, curFontPx, override)
	case "use":
		c.compileUse(n, vp, curFontPx, override)
	case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
		if !hidden {
			c.compileShape(n, vp, curFontPx, override)
		}
	case "text":
		if !hidden && !c.basic {
			c.compileText(n, vp, curFontPx, override)
		}
	}

	// Prune dead groups/transforms that emitted no draw operations.
	if len(c.ops) == bodyStart {
		c.ops = c.ops[:startLen]
		return
	}

	if pushedClip {
		c.ops = append(c.ops, drawOp{kind: opPopClip})
	}
	if pushedOpacity {
		c.ops = append(c.ops, drawOp{kind: opPopOpacity})
	}
	if pushedTransform {
		c.ops = append(c.ops, drawOp{kind: opPopTransform})
	}
}

func (c *compiler) compileNestedSVG(n *xmlNode, vp geom.RectF, fontPx float64, override map[string]string) {
	x := attrLen(n, "x", vp.W, fontPx, 0)
	y := attrLen(n, "y", vp.H, fontPx, 0)
	w := attrLen(n, "width", vp.W, fontPx, vp.W)
	h := attrLen(n, "height", vp.H, fontPx, vp.H)
	if w <= 0 || h <= 0 {
		return
	}
	childVP := geom.RectF{X: 0, Y: 0, W: w, H: h}
	dst := geom.RectF{X: x, Y: y, W: w, H: h}

	clipRect := dst
	pushedClip := false
	if ov, ok := n.attr("overflow"); !ok || (ov != "visible" && ov != "scroll") {
		c.ops = append(c.ops, drawOp{kind: opPushClipRect, rect: clipRect})
		pushedClip = true
	}

	pushedMat := false
	if vbStr, ok := n.attr("viewbox"); ok {
		if vb, okVB := parseViewBoxAttr(vbStr); okVB {
			align, mos := AlignXMidYMid, AspectMeet
			if parStr, okP := n.attr("preserveaspectratio"); okP {
				if a, m, valid := ParsePreserveAspectRatio(parStr); valid {
					align, mos = a, m
				}
			}
			mat := ViewBoxTransform(vb, dst, align, mos)
			c.ops = append(c.ops, drawOp{kind: opPushTransform, mat: mat})
			pushedMat = true
			childVP = vb
		}
	} else if x != 0 || y != 0 {
		c.ops = append(c.ops, drawOp{kind: opPushTransform, mat: paint.Translate2D(float32(x), float32(y))})
		pushedMat = true
	}

	for _, ch := range n.children {
		c.compileNode(ch, childVP, fontPx, override)
	}

	if pushedMat {
		c.ops = append(c.ops, drawOp{kind: opPopTransform})
	}
	if pushedClip {
		c.ops = append(c.ops, drawOp{kind: opPopClip})
	}
}

func (c *compiler) compileUse(n *xmlNode, vp geom.RectF, fontPx float64, parentOverride map[string]string) {
	if len(c.useStack) >= maxUseDepth {
		c.rep.add("use-depth-limit")
		return
	}
	href, ok := n.href()
	if !ok || !strings.HasPrefix(href, "#") {
		return
	}
	id := strings.TrimPrefix(href, "#")
	if id == "" || slices.Contains(c.useStack, id) {
		return
	}
	target := c.xd.ids[id]
	if target == nil {
		return
	}

	x := attrLen(n, "x", vp.W, fontPx, 0)
	y := attrLen(n, "y", vp.H, fontPx, 0)

	merged := make(map[string]string, len(parentOverride)+len(n.resolved))
	for k, v := range parentOverride {
		merged[k] = v
	}
	for k, v := range n.resolved {
		if inheritedProperties[k] {
			merged[k] = v
		}
	}

	c.useStack = append(c.useStack, id)
	defer func() {
		c.useStack = c.useStack[:len(c.useStack)-1]
	}()

	pushedTrans := false
	if x != 0 || y != 0 {
		c.ops = append(c.ops, drawOp{kind: opPushTransform, mat: paint.Translate2D(float32(x), float32(y))})
		pushedTrans = true
	}

	if target.name == "symbol" {
		w := attrLen(n, "width", vp.W, fontPx, vp.W)
		h := attrLen(n, "height", vp.H, fontPx, vp.H)
		if w > 0 && h > 0 {
			childVP := geom.RectF{X: 0, Y: 0, W: w, H: h}
			pushedMat := false
			if vbStr, okVB := target.attr("viewbox"); okVB {
				if vb, valid := parseViewBoxAttr(vbStr); valid {
					align, mos := AlignXMidYMid, AspectMeet
					if parStr, okP := target.attr("preserveaspectratio"); okP {
						if a, m, okPAR := ParsePreserveAspectRatio(parStr); okPAR {
							align, mos = a, m
						}
					}
					mat := ViewBoxTransform(vb, childVP, align, mos)
					c.ops = append(c.ops, drawOp{kind: opPushTransform, mat: mat})
					pushedMat = true
					childVP = vb
				}
			}
			for _, ch := range target.children {
				c.compileNode(ch, childVP, fontPx, merged)
			}
			if pushedMat {
				c.ops = append(c.ops, drawOp{kind: opPopTransform})
			}
		}
	} else {
		c.compileNode(target, vp, fontPx, merged)
	}

	if pushedTrans {
		c.ops = append(c.ops, drawOp{kind: opPopTransform})
	}
}

func (c *compiler) compileShape(n *xmlNode, vp geom.RectF, fontPx float64, override map[string]string) {
	cmds := buildShapeCommands(n, vp, fontPx)
	if len(cmds) == 0 {
		return
	}
	bbox := paint.PathBounds(cmds)
	compiledPath := paint.WrapPath(cmds)

	fillRule := paint.FillNonZero
	if strings.EqualFold(c.resolveProp(n, override, "fill-rule"), "evenodd") {
		fillRule = paint.FillEvenOdd
	}

	// Default SVG fill is black unless explicitly set or inherited.
	fillVal := c.resolveProp(n, override, "fill")
	if fillVal == "" {
		fillVal = "black"
	}
	fillOpacity := float32(1)
	if fo := c.resolveProp(n, override, "fill-opacity"); fo != "" {
		if v, ok := parseUnitFloat(fo); ok {
			fillOpacity = v
		}
	}
	fillPaint := c.compilePaint(fillVal, fillOpacity, bbox, vp, c.resolveProp(n, override, "color"))

	strokeVal := c.resolveProp(n, override, "stroke")
	strokeOpacity := float32(1)
	if so := c.resolveProp(n, override, "stroke-opacity"); so != "" {
		if v, ok := parseUnitFloat(so); ok {
			strokeOpacity = v
		}
	}
	var strokePaint compiledPaint
	var strokeStyle StrokeStyle
	var nonScaling bool
	if strokeVal != "" && !strings.EqualFold(strokeVal, "none") {
		diag := math.Hypot(vp.W, vp.H) / math.Sqrt2
		sw := float32(1)
		if swStr := c.resolveProp(n, override, "stroke-width"); swStr != "" {
			if v, ok := parseLength(swStr, diag, fontPx); ok {
				sw = float32(v)
			}
		}
		if sw > 0 {
			strokePaint = c.compilePaint(strokeVal, strokeOpacity, bbox, vp, c.resolveProp(n, override, "color"))
			if strokePaint.hasColor || strokePaint.hasGrad {
				strokeStyle = StrokeStyle{
					Width:      sw,
					MiterLimit: 4,
					Cap:        parseLineCap(c.resolveProp(n, override, "stroke-linecap")),
					Join:       parseLineJoin(c.resolveProp(n, override, "stroke-linejoin")),
				}
				if ml := c.resolveProp(n, override, "stroke-miterlimit"); ml != "" {
					if v, err := strconv.ParseFloat(strings.TrimSpace(ml), 64); err == nil && v >= 1 {
						strokeStyle.MiterLimit = float32(v)
					}
				}
				if da := c.resolveProp(n, override, "stroke-dasharray"); da != "" && !strings.EqualFold(da, "none") {
					strokeStyle.DashArray = parseLengthList(da, diag, fontPx)
				}
				if do := c.resolveProp(n, override, "stroke-dashoffset"); do != "" {
					if v, ok := parseLength(do, diag, fontPx); ok {
						strokeStyle.DashOffset = float32(v)
					}
				}
				nonScaling = strings.EqualFold(c.resolveProp(n, override, "vector-effect"), "non-scaling-stroke")
			}
		}
	}

	var expandedStrokePath paint.Path
	hasStroke := (strokePaint.hasColor || strokePaint.hasGrad) && strokeStyle.Width > 0
	useExpanded := hasStroke && NeedsStrokeExpansion(strokeStyle)
	if useExpanded && len(normalizeDashArray(strokeStyle.DashArray)) == 0 &&
		((strokeStyle.Cap == CapRound && !pathHasJoins(cmds)) || nonScaling) {
		useExpanded = false
	}
	if useExpanded {
		exp := ExpandStroke(cmds, strokeStyle)
		if len(exp) == 0 {
			hasStroke = false
		} else {
			expandedStrokePath = paint.WrapPath(exp)
		}
	}

	order := parsePaintOrder(c.resolveProp(n, override, "paint-order"))
	for _, stage := range order {
		switch stage {
		case "fill":
			if fillPaint.hasColor || fillPaint.hasGrad {
				c.ops = append(c.ops, drawOp{
					kind:     opFillPath,
					path:     compiledPath,
					fillRule: fillRule,
					paint:    fillPaint,
				})
				c.pathCount++
			}
		case "stroke":
			if !hasStroke {
				continue
			}
			if !expandedStrokePath.Empty() {
				c.ops = append(c.ops, drawOp{
					kind:     opFillPath,
					path:     expandedStrokePath,
					fillRule: paint.FillNonZero,
					paint:    strokePaint,
				})
				c.pathCount++
			} else {
				c.ops = append(c.ops, drawOp{
					kind:       opStrokePath,
					path:       compiledPath,
					strokeW:    strokeStyle.Width,
					nonScaling: nonScaling,
					paint:      strokePaint,
				})
				c.pathCount++
			}
		case "markers":
			if !c.basic {
				c.emitMarkersForShape(n, cmds, strokeStyle.Width, vp, fontPx, override)
			}
		}
	}
}

func buildShapeCommands(n *xmlNode, vp geom.RectF, fontPx float64) []paint.PathCmd {
	switch n.name {
	case "path":
		d, ok := n.attr("d")
		if !ok {
			return nil
		}
		cmds, err := ParsePath(d)
		if err != nil {
			// Best-effort partial path if anything was parsed before error? ParsePath returns nil on error.
			return cmds
		}
		return cmds
	case "rect":
		x := float32(attrLen(n, "x", vp.W, fontPx, 0))
		y := float32(attrLen(n, "y", vp.H, fontPx, 0))
		w := float32(attrLen(n, "width", vp.W, fontPx, 0))
		h := float32(attrLen(n, "height", vp.H, fontPx, 0))
		rx := float32(attrLen(n, "rx", vp.W, fontPx, -1))
		ry := float32(attrLen(n, "ry", vp.H, fontPx, -1))
		return RectPath(x, y, w, h, rx, ry)
	case "circle":
		cx := float32(attrLen(n, "cx", vp.W, fontPx, 0))
		cy := float32(attrLen(n, "cy", vp.H, fontPx, 0))
		diag := math.Hypot(vp.W, vp.H) / math.Sqrt2
		r := float32(attrLen(n, "r", diag, fontPx, 0))
		return CirclePath(cx, cy, r)
	case "ellipse":
		cx := float32(attrLen(n, "cx", vp.W, fontPx, 0))
		cy := float32(attrLen(n, "cy", vp.H, fontPx, 0))
		rx := float32(attrLen(n, "rx", vp.W, fontPx, 0))
		ry := float32(attrLen(n, "ry", vp.H, fontPx, 0))
		return EllipsePath(cx, cy, rx, ry)
	case "line":
		x1 := float32(attrLen(n, "x1", vp.W, fontPx, 0))
		y1 := float32(attrLen(n, "y1", vp.H, fontPx, 0))
		x2 := float32(attrLen(n, "x2", vp.W, fontPx, 0))
		y2 := float32(attrLen(n, "y2", vp.H, fontPx, 0))
		return LinePath(x1, y1, x2, y2)
	case "polyline":
		pts, _ := n.attr("points")
		cmds, _ := PolyPath(pts, false)
		return cmds
	case "polygon":
		pts, _ := n.attr("points")
		cmds, _ := PolyPath(pts, true)
		return cmds
	default:
		return nil
	}
}

func (c *compiler) compilePaint(val string, alpha float32, bbox, vp geom.RectF, inheritedColor string) compiledPaint {
	if alpha <= 0 {
		return compiledPaint{}
	}
	val = strings.TrimSpace(val)
	if id, fallback, ok := parseURLRef(val); ok {
		if gp := c.compileGradientRef(id, alpha, bbox, vp, inheritedColor); gp.hasGrad {
			return gp
		}
		if fallback == "" {
			return compiledPaint{}
		}
		val = fallback
	}
	col, isCur, isNone, ok := parseCSSColor(val)
	if !ok || isNone {
		return compiledPaint{}
	}
	if isCur {
		if inheritedColor != "" {
			if c2, ic2, in2, ok2 := parseCSSColor(inheritedColor); ok2 && !ic2 && !in2 {
				return compiledPaint{hasColor: true, color: c2.MulAlpha(alpha)}
			}
		}
		c.usesCurrent = true
		return compiledPaint{
			hasColor:  true,
			isCurrent: true,
			color:     paint.RGBA(0, 0, 0, alpha),
		}
	}
	return compiledPaint{
		hasColor: true,
		color:    col.MulAlpha(alpha),
	}
}

func (c *compiler) compileGradientRef(id string, alpha float32, bbox, vp geom.RectF, inheritedColor string) compiledPaint {
	node := c.xd.ids[id]
	if node == nil || (node.name != "lineargradient" && node.name != "radialgradient") {
		return compiledPaint{}
	}

	// Collect href inheritance chain root-most last so children override defaults.
	chain := []*xmlNode{node}
	cur := node
	for step := 0; step < maxGradientChain; step++ {
		href, ok := cur.href()
		if !ok || !strings.HasPrefix(href, "#") {
			break
		}
		tid := strings.TrimPrefix(href, "#")
		next := c.xd.ids[tid]
		if next == nil || slices.Contains(chain, next) || (next.name != "lineargradient" && next.name != "radialgradient") {
			break
		}
		chain = append(chain, next)
		cur = next
	}

	mergedAttr := func(key string) (string, bool) {
		for _, g := range chain {
			if v, ok := g.attr(key); ok {
				return v, true
			}
		}
		return "", false
	}

	var stopNode *xmlNode
	for _, g := range chain {
		for _, ch := range g.children {
			if ch.name == "stop" {
				stopNode = g
				break
			}
		}
		if stopNode != nil {
			break
		}
	}
	if stopNode == nil {
		return compiledPaint{}
	}

	var stops []gradStop
	var maxOff float32
	for _, ch := range stopNode.children {
		if ch.name != "stop" {
			continue
		}
		off := maxOff
		if offStr, ok := ch.attr("offset"); ok {
			if v, isPct, okO := parseNumberOrPct(offStr); okO {
				_ = isPct
				off = clampUnit(float32(v))
			}
		}
		if off < maxOff {
			off = maxOff
		}
		maxOff = off

		scStr := c.resolveProp(ch, nil, "stop-color")
		if scStr == "" {
			scStr = "black"
		}
		soStr := c.resolveProp(ch, nil, "stop-opacity")
		stopOp := alpha
		if soStr != "" {
			if v, okO := parseUnitFloat(soStr); okO {
				stopOp *= v
			}
		}
		col, isCur, isNone, okC := parseCSSColor(scStr)
		if !okC || isNone {
			col = paint.Transparent
			isCur = false
		} else if isCur {
			if inheritedColor != "" {
				if c2, ic2, in2, ok2 := parseCSSColor(inheritedColor); ok2 && !ic2 && !in2 {
					col = c2
					isCur = false
				}
			}
			if isCur {
				c.usesCurrent = true
			}
		}
		stops = append(stops, gradStop{
			offset:    off,
			color:     col.MulAlpha(stopOp),
			opacity:   stopOp,
			isCurrent: isCur,
		})
	}
	if len(stops) == 0 {
		return compiledPaint{}
	}

	userSpace := false
	if gu, ok := mergedAttr("gradientunits"); ok && strings.EqualFold(strings.TrimSpace(gu), "userspaceonuse") {
		userSpace = true
	}

	spread := paint.SpreadPad
	if sm, ok := mergedAttr("spreadmethod"); ok {
		switch strings.ToLower(strings.TrimSpace(sm)) {
		case "repeat":
			spread = paint.SpreadRepeat
		case "reflect":
			spread = paint.SpreadReflect
		}
	}

	interp := paint.InterpSRGB
	if ci, ok := mergedAttr("color-interpolation"); ok && strings.EqualFold(strings.TrimSpace(ci), "linearrgb") {
		interp = paint.InterpLinearRGB
	}

	gradTransform := paint.Identity2D()
	if gt, ok := mergedAttr("gradienttransform"); ok {
		if m, err := ParseTransform(gt); err == nil {
			gradTransform = m
		}
	}

	// Build Brush.Transform composing objectBoundingBox mapping (when applicable) with gradientTransform.
	brushMat := gradTransform
	if !userSpace {
		if bbox.W <= 0 && bbox.H <= 0 {
			return compiledPaint{}
		}
		bw := float32(bbox.W)
		bh := float32(bbox.H)
		if bw <= 0 {
			bw = 1
		}
		if bh <= 0 {
			bh = 1
		}
		bboxMat := paint.MulMat2D(
			paint.Translate2D(float32(bbox.X), float32(bbox.Y)),
			paint.Scale2D(bw, bh),
		)
		brushMat = paint.MulMat2D(bboxMat, gradTransform)
	}

	hasCurStop := false
	staticStops := make([]paint.GradientStop, len(stops))
	for i, s := range stops {
		if s.isCurrent {
			hasCurStop = true
		}
		staticStops[i] = paint.GradientStop{Offset: s.offset, Color: s.color}
	}

	cp := compiledPaint{
		hasGrad:        true,
		spread:         spread,
		interp:         interp,
		userSpace:      userSpace,
		gradMat:        brushMat,
		stops:          stops,
		staticStops:    staticStops,
		hasCurrentStop: hasCurStop,
	}

	refW, refH := 1.0, 1.0
	if userSpace {
		refW, refH = max(vp.W, 1), max(vp.H, 1)
	}
	coord := func(key string, ref, defFrac, defUnit float64) float32 {
		s, ok := mergedAttr(key)
		if !ok {
			if userSpace {
				return float32(defFrac * ref)
			}
			return float32(defUnit)
		}
		v, isPct, okV := parseNumberOrPct(s)
		if !okV {
			if userSpace {
				return float32(defFrac * ref)
			}
			return float32(defUnit)
		}
		if userSpace && isPct {
			return float32(v * ref)
		}
		return float32(v)
	}

	if node.name == "lineargradient" {
		cp.gradKind = paint.BrushLinear
		cp.p0 = paint.PtF{X: coord("x1", refW, 0, 0), Y: coord("y1", refH, 0, 0)}
		cp.p1 = paint.PtF{X: coord("x2", refW, 1, 1), Y: coord("y2", refH, 0, 0)}
	} else {
		diagRef := math.Hypot(refW, refH) / math.Sqrt2
		cp.gradKind = paint.BrushRadial
		cp.center = paint.PtF{X: coord("cx", refW, 0.5, 0.5), Y: coord("cy", refH, 0.5, 0.5)}
		cp.radius = coord("r", diagRef, 0.5, 0.5)
		cp.innerR = 0
		if fr, ok := mergedAttr("fr"); ok {
			if v, isPct, okV := parseNumberOrPct(fr); okV {
				if userSpace && isPct {
					v *= diagRef
				}
				cp.innerR = float32(max(v, 0))
			}
		}
	}
	return cp
}

func (c *compiler) emitClipPath(cp *xmlNode, vp geom.RectF, fontPx float64) bool {
	if cpu, ok := cp.attr("clippathunits"); ok && strings.EqualFold(strings.TrimSpace(cpu), "objectboundingbox") {
		c.rep.add("clip-path-objectBoundingBox")
	}
	var children []*xmlNode
	for _, ch := range cp.children {
		if ch.name != "#text" {
			children = append(children, ch)
		}
	}
	if len(children) == 0 {
		return false
	}

	// Exact rounded-rect or circle clip fast path when single child is an axis-aligned rect/circle.
	if len(children) == 1 {
		ch := children[0]
		mat := paint.Identity2D()
		if tf, ok := ch.attr("transform"); ok {
			if m, err := ParseTransform(tf); err == nil {
				mat = m
			}
		}
		if paint.IsAxisAlignedMat2D(mat) {
			switch ch.name {
			case "rect":
				x := attrLen(ch, "x", vp.W, fontPx, 0)
				y := attrLen(ch, "y", vp.H, fontPx, 0)
				w := attrLen(ch, "width", vp.W, fontPx, 0)
				h := attrLen(ch, "height", vp.H, fontPx, 0)
				rx := float32(attrLen(ch, "rx", vp.W, fontPx, -1))
				ry := float32(attrLen(ch, "ry", vp.H, fontPx, -1))
				if rx < 0 {
					rx = max(ry, 0)
				}
				if ry < 0 {
					ry = max(rx, 0)
				}
				r := min(rx, ry)
				tr := paint.TransformRectF(mat, geom.RectF{X: x, Y: y, W: w, H: h})
				if r > 0 {
					sr := r * min(mat[0], mat[3])
					c.ops = append(c.ops, drawOp{kind: opPushClipRounded, rect: tr, radii: paint.Radii(sr)})
				} else {
					c.ops = append(c.ops, drawOp{kind: opPushClipRect, rect: tr})
				}
				return true
			case "circle":
				cx := attrLen(ch, "cx", vp.W, fontPx, 0)
				cy := attrLen(ch, "cy", vp.H, fontPx, 0)
				r := attrLen(ch, "r", math.Hypot(vp.W, vp.H)/math.Sqrt2, fontPx, 0)
				if r > 0 && math.Abs(float64(mat[0]-mat[3])) < 1e-4 {
					tr := paint.TransformRectF(mat, geom.RectF{X: cx - r, Y: cy - r, W: 2 * r, H: 2 * r})
					c.ops = append(c.ops, drawOp{kind: opPushClipRounded, rect: tr, radii: paint.Radii(float32(tr.W * 0.5))})
					return true
				}
			}
		}
	}

	// Fallback for arbitrary <clipPath> shapes: tight bounding-box clip + unsupported report.
	var union geom.RectF
	hasBounds := false
	for _, ch := range children {
		cmds := buildShapeCommands(ch, vp, fontPx)
		if len(cmds) == 0 {
			continue
		}
		bb := paint.PathBounds(cmds)
		if tf, ok := ch.attr("transform"); ok {
			if m, err := ParseTransform(tf); err == nil {
				bb = paint.TransformRectF(m, bb)
			}
		}
		if !hasBounds {
			union = bb
			hasBounds = true
		} else {
			x0 := min(union.X, bb.X)
			y0 := min(union.Y, bb.Y)
			x1 := max(union.X+union.W, bb.X+bb.W)
			y1 := max(union.Y+union.H, bb.Y+bb.H)
			union = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		}
	}
	if !hasBounds {
		return false
	}
	c.rep.add("clip-path-shape")
	c.ops = append(c.ops, drawOp{kind: opPushClipRect, rect: union})
	return true
}

func (c *compiler) emitMarkersForShape(n *xmlNode, cmds []paint.PathCmd, strokeW float32, vp geom.RectF, fontPx float64, override map[string]string) {
	ms := c.resolveProp(n, override, "marker-start")
	mm := c.resolveProp(n, override, "marker-mid")
	me := c.resolveProp(n, override, "marker-end")
	if (ms == "" || ms == "none") && (mm == "" || mm == "none") && (me == "" || me == "none") {
		return
	}
	verts := extractMarkerVertices(cmds)
	if len(verts) == 0 {
		return
	}
	for i, v := range verts {
		var ref string
		isStart := i == 0
		isEnd := i == len(verts)-1
		if isStart && ms != "" && ms != "none" {
			ref = ms
		} else if isEnd && me != "" && me != "none" {
			ref = me
		} else if !isStart && !isEnd && mm != "" && mm != "none" {
			ref = mm
		}
		if ref == "" {
			continue
		}
		id, _, ok := parseURLRef(ref)
		if !ok {
			continue
		}
		mk := c.xd.ids[id]
		if mk == nil || mk.name != "marker" {
			continue
		}
		c.emitSingleMarker(mk, v, isStart, strokeW, fontPx, override)
	}
}

type markerVertex struct {
	x, y  float64
	angle float64 // bisector/tangent angle in radians
}

func extractMarkerVertices(cmds []paint.PathCmd) []markerVertex {
	var pts []vec2
	var cur vec2
	for _, cm := range cmds {
		switch cm.Op {
		case paint.PathMove:
			cur = vec2{float64(cm.X0), float64(cm.Y0)}
			pts = append(pts, cur)
		case paint.PathLine:
			cur = vec2{float64(cm.X0), float64(cm.Y0)}
			pts = append(pts, cur)
		case paint.PathQuad:
			cur = vec2{float64(cm.X1), float64(cm.Y1)}
			pts = append(pts, cur)
		case paint.PathCubic:
			cur = vec2{float64(cm.X2), float64(cm.Y2)}
			pts = append(pts, cur)
		case paint.PathClose:
			if len(pts) > 1 {
				pts = append(pts, pts[0])
			}
		}
	}
	if len(pts) < 2 {
		return nil
	}
	out := make([]markerVertex, len(pts))
	for i, p := range pts {
		var inDir, outDir vec2
		hasIn, hasOut := false, false
		if i > 0 {
			d := p.sub(pts[i-1])
			if l := d.len(); l > 1e-6 {
				inDir = d.mul(1 / l)
				hasIn = true
			}
		}
		if i+1 < len(pts) {
			d := pts[i+1].sub(p)
			if l := d.len(); l > 1e-6 {
				outDir = d.mul(1 / l)
				hasOut = true
			}
		}
		var dir vec2
		switch {
		case hasIn && hasOut:
			sum := inDir.add(outDir)
			if sum.len() > 1e-6 {
				dir = sum
			} else {
				dir = outDir
			}
		case hasOut:
			dir = outDir
		case hasIn:
			dir = inDir
		}
		out[i] = markerVertex{x: p.x, y: p.y, angle: math.Atan2(dir.y, dir.x)}
	}
	return out
}

func (c *compiler) emitSingleMarker(mk *xmlNode, v markerVertex, isStart bool, strokeW float32, fontPx float64, override map[string]string) {
	mw := attrLen(mk, "markerwidth", 3, fontPx, 3)
	mh := attrLen(mk, "markerheight", 3, fontPx, 3)
	if mw <= 0 || mh <= 0 {
		return
	}
	vb := geom.RectF{X: 0, Y: 0, W: mw, H: mh}
	if vbStr, ok := mk.attr("viewbox"); ok {
		if pvb, valid := parseViewBoxAttr(vbStr); valid {
			vb = pvb
		}
	}
	refX := attrLen(mk, "refx", vb.W, fontPx, 0)
	refY := attrLen(mk, "refy", vb.H, fontPx, 0)

	unitScale := float32(1)
	if mu, ok := mk.attr("markerunits"); !ok || !strings.EqualFold(strings.TrimSpace(mu), "userspaceonuse") {
		if strokeW > 0 {
			unitScale = strokeW
		}
	}

	var angleRad float32
	if orStr, ok := mk.attr("orient"); ok {
		switch strings.ToLower(strings.TrimSpace(orStr)) {
		case "auto":
			angleRad = float32(v.angle)
		case "auto-start-reverse":
			angleRad = float32(v.angle)
			if isStart {
				angleRad += float32(math.Pi)
			}
		default:
			if deg, okA := parseAngleDeg(strings.TrimSpace(orStr)); okA {
				angleRad = float32(deg * math.Pi / 180.0)
			}
		}
	}

	align, mos := AlignXMidYMid, AspectMeet
	if parStr, okP := mk.attr("preserveaspectratio"); okP {
		if a, m, valid := ParsePreserveAspectRatio(parStr); valid {
			align, mos = a, m
		}
	}
	vbMat := ViewBoxTransform(vb, geom.RectF{W: mw, H: mh}, align, mos)
	rx, ry := paint.ApplyMat2D(vbMat, float32(refX), float32(refY))

	// Total marker matrix: Translate(v.x, v.y) * Rotate(angle) * Scale(unitScale) * Translate(-rx, -ry) * vbMat
	m := paint.Translate2D(float32(v.x), float32(v.y))
	if angleRad != 0 {
		m = paint.MulMat2D(m, paint.Rotate2D(angleRad))
	}
	if unitScale != 1 {
		m = paint.MulMat2D(m, paint.Scale2D(unitScale, unitScale))
	}
	m = paint.MulMat2D(m, paint.Translate2D(-rx, -ry))
	m = paint.MulMat2D(m, vbMat)

	c.ops = append(c.ops, drawOp{kind: opPushTransform, mat: m})
	for _, ch := range mk.children {
		c.compileNode(ch, vb, fontPx, override)
	}
	c.ops = append(c.ops, drawOp{kind: opPopTransform})
}

func (c *compiler) compileText(n *xmlNode, vp geom.RectF, fontPx float64, override map[string]string) {
	baseX := float32(attrLen(n, "x", vp.W, fontPx, 0) + attrLen(n, "dx", vp.W, fontPx, 0))
	baseY := float32(attrLen(n, "y", vp.H, fontPx, 0) + attrLen(n, "dy", vp.H, fontPx, 0))

	var emitRun func(node *xmlNode, x, y float32, anc textAnchor)
	curX, curY := baseX, baseY

	emitRun = func(node *xmlNode, rx, ry float32, anc textAnchor) {
		for _, ch := range node.children {
			if ch.name == "#text" {
				txt := strings.Join(strings.Fields(ch.text), " ")
				if txt == "" {
					continue
				}
				fillVal := c.resolveProp(node, override, "fill")
				if fillVal == "" {
					fillVal = "black"
				}
				fillOp := float32(1)
				if fo := c.resolveProp(node, override, "fill-opacity"); fo != "" {
					if v, ok := parseUnitFloat(fo); ok {
						fillOp = v
					}
				}
				p := c.compilePaint(fillVal, fillOp, geom.RectF{X: float64(rx), Y: float64(ry), W: fontPx, H: fontPx}, vp, c.resolveProp(node, override, "color"))
				if !p.hasColor && !p.hasGrad {
					continue
				}
				st := TextStyle{
					Family: c.resolveProp(node, override, "font-family"),
					Size:   float32(fontPx),
				}
				if fs := c.resolveProp(node, override, "font-size"); fs != "" {
					if v, ok := parseLength(fs, fontPx, fontPx); ok && v > 0 {
						st.Size = float32(v)
					}
				}
				switch strings.ToLower(strings.TrimSpace(c.resolveProp(node, override, "font-weight"))) {
				case "bold", "700", "800", "900":
					st.Weight = 700
				case "medium", "500":
					st.Weight = 500
				case "semibold", "600":
					st.Weight = 600
				}
				if strings.EqualFold(c.resolveProp(node, override, "font-style"), "italic") {
					st.Italic = true
				}
				if ls := c.resolveProp(node, override, "letter-spacing"); ls != "" {
					if v, ok := parseLength(ls, float64(st.Size), float64(st.Size)); ok {
						st.LetterSpacing = float32(v)
					}
				}
				c.ops = append(c.ops, drawOp{
					kind:       opText,
					textStr:    txt,
					textPos:    paint.PtF{X: rx, Y: ry},
					textStyle:  st,
					textAnchor: anc,
					paint:      p,
				})
				c.textCount++
				rx += float32(len(txt)) * st.Size * 0.52
				curX, curY = rx, ry
				continue
			}
			if ch.name == "tspan" {
				tx := curX
				ty := curY
				if _, ok := ch.attr("x"); ok {
					tx = float32(attrLen(ch, "x", vp.W, fontPx, 0))
				}
				if _, ok := ch.attr("y"); ok {
					ty = float32(attrLen(ch, "y", vp.H, fontPx, 0))
				}
				tx += float32(attrLen(ch, "dx", vp.W, fontPx, 0))
				ty += float32(attrLen(ch, "dy", vp.H, fontPx, 0))
				subAnc := anc
				if ta := c.resolveProp(ch, override, "text-anchor"); ta != "" {
					subAnc = parseTextAnchor(ta)
				}
				emitRun(ch, tx, ty, subAnc)
			}
		}
	}

	anc := parseTextAnchor(c.resolveProp(n, override, "text-anchor"))
	emitRun(n, curX, curY, anc)
}

func attrLen(n *xmlNode, key string, refPx, fontPx, def float64) float64 {
	if n == nil {
		return def
	}
	v, ok := n.attr(key)
	if !ok {
		return def
	}
	res, okL := parseLength(v, refPx, fontPx)
	if !okL {
		return def
	}
	return res
}

func parseURLRef(val string) (string, string, bool) {
	val = strings.TrimSpace(val)
	if len(val) < 6 {
		return "", "", false
	}
	lower := strings.ToLower(val)
	if !strings.HasPrefix(lower, "url(") {
		return "", "", false
	}
	closeParen := strings.IndexByte(val, ')')
	if closeParen < 0 {
		return "", "", false
	}
	inner := strings.TrimSpace(val[4:closeParen])
	inner = strings.Trim(inner, `"'`)
	if !strings.HasPrefix(inner, "#") || len(inner) < 2 {
		return "", "", false
	}
	fallback := strings.TrimSpace(val[closeParen+1:])
	return inner[1:], fallback, true
}

func parseUnitFloat(s string) (float32, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) {
		return 0, false
	}
	return clampUnit(float32(v)), true
}

func parseLineCap(s string) LineCap {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "round":
		return CapRound
	case "square":
		return CapSquare
	default:
		return CapButt
	}
}

func parseLineJoin(s string) LineJoin {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "round":
		return JoinRound
	case "bevel":
		return JoinBevel
	default:
		return JoinMiter
	}
}

func parseTextAnchor(s string) textAnchor {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "middle":
		return anchorMiddle
	case "end":
		return anchorEnd
	default:
		return anchorStart
	}
}

func pathHasJoins(cmds []paint.PathCmd) bool {
	segsInSubpath := 0
	for _, c := range cmds {
		switch c.Op {
		case paint.PathMove:
			segsInSubpath = 0
		case paint.PathLine, paint.PathQuad, paint.PathCubic:
			segsInSubpath++
			if segsInSubpath > 1 {
				return true
			}
		case paint.PathClose:
			if segsInSubpath > 0 {
				return true
			}
		}
	}
	return false
}

func parsePaintOrder(s string) [3]string {
	def := [3]string{"fill", "stroke", "markers"}
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	if len(fields) == 0 || (len(fields) == 1 && fields[0] == "normal") {
		return def
	}
	var out [3]string
	n := 0
	var seen [3]bool
	for _, f := range fields {
		switch f {
		case "fill":
			if !seen[0] {
				seen[0] = true
				out[n] = "fill"
				n++
			}
		case "stroke":
			if !seen[1] {
				seen[1] = true
				out[n] = "stroke"
				n++
			}
		case "markers":
			if !seen[2] {
				seen[2] = true
				out[n] = "markers"
				n++
			}
		}
	}
	for i, k := range def {
		if !seen[i] && n < 3 {
			out[n] = k
			n++
		}
	}
	return out
}
