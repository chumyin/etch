package host

import (
	"math"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/ui"
)

const (
	damageFlashTTL      = 650 * time.Millisecond
	rebuildFlashTTL     = 700 * time.Millisecond
	maxDamageFlashCap   = 24
	maxDamageRectsFrame = 16
	maxRebuildFlashCap  = 32
	maxLayoutWireRects  = 512
	maxHitsWireRects    = 512
)

type damageFlashEntry struct {
	rects      []geom.RectF
	fullDamage bool
	vpW, vpH   float64
	started    time.Time
}

type damageFlashSnap struct {
	rects      []geom.RectF
	fullDamage bool
	vpW, vpH   float64
	alpha      float32
}

func (a damageFlashSnap) equal(b damageFlashSnap) bool {
	if a.fullDamage != b.fullDamage || a.vpW != b.vpW || a.vpH != b.vpH || a.alpha != b.alpha || len(a.rects) != len(b.rects) {
		return false
	}
	for i := range a.rects {
		if a.rects[i] != b.rects[i] {
			return false
		}
	}
	return true
}

type rebuildFlashEntry struct {
	scopeID uint32
	rect    geom.RectF
	started time.Time
}

type rebuildFlashSnap struct {
	scopeID uint32
	rect    geom.RectF
	alpha   float32
}

func (a rebuildFlashSnap) equal(b rebuildFlashSnap) bool {
	return a.scopeID == b.scopeID && a.rect == b.rect && a.alpha == b.alpha
}

func debugOverlayMode(st *devtools.Store) probe.OverlayMode {
	if st == nil {
		return probe.OverlayOff
	}
	return probe.ParseOverlayMode(st.OverlayMaskSnapshot())
}

func debugModeHasDamage(m probe.OverlayMode) bool {
	return m == probe.OverlayDamage || m == probe.OverlayAll
}

func debugModeHasLayout(m probe.OverlayMode) bool {
	return m == probe.OverlayLayout || m == probe.OverlayAll
}

func debugModeHasHits(m probe.OverlayMode) bool {
	return m == probe.OverlayHits || m == probe.OverlayAll
}

func debugModeHasRebuilds(m probe.OverlayMode) bool {
	return m == probe.OverlayRebuildHotspots || m == probe.OverlayAll
}

func debugModeNeedsStoreRev(m probe.OverlayMode) bool {
	return debugModeHasLayout(m) || debugModeHasHits(m) || debugModeHasRebuilds(m)
}

func debugFlashAlpha(age, ttl time.Duration) float32 {
	if ttl <= 0 || age >= ttl {
		return 0
	}
	if age <= 0 {
		return 1
	}
	u := float32(age) / float32(ttl)
	a := 1 - u*u
	if a <= 0 {
		return 0
	}
	return float32(math.Round(float64(a)*100)) / 100
}

// RecordFrameDamage captures Process B's GPUScene dirty rectangles (or full-damage flag)
// directly inside Process A into Overlay's bounded ring buffer ONLY when the damage overlay
// mode (`damage` or `all`) is active. When off or inactive, it performs zero allocations.
func (o *Overlay) RecordFrameDamage(dirtyRects []geom.RectF, vpW, vpH float64, now time.Time) {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	st := o.store
	o.mu.Unlock()

	if !debugModeHasDamage(debugOverlayMode(st)) {
		return
	}
	if now.IsZero() {
		now = o.nowFn()
	}

	fullDamage := len(dirtyRects) == 0
	var copied []geom.RectF
	if !fullDamage {
		limit := min(len(dirtyRects), maxDamageRectsFrame)
		for i := 0; i < limit; i++ {
			r := dirtyRects[i]
			if r.W > 0 && r.H > 0 {
				if copied == nil {
					copied = make([]geom.RectF, 0, limit)
				}
				copied = append(copied, r)
			}
		}
		if len(copied) == 0 {
			return
		}
	}

	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.pruneDamageLocked(now)
	o.damageFlashes = append(o.damageFlashes, damageFlashEntry{
		rects:      copied,
		fullDamage: fullDamage,
		vpW:        vpW,
		vpH:        vpH,
		started:    now,
	})
	if len(o.damageFlashes) > maxDamageFlashCap {
		drop := len(o.damageFlashes) - maxDamageFlashCap
		copy(o.damageFlashes, o.damageFlashes[drop:])
		for i := len(o.damageFlashes) - drop; i < len(o.damageFlashes); i++ {
			o.damageFlashes[i] = damageFlashEntry{}
		}
		o.damageFlashes = o.damageFlashes[:maxDamageFlashCap]
	}
	o.dirty = true
	o.mu.Unlock()
}

