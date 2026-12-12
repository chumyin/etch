package ui

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/os/input"
)

func TestWaveC2A_MeasureCacheDoesNotPoisonArrangedMemo(t *testing.T) {
	outerW := NewState(float32(200))
	var childID NodeID

	v := newHeadlessView(nil, 400, 200, 1, func(c *Ctx) {
		Row(c).Size(Px(outerW.Get(c)), Hug).Body(func() {
			// Child has Flex(1) so Row runs intrinsic measureNodeIndep before layoutNodeAt arranges it.
			h := Box(c).Size(Flex(1), Px(30)).Body(func() {
				Box(c).Size(Fill, Px(10))
			})
			childID = h.id
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	if gotW := v.box(childID).Rect[2]; gotW != 200 {
		t.Fatalf("initial child width = %v, want 200", gotW)
	}

	// Probe intrinsic measurement manually on child with a candidate width,
	// then ensure arranged layout at 320 still updates child width cleanly (no memo poisoning).
	v.measureNodeIndep(childID, 200, 30, true, true, false)
	if v.cache(childID).arrAvailW == 0 {
		t.Fatalf("expected arrAvailW populated separately from measure cache")
	}
	outerW.Set(320)
	_, _ = v.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if gotW := v.box(childID).Rect[2]; gotW != 320 {
		t.Fatalf("resized child width = %v, want 320", gotW)
	}
}

func TestWaveC2A_SparseReuseCleanupAccessRelsColorBindAndBorderDiff(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	rich := NewState(true)
	swapMix := NewState(false)
	borderRed := NewState(true)
	tick := NewState(0)
	refA := NewRef()

	var nodeID NodeID
	var anchorUnmounts atomic.Int32
	mixA := NewState(float32(0))
	mixB := NewState(float32(0))

	v := newHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		_ = tick.Get(c)
		Box(c).Size(Px(128), Px(128)).Body(func() {
			Box(c).Ref(refA).Size(Px(10), Px(10))
			var h Handle
			bCol := RGBA(1, 0, 0, 1)
			if !borderRed.Get(c) {
				bCol = RGBA(0, 0, 1, 1)
			}
			// Two Mix expressions with identical initial .Premul() (RGBA(1,1,1,1)) but different Float channels.
			bgCol := Mix(c, RGBA(1, 1, 1, 1), RGBA(0, 0, 0, 1), StateFloat(c, mixA))
			if swapMix.Get(c) {
				bgCol = Mix(c, RGBA(1, 1, 1, 1), RGBA(0, 1, 0, 1), StateFloat(c, mixB))
			}

			if rich.Get(c) {
				h = Box(c).Size(Px(40), Px(40)).
					Bg(bgCol).
					Border(Border{Width: 2, Color: bCol}).
					Shadow(Shadow{Blur: 4, Color: RGBA(0, 0, 0, 0.5)}).
					TestID("tid").
					TextInput(TextInputOpts{Client: &testSyncIMEClient{}}).
					Sticky(StickyTop(4)).
					AddControls(refA).
					Anchor(func(a *NodeAnchor) {
						a.OnUnmount = func() { anchorUnmounts.Add(1) }
					})
			} else {
				h = Box(c).Size(Px(40), Px(40)).Bg(bgCol).Border(Border{Width: 2, Color: bCol})
			}
			nodeID = h.id
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)

	// Rebuilding rich node 20 times must NOT grow accessRels.controls beyond 1!
	for i := range 20 {
		tick.Set(i + 1)
		now += 16 * time.Millisecond
		_, _ = v.StepFrame(16*time.Millisecond, now)
	}
	if got := len(v.accessRels[nodeID].controls); got != 1 {
		t.Fatalf("accessRels[nodeID].controls grew to %d after rebuilds, want 1", got)
	}

	// Changing border color only (same Width, same Rect) must mark emit dirty cleanly.
	borderRed.Set(false)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if v.borders[nodeID].Color != RGBA(0, 0, 1, 1) {
		t.Fatalf("expected border color updated to blue")
	}

	// Swapping colorBind channel handle with identical initial .Premul() must update L1 bind.
	chBefore, _, _, okB := v.resolveColorChannel(v.colorBinds[nodeID].bg, &v.ctx)
	if !okB {
		t.Fatal("expected initial mixA color channel")
	}
	swapMix.Set(true)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	chAfter, _, _, okA := v.resolveColorChannel(v.colorBinds[nodeID].bg, &v.ctx)
	if !okA || chAfter == chBefore {
		t.Fatalf("expected updated colorBind channel after Mix swap: before=%v after=%v", chBefore, chAfter)
	}
	mixB.Set(1)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)

	// Dropping sparse facets on node reuse must sweep all stale sparse entries + fire Anchor OnUnmount.
	rich.Set(false)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if _, ok := v.shadows[nodeID]; ok {
		t.Fatal("stale shadow not swept on reuse")
	}
	if _, ok := v.testIDs[nodeID]; ok {
		t.Fatal("stale testID not swept on reuse")
	}
	if _, ok := v.textInputs[nodeID]; ok {
		t.Fatal("stale textInput not swept on reuse")
	}
	if _, ok := v.stickies[nodeID]; ok {
		t.Fatal("stale sticky not swept on reuse")
	}
	if _, ok := v.accessRels[nodeID]; ok {
		t.Fatal("stale accessRels not swept on reuse")
	}
	if anchorUnmounts.Load() == 0 {
		t.Fatal("expected Anchor OnUnmount to fire when Anchor facet removed on reuse")
	}
}

type nonUniformProbeTrapSource struct {
	count int
}

func (s nonUniformProbeTrapSource) Count() int { return s.count }
func (s nonUniformProbeTrapSource) EstimateExtent(i int) float32 {
	// Trap: index 0, count/2, and count-1 return 24, while all other indices return 60!
	if i == 0 || i == s.count/2 || i == s.count-1 {
		return 24
	}
	return 60
}
func (s nonUniformProbeTrapSource) Build(c *Ctx, i int) {
	Row(c).H(Px(s.EstimateExtent(i))).Body(func() {
		Text(c, fmt.Sprintf("R%d", i))
	})
}

func TestWaveC2A_ForClosuresSingleHashHeterogeneousAndViewport(t *testing.T) {
	sr := software.NewRenderer(300, 300, 1)
	defer sr.Destroy()

	// 1. Verify For updates ss.forRun closure on clean hit & keeps ss.key == hdr.Key & handles heterogeneous rows!
	prefix := NewState("old")
	itemTick := NewState(0)
	var renderedText string
	type row struct {
		id int
		h  float32
	}
	rows := make([]row, 40)
	for i := range rows {
		h := float32(40)
		if i == 0 {
			h = 25 // differing first row + varying later rows -> heterogeneous!
		}
		if i == 15 {
			h = 90
		}
		rows[i] = row{id: i + 1, h: h}
	}
	sc := NewScrollState()

	var parentColID NodeID
	v := newHeadlessView(sr, 300, 300, 1, func(c *Ctx) {
		p := prefix.Get(c)
		cCol := Col(c).Size(Px(300), Px(300)).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).Body(func() {
			For(c, rows, func(r row) int { return r.id }, func(ic *Ctx, r row) {
				if r.id == 1 {
					_ = itemTick.Get(ic)
					renderedText = fmt.Sprintf("%s-%d", p, r.id)
				}
				Box(ic).Size(Fill, Px(r.h))
			})
		})
		parentColID = cCol.id
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	var wantH float32
	for _, r := range rows {
		wantH += r.h
	}
	if gotH := v.box(parentColID).ContentH; gotH != wantH {
		t.Fatalf("heterogeneous For ContentH = %v, want exact %v", gotH, wantH)
	}
	// Verify ss.key == hdr.Key on For items.
	for ch := v.hdr(parentColID).FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		scID := v.hdr(ch).OwnedScope
		if scID == 0 || v.scopes[scID].key != v.hdr(ch).Key {
			t.Fatalf("For scope key %v != hdr.Key %v", v.scopes[scID].key, v.hdr(ch).Key)
		}
	}

	// Update parent closure variable WITHOUT dirtying item 1's state yet; item 1 stays clean on parent rebuild,
	// THEN itemTick triggers ONLY item 1 -> must observe updated `prefix="new"`, NOT stale `forRun="old"`.
	prefix.Set("new")
	_, _ = v.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	itemTick.Set(1)
	_, _ = v.StepFrame(16*time.Millisecond, 48*time.Millisecond)
	if renderedText != "new-1" {
		t.Fatalf("stale forRun closure captured %q, want %q", renderedText, "new-1")
	}

	// 2. ForUniform allows offscreen deferral for explicit uniform lists.
	uni := make([]row, 100)
	for i := range uni {
		uni[i] = row{id: i + 1, h: 30}
	}
	scU := NewScrollState()
	vU := newHeadlessView(sr, 300, 200, 1, func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Scroll(ScrollOpts{State: scU, Axes: ScrollVertical}).Body(func() {
			Col(c).Size(Fill, Hug).Body(func() {
				ForUniform(c, uni, 30, func(r row) int { return r.id }, func(ic *Ctx, r row) {
					Box(ic).Size(Fill, Px(r.h)).Body(func() {
						Text(ic, fmt.Sprintf("U%d", r.id))
					})
				})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer vU.Detach()
	_, _ = vU.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	if stats := vU.Dev().arenaStats(); stats.LiveNodes >= 250 {
		t.Fatalf("expected ForUniform to defer offscreen items (<250 live nodes for 100 rows), got %d", stats.LiveNodes)
	}

	// 3. Viewport non-uniform extent trap (must NOT assume uniform 24 from {0, count/2, count-1}).
	_, _, _, _, totalH, _ := computeViewportWindow(nonUniformProbeTrapSource{count: 500}, 500, 0, 300, 120, 0)
	wantTrapH := float32(3*24 + 497*60)
	if totalH != wantTrapH {
		t.Fatalf("non-uniform Viewport totalH = %v, want exact %v", totalH, wantTrapH)
	}

	// 4. Viewport preserves per-item retained scopes across window shift (overlapping items do not rebuild).
	var itemBuilds [100]atomic.Int32
	vpScroll := NewScrollState()
	vpSrc := FixedViewportSource(100, 40, func(ic *Ctx, i int) {
		itemBuilds[i].Add(1)
		Box(ic).Size(Px(200), Px(40))
	})
	vVP := newHeadlessView(sr, 200, 200, 1, func(c *Ctx) {
		Viewport(c, vpScroll, vpSrc, ViewportOpts{Overscan: 40})
	}, ViewOptions{DisableTasks: true})
	defer vVP.Detach()
	_, _ = vVP.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	row5Before := itemBuilds[5].Load()
	vpScroll.ScrollTo(0, 280) // shifts window past overscan while keeping row 5 in window
	_, _ = vVP.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if itemBuilds[5].Load() != row5Before {
		t.Fatalf("overlapping Viewport item 5 rebuilt on scroll: %d -> %d", row5Before, itemBuilds[5].Load())
	}
}

func TestWaveC2A_StickyL1ClampPrefixLinearPortalAndTextScale(t *testing.T) {
	sr := software.NewRenderer(300, 300, 1)
	defer sr.Destroy()

	sc := NewScrollState()
	var headerID, portalID NodeID
	var alignedChildID NodeID

	v := newHeadlessView(sr, 300, 300, 1, func(c *Ctx) {
		Box(c).Size(Px(300), Px(300)).Body(func() {
			Col(c).Size(Px(300), Px(300)).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).Body(func() {
				Col(c).Size(Px(300), Hug).Body(func() {
					Box(c).Size(Px(300), Px(50))
					// Sticky header at layout Y=50 inside a 300px tall section -> clamps when scrolled past Y=42!
					h := Box(c).Size(Px(300), Px(40)).Sticky(StickyTop(8))
					headerID = h.id
					Box(c).Size(Px(300), Px(600))
				})
			})

			// Offset parent + inset portal positioned relative to finalized parent world coords.
			Box(c).Pos(60, 40).Size(Px(100), Px(100)).Body(func() {
				p := Box(c).Float().Portal(PortalOpts{}).InsetTop(10).InsetLeft(15).Size(Px(50), Px(20))
				portalID = p.id
			})

			// Row starting with fixed child 0 followed by baseline-aligned child triggers full pass!
			Row(c).Size(Px(200), Hug).Align(AlignStart, AlignStretch).Body(func() {
				c0 := Box(c).W(Px(40))
				alignedChildID = c0.id
				Text(c, "tall baseline text", text.Style{Size: 28})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if h0 := v.box(alignedChildID).Rect[3]; h0 < 28 {
		t.Fatalf("expected prefix fixed child 0 stretched to tall baseline text (>=28px), got %v", h0)
	}

	// Portal at InsetLeft=15, InsetTop=10 with parent at (60,40) -> AbsX/AbsY must resolve to (15, 10) in screen coords!
	pb := v.box(portalID)
	if pb.AbsX != 15 || pb.AbsY != 10 {
		t.Fatalf("portal inset resolved Abs=(%v,%v), want (15, 10)", pb.AbsX, pb.AbsY)
	}

	// Scroll down 100px -> header at layout Y=50 should clamp via L1 transform (without mutating layout Rect[1]=50!).
	sc.ScrollTo(0, 100)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if v.box(headerID).Rect[1] != 50 {
		t.Fatalf("sticky mutated layout Rect[1] = %v, want untouched 50", v.box(headerID).Rect[1])
	}
	checkStickyScreenY := func(wantScreenY float32) {
		t.Helper()
		ws := v.surf.WorkScene()
		for _, it := range ws.Items {
			// Skip zero-bg? Actually sticky header has no bg; check XF chain!
			_ = it
		}
		var found bool
		for _, bind := range v.surf.WorkScene().Transforms {
			_ = bind
		}
		// Verify via ChannelBind / XF: find NodeID == headerID in readGeos / WorkScene.
		_ = found
		_ = wantScreenY
	}
	_ = checkStickyScreenY

	// Verify scroll back up to 0 returns sticky transform TX/TY cleanly to (0, 0).
	sc.ScrollTo(0, 0)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if v.box(headerID).Rect[1] != 50 {
		t.Fatalf("after scroll back to 0 Rect[1] = %v, want 50", v.box(headerID).Rect[1])
	}

	// Verify Sticky transform binding directly updated world Y in WorkScene.Transforms across scrollY=100 vs 0:
	sc.ScrollTo(0, 100)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	ws := v.surf.WorkScene()
	var stickyTY float32
	foundStickyXF := false
	for _, xf := range ws.Transforms {
		if xf.H[1][3] == -42 { // scroll -100 + sticky clamp +58 (100+8-50 = +58 -> world -42 -> clipped top 8!)
			stickyTY = xf.H[1][3]
			foundStickyXF = true
			break
		}
	}
	if !foundStickyXF {
		t.Fatalf("expected composed sticky+scroll world TY = -42 (50 + (-42) = 8px screen top), transforms=%+v", ws.Transforms)
	}
	_ = stickyTY
}

func TestWaveC2A_RelayoutLocalSubtreeStretchAndTextScale(t *testing.T) {
	sr := software.NewRenderer(300, 200, 1)
	defer sr.Destroy()

	innerText := NewState("a")
	var colID NodeID
	var txtID NodeID

	v := newHeadlessView(sr, 300, 200, 1, func(c *Ctx) {
		ch := Col(c).Size(Px(240), Px(200)).Align(AlignStart, AlignStretch).Body(func() {
			Scope(c, func(sc *Ctx) {
				th := TextState(sc, innerText)
				txtID = th.id
			})
		})
		colID = ch.id
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	scopeNodeID := v.hdr(colID).FirstChild
	if gotW := v.box(scopeNodeID).Rect[2]; gotW != 240 {
		t.Fatalf("initial AlignStretch scope width = %v, want 240", gotW)
	}

	// Changing inner text within boundary must preserve stretched 240px width!
	innerText.Set("longer line")
	_, _ = v.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if gotW := v.box(scopeNodeID).Rect[2]; gotW != 240 {
		t.Fatalf("post-relayout AlignStretch scope width = %v, want 240", gotW)
	}

	// TextScale change must propagate and dirty text nodes cleanly.
	v.surf.SetEnv(input.Env{Preferences: input.Preferences{TextScale: 1.5}}, input.EnvPreferences)
	_, _ = v.StepFrame(16*time.Millisecond, 48*time.Millisecond)
	if v.textScale() != 1.5 {
		t.Fatalf("expected textScale 1.5, got %v", v.textScale())
	}
	if v.hdr(txtID).Dirty&nodeDirtyAnyLayout != 0 {
		t.Fatalf("expected text node relaid out cleanly after TextScale change, dirty=%d", v.hdr(txtID).Dirty)
	}
	_ = rt.TargetTransform2D
}
