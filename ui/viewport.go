package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/rt"
)

// ViewportSource supplies item counts, estimated extents, and lazy builders for pull-based ui.Viewport.
// Only currently visible items + overscan are realized as live ui nodes (O(visible) memory).
type ViewportSource interface {
	Count() int
	EstimateExtent(index int) float32
	Build(c *Ctx, index int)
}

// UniformViewportSource is optionally implemented by uniform-height ViewportSources
// to enable O(1) window calculations without scanning all items.
type UniformViewportSource interface {
	ViewportSource
	UniformExtent() float32
}

type fixedViewportSource struct {
	count  int
	height float32
	build  func(*Ctx, int)
}

func (f fixedViewportSource) Count() int                   { return f.count }
func (f fixedViewportSource) EstimateExtent(_ int) float32 { return f.height }
func (f fixedViewportSource) UniformExtent() float32       { return f.height }
func (f fixedViewportSource) Build(c *Ctx, i int) {
	if f.build != nil {
		f.build(c, i)
	}
}

// FixedViewportSource creates an O(1)-state ViewportSource for fixed-height lists of arbitrary length (e.g. 1M rows).
func FixedViewportSource(count int, itemHeight float32, build func(*Ctx, int)) ViewportSource {
	if itemHeight <= 0 {
		itemHeight = 24
	}
	return fixedViewportSource{count: max(count, 0), height: itemHeight, build: build}
}

// ViewportOpts configures overscan padding and scroll axis on ui.Viewport.
type ViewportOpts struct {
	Overscan      float32
	UniformExtent float32
	KeyPrefix     NodeKey
}

type viewportNodeState struct {
	scroll     *ScrollState
	src        ViewportSource
	opts       ViewportOpts
	scopeID    ScopeID
	vpID       uint64
	start, end int
	prefixH    float32
	suffixH    float32
	totalH     float32
	avgH       float32
	vpW, vpH    float32
	scrollY     float32
	effOverscan float32
	triggerPx   float32
}

// Viewport mounts a pull-based virtualized scroll container backed by src and optional scroll controller.
// Scrolling inside realized overscan runs completely on L1/GPU (0 L2 rebuilds, 0 allocs/scroll);
// crossing an overscan boundary re-runs only this Viewport's inner Scope for [start, end).
func Viewport(c *Ctx, scroll *ScrollState, src ViewportSource, opts ...ViewportOpts) Handle {
	if c == nil || c.v == nil {
		return Handle{}
	}
	var o ViewportOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Overscan <= 0 {
		o.Overscan = 120
	}
	if scroll == nil {
		scroll = UseScrollState(c)
	}

	h := Col(c).Size(Fill, Fill).Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical})
	if h.id == 0 || src == nil {
		return h
	}
	v := c.v
	v.hdr(h.id).Flags |= nodeFlagViewport
	vp := v.viewports[h.id]
	if vp == nil {
		vp = &viewportNodeState{vpID: uint64(h.id)}
		setNodeSparse(v, h.id, sparseViewport, &v.viewports, vp)
	} else {
		v.hdr(h.id).SparseMask |= sparseViewport
	}
	vp.scroll, vp.src, vp.opts = scroll, src, o

	// Determine realized range from current scroll offset & laid-out viewport height.
	// Only fall back to window dimensions before layout has measured this container.
	box := v.box(h.id)
	vpH := box.Rect[3]
	if vpH <= 0 {
		vpH = float32(v.surf.DIPViewport().H)
		if vpH <= 0 {
			vpH = 600
		}
	}
	vpW := box.Rect[2]
	if vpW <= 0 {
		vpW = float32(v.surf.DIPViewport().W)
		if vpW <= 0 {
			vpW = 800
		}
	}
	vp.vpW, vp.vpH = vpW, vpH
	vp.effOverscan, vp.triggerPx, _ = viewportPrefetchPolicy(o.Overscan, vpH)
	_, vp.scrollY = v.scrollOffsetForLayout(h.id)

	h.Body(func() {
		ScopeWhen(c, true, func(sc *Ctx) {
			vp.scopeID = sc.curScope
			vp.start, vp.end, vp.prefixH, vp.suffixH, vp.totalH, vp.avgH = computeViewportWindow(vp.src, vp.src.Count(), vp.scrollY, vp.vpH, vp.effOverscan, vp.opts.UniformExtent)
			Col(sc).Size(Fill, Hug).Body(func() {
				if vp.prefixH > 0 {
					Box(sc).H(Px(vp.prefixH))
				}
				for i := vp.start; i < vp.end; i++ {
					idx := i
					itemKey := vp.opts.KeyPrefix ^ NodeKey(uint64(idx+1))
					scopeWithNodeKey(sc, itemKey, false, func(ic *Ctx) {
						vp.src.Build(ic, idx)
					})
				}
				if vp.suffixH > 0 {
					Box(sc).H(Px(vp.suffixH))
				}
			})
		})
	})

	// Expose total content height directly onto ScrollState bounds when laid-out dimensions are known.
	if b := v.box(h.id); b.Rect[2] > 0 && b.Rect[3] > 0 {
		if sn := v.scrolls[h.id]; sn != nil && sn.state != nil {
			updateScrollBounds(v, h.id, max(b.ContentW, b.Rect[2]), max(vp.totalH, b.Rect[3]), b.Rect[2], b.Rect[3])
		}
	}
	return h
}