// ClearDebugOverlayState resets transient damage/rebuild flash rings (e.g. on hot reload).
func (o *Overlay) ClearDebugOverlayState() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.damageFlashes = nil
	o.rebuildFlashes = nil
	o.lastSeenScopeSeq = 0
	o.mu.Unlock()
}

func (o *Overlay) pruneDamageLocked(now time.Time) {
	if len(o.damageFlashes) == 0 {
		return
	}
	n := 0
	for _, f := range o.damageFlashes {
		if now.Sub(f.started) < damageFlashTTL {
			o.damageFlashes[n] = f
			n++
		}
	}
	if n == 0 {
		o.damageFlashes = nil
		return
	}
	for i := n; i < len(o.damageFlashes); i++ {
		o.damageFlashes[i] = damageFlashEntry{}
	}
	o.damageFlashes = o.damageFlashes[:n]
}

func (o *Overlay) pruneRebuildsLocked(now time.Time) {
	if len(o.rebuildFlashes) == 0 {
		return
	}
	n := 0
	for _, f := range o.rebuildFlashes {
		if now.Sub(f.started) < rebuildFlashTTL {
			o.rebuildFlashes[n] = f
			n++
		}
	}
	if n == 0 {
		o.rebuildFlashes = nil
		return
	}
	for i := n; i < len(o.rebuildFlashes); i++ {
		o.rebuildFlashes[i] = rebuildFlashEntry{}
	}
	o.rebuildFlashes = o.rebuildFlashes[:n]
}

func (o *Overlay) syncRebuildFlashesLocked(st *devtools.Store, now time.Time) {
	if st == nil {
		return
	}
	scopes := st.RecentScopesSnapshot()
	if len(scopes) == 0 {
		return
	}
	var maxSeq uint64
	for i := range scopes {
		if scopes[i].Seq > maxSeq {
			maxSeq = scopes[i].Seq
		}
	}
	if maxSeq == 0 || maxSeq == o.lastSeenScopeSeq {
		return
	}
	if maxSeq < o.lastSeenScopeSeq {
		// Sequence counter reset (e.g. after Process B hot reload).
		o.lastSeenScopeSeq = 0
	}

	var newScopeIDs []uint32
	for i := range scopes {
		sc := scopes[i]
		if sc.Seq <= o.lastSeenScopeSeq || sc.ScopeID == 0 {
			continue
		}
		dup := false
		for _, id := range newScopeIDs {
			if id == sc.ScopeID {
				dup = true
				break
			}
		}
		if !dup {
			newScopeIDs = append(newScopeIDs, sc.ScopeID)
		}
	}
	if len(newScopeIDs) == 0 {
		o.lastSeenScopeSeq = maxSeq
		return
	}

	nodes := st.NodesSnapshot()
	if len(nodes) == 0 {
		// Wait until node bounds are available before advancing cursor.
		return
	}
	o.lastSeenScopeSeq = maxSeq

	for _, sid := range newScopeIDs {
		bounds, ok := resolveScopeUnionBounds(nodes, sid)
		if !ok {
			continue
		}
		updated := false
		for i := range o.rebuildFlashes {
			if o.rebuildFlashes[i].scopeID == sid {
				o.rebuildFlashes[i].rect = bounds
				o.rebuildFlashes[i].started = now
				updated = true
				break
			}
		}
		if !updated {
			o.rebuildFlashes = append(o.rebuildFlashes, rebuildFlashEntry{
				scopeID: sid,
				rect:    bounds,
				started: now,
			})
		}
	}
	if len(o.rebuildFlashes) > maxRebuildFlashCap {
		drop := len(o.rebuildFlashes) - maxRebuildFlashCap
		copy(o.rebuildFlashes, o.rebuildFlashes[drop:])
		for i := len(o.rebuildFlashes) - drop; i < len(o.rebuildFlashes); i++ {
			o.rebuildFlashes[i] = rebuildFlashEntry{}
		}
		o.rebuildFlashes = o.rebuildFlashes[:maxRebuildFlashCap]
	}
}

