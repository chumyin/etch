package svg

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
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