func computeViewportWindow(src ViewportSource, count int, scrollY, vpH, overscan, uniformExtent float32) (start, end int, prefixH, suffixH, totalH, avgH float32) {
	if count <= 0 || src == nil {
		return 0, 0, 0, 0, 0, 24
	}
	if uniformExtent <= 0 {
		if us, ok := src.(UniformViewportSource); ok {
			uniformExtent = us.UniformExtent()
		}
	}
	if uniformExtent > 0 {
		h0 := max(uniformExtent, 1)
		totalH = h0 * float32(count)
		minY := max(scrollY-overscan, 0)
		maxY := min(scrollY+vpH+overscan, totalH)
		start = min(max(int(math.Floor(float64(minY/h0))), 0), count)
		end = min(max(int(math.Ceil(float64(maxY/h0))), start), count)
		prefixH = float32(start) * h0
		usedH := float32(end-start) * h0
		suffixH = max(totalH-prefixH-usedH, 0)
		return start, end, prefixH, suffixH, totalH, h0
	}

	y := float32(0)
	minY := max(scrollY-overscan, 0)
	maxY := scrollY + vpH + overscan
	start, end = count, count
	var foundStart, foundEnd bool
	for i := range count {
		eh := max(src.EstimateExtent(i), 1)
		if !foundStart && y+eh > minY {
			start, prefixH, foundStart = i, y, true
		}
		if foundStart && !foundEnd && y >= maxY {
			end, foundEnd = i, true
		}
		y += eh
	}
	totalH = y
	avgH = totalH / float32(count)
	if !foundStart {
		start = count
	}
	if !foundEnd {
		end = count
	}
	var visH float32
	for i := start; i < end; i++ {
		visH += max(src.EstimateExtent(i), 1)
	}
	suffixH = max(totalH-prefixH-visH, 0)
	return start, end, prefixH, suffixH, totalH, avgH
}

// Async viewport prefetch policy (comfort zone isolating L2 refill lead margins
// and scroll-container synthetic ViewportID tagging from rt/ and ui/emit.go).
const (
	scrollViewportIDMask         = uint64(1) << 63
	viewportMinOverscanFloor     = float32(240)
	viewportMaxOverscanFloor     = float32(400)
	viewportOverscanVPRatio      = float32(0.5)
	viewportPrefetchTriggerRatio = float32(0.25)
)

func scrollViewportID(id NodeID) uint64 { return scrollViewportIDMask | uint64(id) }

func decodeScrollViewportID(vpID uint64) (NodeID, bool) {
	if vpID&scrollViewportIDMask == 0 {
		return 0, false
	}
	return NodeID(vpID &^ scrollViewportIDMask), true
}

func viewportPrefetchPolicy(reqOverscan, vpH float32) (effOverscan, triggerPx, guardOverscan float32) {
	minOv := min(max(vpH*viewportOverscanVPRatio, viewportMinOverscanFloor), viewportMaxOverscanFloor)
	effOverscan = max(reqOverscan, minOv)
	triggerPx = effOverscan * viewportPrefetchTriggerRatio
	guardOverscan = effOverscan - triggerPx
	return effOverscan, triggerPx, guardOverscan
}

func scrollPrefetchTrigger(overscan float32) float32 {
	return overscan * viewportPrefetchTriggerRatio
}

func (v *View) onViewportNeed(need rt.ViewportNeed) {
	if v == nil || need.ViewportID == 0 {
		return
	}
	if sid, ok := decodeScrollViewportID(need.ViewportID); ok {
		if v.nodeAlive(sid) {
			sn := v.scrolls[sid]
			if sn != nil {
				sn.vpScrollX, sn.vpScrollY, sn.hasVPScroll = need.OffsetX, need.OffsetY, true
			}
			if sn != nil && sn.hasDeferred {
				v.markNodeDirty(sid, nodeDirtyLayout)
			} else {
				v.nonLeafEmitDirty = true
			}
		}
		v.markLayoutDirty()
		return
	}
	if v.viewports == nil {
		return
	}
	vid := NodeID(need.ViewportID)
	vp := v.viewports[vid]
	if vp == nil || vp.src == nil {
		return
	}
	if sn := v.scrolls[vid]; sn != nil {
		sn.vpScrollX, sn.vpScrollY, sn.hasVPScroll = need.OffsetX, need.OffsetY, true
	}
	count := vp.src.Count()
	vp.scrollY = need.OffsetY
	if need.ViewportH > 0 {
		vp.vpH = need.ViewportH
	}
	if need.ViewportW > 0 {
		vp.vpW = need.ViewportW
	}
	effOv, trigPx, guardOv := viewportPrefetchPolicy(vp.opts.Overscan, vp.vpH)
	vp.effOverscan, vp.triggerPx = effOv, trigPx
	start, end, _, _, _, _ := computeViewportWindow(vp.src, count, need.OffsetY, vp.vpH, guardOv, vp.opts.UniformExtent)
	if start >= vp.start && end <= vp.end {
		return
	}
	v.nonLeafEmitDirty = true
	if vp.scopeID != 0 {
		v.markScopeDirtyFlag(vp.scopeID)
		v.markBuildDirty()
	} else {
		v.markScopeDirtyFlag(1)
		v.markBuildDirty()
	}
}

var _ = geom.RectF{}