func resolveScopeUnionBounds(nodes []ui.DevNodeInfo, scopeID uint32) (geom.RectF, bool) {
	var union geom.RectF
	found := false
	for i := range nodes {
		n := nodes[i]
		if n.ScopeID != scopeID || !n.Visible {
			continue
		}
		b := resolveDebugNodeRect(n)
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		if !found {
			union = b
			found = true
		} else {
			x0 := min(union.X, b.X)
			y0 := min(union.Y, b.Y)
			x1 := max(union.X+union.W, b.X+b.W)
			y1 := max(union.Y+union.H, b.Y+b.H)
			union = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		}
	}
	return union, found
}

func resolveDebugNodeRect(n ui.DevNodeInfo) geom.RectF {
	b := resolveInspectorNodeBounds(n)
	if b.W <= 0 || b.H <= 0 {
		return geom.RectF{}
	}
	if n.VisibleRect.W > 0 && n.VisibleRect.H > 0 {
		return intersectInspectorRect(b, n.VisibleRect)
	}
	return b
}

func (o *Overlay) snapshotDamageLocked(now time.Time) []damageFlashSnap {
	if len(o.damageFlashes) == 0 {
		return nil
	}
	out := make([]damageFlashSnap, 0, len(o.damageFlashes))
	for _, f := range o.damageFlashes {
		a := debugFlashAlpha(now.Sub(f.started), damageFlashTTL)
		if a <= 0 {
			continue
		}
		var rects []geom.RectF
		if len(f.rects) > 0 {
			rects = append([]geom.RectF(nil), f.rects...)
		}
		out = append(out, damageFlashSnap{
			rects:      rects,
			fullDamage: f.fullDamage,
			vpW:        f.vpW,
			vpH:        f.vpH,
			alpha:      a,
		})
	}
	return out
}

func (o *Overlay) snapshotRebuildsLocked(now time.Time) []rebuildFlashSnap {
	if len(o.rebuildFlashes) == 0 {
		return nil
	}
	out := make([]rebuildFlashSnap, 0, len(o.rebuildFlashes))
	for _, f := range o.rebuildFlashes {
		a := debugFlashAlpha(now.Sub(f.started), rebuildFlashTTL)
		if a <= 0 {
			continue
		}
		out = append(out, rebuildFlashSnap{
			scopeID: f.scopeID,
			rect:    f.rect,
			alpha:   a,
		})
	}
	return out
}

func insetDebugRect(r geom.RectF, inset float64) geom.RectF {
	if r.W <= inset*2 || r.H <= inset*2 {
		return r
	}
	return geom.RectF{
		X: r.X + inset,
		Y: r.Y + inset,
		W: r.W - inset*2,
		H: r.H - inset*2,
	}
}

// renderDebugOverlayCanvas renders ALL active GPU debug overlay modes (layout, hits,
// rebuilds, damage, all) in ONE single PassThrough ui.Canvas Draw pass strictly clipped
// to appVP — zero L2 node explosion, zero ctl RPCs, zero Process B wakeups.
func renderDebugOverlayCanvas(c *ui.Ctx, st *devtools.Store, snap overlayRenderSnap, appVP geom.RectF) {
	if c == nil || snap.debugMode == probe.OverlayOff || snap.vpW <= 0 || snap.vpH <= 0 {
		return
	}
	fullVP := geom.RectF{X: 0, Y: 0, W: float64(snap.vpW), H: float64(snap.vpH)}
	clipVP := intersectInspectorRect(fullVP, appVP)
	if clipVP.W <= 0 || clipVP.H <= 0 {
		return
	}

	mode := snap.debugMode
	wantLayout := debugModeHasLayout(mode)
	wantHits := debugModeHasHits(mode)
	wantRebuilds := debugModeHasRebuilds(mode) && len(snap.rebuildFlashes) > 0
	wantDamage := debugModeHasDamage(mode) && len(snap.damageFlashes) > 0

	var nodes []ui.DevNodeInfo
	if st != nil && (wantLayout || wantHits) {
		nodes = st.NodesSnapshot()
	}

	ui.Box(c).
		Absolute().
		PassThrough().
		Inset(ui.Edge{}).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "GPU Debug Overlay",
			TestID: "dev-debug-overlay-canvas",
		}).
		Draw(func(cv *ui.Canvas, rect geom.RectF) {
			if cv == nil {
				return
			}
			effClip := intersectInspectorRect(rect, clipVP)
			if effClip.W <= 0 || effClip.H <= 0 {
				return
			}
			cv.PushClip(effClip)

			// 1. Layout wireframes (static 0 Hz, ColViolet).
			if wantLayout && len(nodes) > 0 {
				drawn := 0
				lineCol := devtools.ColViolet.WithAlpha(0.68)
				containerCol := devtools.ColViolet.WithAlpha(0.84)
				containerFill := devtools.ColViolet.WithAlpha(0.03)
				for i := range nodes {
					if drawn >= maxLayoutWireRects {
						break
					}
					n := nodes[i]
					if !n.Visible {
						continue
					}
					r := intersectInspectorRect(resolveDebugNodeRect(n), effClip)
					if r.W <= 0 || r.H <= 0 {
						continue
					}
					if n.FlexDir != "" {
						cv.FillRect(r, containerFill)
						cv.Border(r, [4]float32{}, 1.0, containerCol)
					} else {
						cv.Border(r, [4]float32{}, 1.0, lineCol)
					}
					drawn++
				}
			}

			// 2. Hit-testable / interactive / opaque targets (static 0 Hz, ColIce).
			if wantHits && len(nodes) > 0 {
				drawn := 0
				hitFill := devtools.ColIce.WithAlpha(0.11)
				hitBorder := devtools.ColIce.WithAlpha(0.84)
				for i := range nodes {
					if drawn >= maxHitsWireRects {
						break
					}
					n := nodes[i]
					if !n.Visible || !n.HitTarget || n.PassThrough {
						continue
					}
					r := intersectInspectorRect(resolveDebugNodeRect(n), effClip)
					if r.W <= 0 || r.H <= 0 {
						continue
					}
					cv.FillRect(r, hitFill)
					cv.Border(r, [4]float32{}, 1.25, hitBorder)
					drawn++
				}
			}

			// 3. Scope rebuild flashes (fading over 700ms -> 0 Hz idle, ColEmerald).
			if wantRebuilds {
				for i := range snap.rebuildFlashes {
					f := snap.rebuildFlashes[i]
					if f.alpha <= 0 {
						continue
					}
					r := intersectInspectorRect(f.rect, effClip)
					if r.W <= 0 || r.H <= 0 {
						continue
					}
					cv.FillRect(r, devtools.ColEmerald.WithAlpha(0.16*f.alpha))
					cv.Border(r, [4]float32{}, 1.75, devtools.ColEmerald.WithAlpha(0.92*f.alpha))
				}
			}

			// 4. Frame dirty-rect / full-damage flashes (fading over 650ms -> 0 Hz idle, ColCoral).
			if wantDamage {
				for i := range snap.damageFlashes {
					f := snap.damageFlashes[i]
					if f.alpha <= 0 {
						continue
					}
					if f.fullDamage {
						target := effClip
						if f.vpW > 0 && f.vpH > 0 {
							target = intersectInspectorRect(geom.RectF{W: f.vpW, H: f.vpH}, effClip)
						}
						if target.W <= 0 || target.H <= 0 {
							continue
						}
						cv.FillRect(target, devtools.ColCoral.WithAlpha(0.08*f.alpha))
						cv.Border(insetDebugRect(target, 1), [4]float32{}, 2.0, devtools.ColCoral.WithAlpha(0.88*f.alpha))
						continue
					}
					for _, dr := range f.rects {
						r := intersectInspectorRect(dr, effClip)
						if r.W <= 0 || r.H <= 0 {
							continue
						}
						cv.FillRect(r, devtools.ColCoral.WithAlpha(0.14*f.alpha))
						cv.Border(r, [4]float32{}, 1.5, devtools.ColCoral.WithAlpha(0.90*f.alpha))
					}
				}
			}

			cv.PopClip()
		})
}
