package ui

import (
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

// DevView exposes Lavender dev-mode tree inspection, audits, overrides, and diagnostics for ui.View.
type DevView struct {
	v *View
}

// Dev returns a zero-allocation dev tooling handle for v.
func (v *View) Dev() DevView { return DevView{v: v} }

// DevNodeInfo describes a retained UI node in inspector snapshots, DevTools Workbench, and uitest queries.
type DevNodeInfo struct {
	ID             NodeID              `json:"id"`
	Parent         NodeID              `json:"parent,omitempty"`
	Key            uint64              `json:"key,omitempty"`
	Kind           string              `json:"kind"`
	Bounds         geom.RectF          `json:"bounds"`
	ScreenBounds   geom.RectF          `json:"screen_bounds,omitempty"`
	VisibleRect    geom.RectF          `json:"visible_rect,omitempty"`
	Portal         bool                `json:"portal,omitempty"`
	ScopeID        uint32              `json:"scope_id,omitempty"`
	SegmentID      uint64              `json:"segment_id,omitempty"`
	TransformIdx   uint16              `json:"transform_idx,omitempty"`
	LayerID        uint32              `json:"layer_id,omitempty"`
	Focused        bool                `json:"focused,omitempty"`
	Hovered        bool                `json:"hovered,omitempty"`
	Pressed        bool                `json:"pressed,omitempty"`
	Disabled       bool                `json:"disabled,omitempty"`
	Visible        bool                `json:"visible"`
	Deferred       bool                `json:"deferred,omitempty"`
	OverrideActive bool                `json:"override_active,omitempty"`
	Text           string              `json:"text,omitempty"`
	TestID         string              `json:"test_id,omitempty"`
	Role           input.AccessRole    `json:"role,omitempty"`
	RoleName       string              `json:"role_name,omitempty"`
	Label          string              `json:"label,omitempty"`
	Value          string              `json:"value,omitempty"`
	States         input.AccessStates  `json:"states,omitempty"`
	Actions        input.AccessActions `json:"actions,omitempty"`
	Pad            [4]float32          `json:"pad,omitempty"`
	Border         [4]float32          `json:"border,omitempty"`
	Gap            float32             `json:"gap,omitempty"`
	FlexDir        string              `json:"flex_dir,omitempty"`
	MainAlign      string              `json:"main_align,omitempty"`
	CrossAlign     string              `json:"cross_align,omitempty"`
	Clip           string              `json:"clip,omitempty"`
	HasBg          bool                `json:"has_bg,omitempty"`
	BgHex          string              `json:"bg_hex,omitempty"`
	Radius         [4]float32          `json:"radius,omitempty"`
	Opacity        float32             `json:"opacity,omitempty"`
	ScrollX        float32             `json:"scroll_x,omitempty"`
	ScrollY        float32             `json:"scroll_y,omitempty"`
	ContentW       float32             `json:"content_w,omitempty"`
	ContentH       float32             `json:"content_h,omitempty"`
	ChildCount     int                 `json:"child_count,omitempty"`
	RebuildCount   uint64              `json:"rebuild_count,omitempty"`
	ActiveTasks    int                 `json:"active_tasks,omitempty"`
	Callsite       string              `json:"callsite,omitempty"`
	BgColor        Color               `json:"-"`
}

// DevWarning records a non-fatal runtime invariant warning captured in dev/uitest builds.
type DevWarning struct {
	Kind       string  `json:"kind"`
	Severity   string  `json:"severity"`
	Key        string  `json:"key"`
	Message    string  `json:"message"`
	Suggestion string  `json:"suggestion,omitempty"`
	NodeID     NodeID  `json:"node_id,omitempty"`
	ScopeID    ScopeID `json:"scope_id,omitempty"`
	Callsite   string  `json:"callsite,omitempty"`
}

// DevDiagnostics holds captured runtime warnings and build metrics.
type DevDiagnostics struct {
	Warnings      []DevWarning
	ScopeRebuilds uint64
}

type devTaskRecord struct {
	id, scopeID, nodeID, slotKey uint64
	key, keyType, callsite       string
	startedAtNS, endedAtNS       int64
	endReason                    string
	restarts                     uint32
	running                      bool
}

type taskLaunchMeta struct {
	scopeID  ScopeID
	nodeID   NodeID
	slotKey  uint64
	key      string
	keyType  string
	restarts uint32
	callsite string
	tracked  bool
}

type devNodeOverride struct {
	patch       ctl.NodeOverridePatch
	origSaved   bool
	origW       Size
	origH       Size
	origPad     Edge
	origGapRow  float32
	origGapCol  float32
	origHasBg   bool
	origBg      [4]float32
	origHasOp   bool
	origOp      float32
	origRadii   [4]float32
	origHidden  bool
}

type viewDevState struct {
	mu               sync.Mutex
	headlessCtlMu    sync.Mutex
	enabled          atomic.Bool
	ctlAttached      atomic.Bool
	highlightID      NodeID
	callsitesEnabled atomic.Bool
	hasCallsites     atomic.Bool
	forceFullRebuild atomic.Bool
	seenKeyPool      []map[NodeKey]NodeID
	callsites        map[NodeID]string
	scopeTriggers    map[ScopeID]string
	scopeRebuildsMap map[ScopeID]uint64
	scopeMetaMu      sync.RWMutex
	scopeMeta        map[ScopeID]ctl.ScopeMeta
	warnings         []DevWarning
	warnSeen         map[string]struct{}
	scopeRebuilds    atomic.Uint64
	unsubs           []func()

	hasOverrides    atomic.Bool
	overrides       map[NodeID]*devNodeOverride
	nodeWorldBounds map[NodeID]geom.RectF

	tasksMu   sync.Mutex
	tasks     map[uint64]*devTaskRecord
	taskOrder []uint64
}

func (v *View) attachDev() {
	if v == nil {
		return
	}
	v.dev = &viewDevState{}
	v.attachDevControl()
}

func (v *View) devEmitItemNodesActive() bool {
	if v == nil || v.dev == nil {
		return false
	}
	return v.dev.enabled.Load() || v.dev.ctlAttached.Load() || ctl.Active() != nil
}

func (dv DevView) SetDiagnostics(on bool) {
	if dv.v == nil {
		return
	}
	if dv.v.dev == nil && on {
		dv.v.attachDev()
	}
	if dv.v.dev != nil {
		dv.v.dev.mu.Lock()
		dv.v.dev.enabled.Store(on)
		dv.v.dev.callsitesEnabled.Store(on)
		dv.v.dev.mu.Unlock()
	}
}

func (dv DevView) SetCallsites(on bool) {
	if dv.v == nil {
		return
	}
	if dv.v.dev == nil {
		if !on {
			return
		}
		dv.v.attachDev()
	}
	dv.v.dev.mu.Lock()
	dv.v.dev.callsitesEnabled.Store(on)
	if !on {
		clear(dv.v.dev.callsites)
		dv.v.dev.hasCallsites.Store(false)
	}
	dv.v.dev.mu.Unlock()
	if on {
		dv.v.dev.forceFullRebuild.Store(true)
		dv.v.enqueueDirtyScope(1)
		dv.v.markBuildDirty()
	}
}

func (dv DevView) CallsitesEnabled() bool {
	return dv.v != nil && dv.v.dev != nil && dv.v.dev.callsitesEnabled.Load()
}

func (dv DevView) ClearDiagnostics() {
	if dv.v == nil || dv.v.dev == nil {
		return
	}
	dv.v.dev.mu.Lock()
	dv.v.dev.warnings = dv.v.dev.warnings[:0]
	clear(dv.v.dev.warnSeen)
	dv.v.dev.mu.Unlock()
}

func (dv DevView) Diagnostics() DevDiagnostics {
	if dv.v == nil || dv.v.dev == nil {
		return DevDiagnostics{}
	}
	dv.v.dev.mu.Lock()
	warnings := append([]DevWarning(nil), dv.v.dev.warnings...)
	dv.v.dev.mu.Unlock()
	return DevDiagnostics{
		Warnings:      warnings,
		ScopeRebuilds: dv.v.dev.scopeRebuilds.Load(),
	}
}

func (dv DevView) Highlight(id NodeID) {
	if dv.v == nil || dv.v.dev == nil {
		return
	}
	dv.v.dev.mu.Lock()
	dv.v.dev.highlightID = id
	dv.v.dev.mu.Unlock()
}

func (dv DevView) ClearHighlight() {
	if dv.v == nil || dv.v.dev == nil {
		return
	}
	dv.v.dev.mu.Lock()
	dv.v.dev.highlightID = 0
	dv.v.dev.mu.Unlock()
}

// Pick returns the topmost alive UI NodeID at surface coordinates (x, y).
func (dv DevView) Pick(x, y float32) (NodeID, bool) {
	v := dv.v
	if v == nil || v.surf == nil || v.surf.HitIndex() == nil {
		return 0, false
	}
	var xforms []scene.TransformGPU
	var clips []scene.ClipNode
	if ws := v.surf.WorkScene(); ws != nil {
		xforms, clips = ws.Transforms, ws.Clips
	}
	hits := v.surf.HitIndex().HitTest(float64(x), float64(y), xforms, clips, v.surf.DIPViewport(), nil)
	for i := range hits {
		if id := v.hitTargetNode(hits[i]); id != 0 {
			return id, true
		}
	}
	return 0, false
}

// TreeSnapshot returns a depth-first inspector snapshot of all live UI nodes.
func (dv DevView) TreeSnapshot() []DevNodeInfo {
	v := dv.v
	if v == nil || v.detached.Load() || v.rootNode == 0 {
		return nil
	}
	out := make([]DevNodeInfo, 0, min(v.liveNodes, 128))
	v.appendDevTreeDFS(v.rootNode, &out)
	return out
}

func (v *View) appendDevTreeDFS(id NodeID, out *[]DevNodeInfo) {
	if id == 0 || int(id) >= v.nodeLen() {
		return
	}
	h := v.hdr(id)
	if !h.isAlive() {
		return
	}
	if h.Flags&nodeFlagDeferredLayout != 0 {
		v.realizeDeferredAncestors(id)
		h = v.hdr(id)
	}
	*out = append(*out, v.buildDevNodeInfo(id))
	if prov := v.accessProviders[id]; prov != nil {
		b, _ := v.nodeBoundsAndVisible(id)
		for i, cnt := 0, prov.AccessChildCount(); i < cnt; i++ {
			cn := prov.AccessChild(i)
			cb := cn.Bounds
			cb.X += b.X
			cb.Y += b.Y
			*out = append(*out, DevNodeInfo{
				ID:       NodeID(virtualAccessID(id, i)),
				Parent:   id,
				Kind:     "Virtual",
				Bounds:   cb,
				Visible:  true,
				Text:     cn.Label,
				TestID:   cn.TestID,
				Role:     cn.Role,
				RoleName: accessRoleName(cn.Role),
				Label:    cn.Label,
				Value:    cn.Value,
				States:   cn.States,
				Actions:  cn.Actions,
			})
		}
	}
	for ch := h.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		v.appendDevTreeDFS(ch, out)
	}
}

func (v *View) devRecordNodeWorldBounds(id NodeID, xfIdx uint16, xfs []scene.TransformGPU, local geom.RectF) {
	if v == nil || v.dev == nil {
		return
	}
	b := local
	if xfIdx != 0 && int(xfIdx) < len(xfs) {
		if pr, ok := scene.ProjectRectH(xfs[xfIdx], local); ok {
			b = pr
		}
	}
	v.dev.mu.Lock()
	if v.dev.nodeWorldBounds == nil {
		v.dev.nodeWorldBounds = make(map[NodeID]geom.RectF, 64)
	}
	v.dev.nodeWorldBounds[id] = b
	v.dev.mu.Unlock()
}

func (v *View) devLookupNodeWorldBounds(id NodeID) (geom.RectF, bool) {
	if v == nil || v.dev == nil {
		return geom.RectF{}, false
	}
	v.dev.mu.Lock()
	b, ok := v.dev.nodeWorldBounds[id]
	v.dev.mu.Unlock()
	return b, ok
}

func (v *View) deleteNodeWorldBounds(id NodeID) {
	if v == nil || v.dev == nil {
		return
	}
	v.dev.mu.Lock()
	delete(v.dev.nodeWorldBounds, id)
	v.dev.mu.Unlock()
}

func (v *View) buildLiveLocalTransform2D(tr *transformNodeState, box *LayoutBox, bank *rt.ChannelBank) scene.Transform2D {
	if tr == nil {
		return scene.Transform2D{1, 0, 0, 1, 0, 0}
	}
	tx, ty := tr.tx, tr.ty
	sx, sy := tr.sx, tr.sy
	hasScale := tr.hasScale
	if sx == 0 && !hasScale {
		sx = 1
	}
	if sy == 0 && !hasScale {
		sy = 1
	}
	rot := tr.rot
	hasRot := tr.hasRot

	readLive := func(f Float) (float32, bool) {
		if f.handle == 0 {
			return 0, false
		}
		ch, val, ok := v.resolveFloatChannel(f, &v.ctx)
		if !ok {
			return 0, false
		}
		if bank != nil && ch.Valid() {
			if live, okB := bank.Value(ch); okB {
				return live, true
			}
		}
		return val, true
	}
	if val, ok := readLive(tr.chX); ok {
		tx = val
	}
	if val, ok := readLive(tr.chY); ok {
		ty = val
	}
	if val, ok := readLive(tr.chSX); ok {
		sx = max(val, 1e-4)
		hasScale = true
		if tr.chSY.handle == 0 && tr.chSX == tr.chSY {
			sy = sx
		}
	}
	if val, ok := readLive(tr.chSY); ok {
		sy = max(val, 1e-4)
		hasScale = true
	}
	if val, ok := readLive(tr.chRot); ok {
		rot = val
		hasRot = true
	}

	c, s := float32(1), float32(0)
	if hasRot && rot != 0 {
		c, s = float32(math.Cos(float64(rot))), float32(math.Sin(float64(rot)))
	}
	t2 := scene.Transform2D{c * sx, s * sx, -s * sy, c * sy, tx, ty}
	if tr.hasOrigin && (hasScale || hasRot) {
		ox, oy := box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
		t2[4] += ox - (t2[0]*ox + t2[2]*oy)
		t2[5] += oy - (t2[1]*ox + t2[3]*oy)
	}
	return t2
}

func (v *View) applyDevNodeLocalTransform(id NodeID, r geom.RectF, bank *rt.ChannelBank) geom.RectF {
	vis := v.vis(id)
	if !vis.HasTransform {
		return r
	}
	tr := v.transforms[id]
	if tr == nil {
		return r
	}
	box := v.box(id)
	t2 := v.buildLiveLocalTransform2D(tr, box, bank)
	if t2 != (scene.Transform2D{1, 0, 0, 1, 0, 0}) {
		xf2 := scene.TransformGPUFrom2D(t2, 1, false)
		if pr, ok := scene.ProjectRectH(xf2, r); ok {
			r = pr
		}
	}
	if tr.hasMat4 {
		m4 := tr.mat4
		if tr.hasOrigin {
			ox, oy := box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
			m4 = conjugateMat4Origin(m4, ox, oy)
		}
		xf4 := scene.TransformGPUFromMat4(m4, 1, false)
		if pr, ok := scene.ProjectRectH(xf4, r); ok {
			r = pr
		}
	}
	return r
}

func (v *View) resolveDevNodeBounds(id NodeID, local geom.RectF) geom.RectF {
	if id == 0 || int(id) >= v.nodeLen() || !v.nodeAlive(id) {
		return local
	}
	if v.surf == nil {
		if wb, okW := v.devLookupNodeWorldBounds(id); okW {
			return wb
		}
		cur := v.applyDevNodeLocalTransform(id, local, nil)
		if v.hdr(id).Flags&nodeFlagPortal == 0 {
			for anc := v.hdr(id).Parent; anc != 0 && v.nodeAlive(anc); anc = v.hdr(anc).Parent {
				if v.sty(anc).HasScroll {
					sx, sy := v.scrollOffsetForLayout(anc)
					cur.X -= float64(sx)
					cur.Y -= float64(sy)
				}
				cur = v.applyDevNodeLocalTransform(anc, cur, nil)
				if v.hdr(anc).Flags&nodeFlagPortal != 0 {
					break
				}
			}
		}
		return cur
	}
	h := v.hdr(id)
	if r, ok := v.surf.ResolveAnchor(uint64(id)); ok {
		return r
	}
	if r, ok := v.surf.ResolveNodeBoundsSync(uint64(id), h.Gen); ok {
		return r
	}
	if v.vis(id).HasFLIP {
		if wb, okW := v.devLookupNodeWorldBounds(id); okW {
			return wb
		}
	}
	bank := v.surf.ChannelBank()
	cur := v.applyDevNodeLocalTransform(id, local, bank)
	if h.Flags&nodeFlagPortal == 0 {
		for anc := h.Parent; anc != 0 && v.nodeAlive(anc); anc = v.hdr(anc).Parent {
			if v.sty(anc).HasScroll {
				sx, sy := v.scrollOffsetForLayout(anc)
				if sn := v.scrolls[anc]; sn != nil && bank != nil {
					if sn.chX.Valid() {
						if val, ok := bank.Value(sn.chX); ok {
							sx = val
						}
					}
					if sn.chY.Valid() {
						if val, ok := bank.Value(sn.chY); ok {
							sy = val
						}
					}
				}
				cur.X -= float64(sx)
				cur.Y -= float64(sy)
			}
			ah := v.hdr(anc)
			ancBox := v.box(anc)
			rel := geom.RectF{X: cur.X - float64(ancBox.AbsX), Y: cur.Y - float64(ancBox.AbsY), W: cur.W, H: cur.H}
			if r, ok := v.surf.ProjectNodeRect(uint64(anc), ah.Gen, rel); ok {
				return r
			}
			if v.vis(anc).HasFLIP {
				if wb, okW := v.devLookupNodeWorldBounds(id); okW {
					return wb
				}
			}
			cur = v.applyDevNodeLocalTransform(anc, cur, bank)
			if ah.Flags&nodeFlagPortal != 0 {
				break
			}
		}
	}
	if cur != local {
		return cur
	}
	if wb, okW := v.devLookupNodeWorldBounds(id); okW {
		return wb
	}
	return cur
}

func intersectDevRect(a, b geom.RectF) geom.RectF {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func (v *View) resolveDevNodeClipRect(p NodeID) geom.RectF {
	box := v.box(p)
	cx, cy, cw, ch := float64(box.AbsX), float64(box.AbsY), float64(box.Rect[2]), float64(box.Rect[3])
	var bt, br, bb, bl float64
	if v.vis(p).HasBorder {
		if brd, ok := v.borders[p]; ok && brd.active() {
			if brd.Sides != ([4]float32{}) {
				bt = float64(max(brd.Sides[0], 0))
				br = float64(max(brd.Sides[1], 0))
				bb = float64(max(brd.Sides[2], 0))
				bl = float64(max(brd.Sides[3], 0))
			} else if brd.Width > 0 {
				w := float64(brd.Width)
				bt, br, bb, bl = w, w, w, w
			}
		}
	}
	if bt > 0 || br > 0 || bb > 0 || bl > 0 {
		icw := max(cw-bl-br, 0)
		ich := max(ch-bt-bb, 0)
		if v.surf != nil {
			ph := v.hdr(p)
			if r, ok := v.surf.ProjectNodeRect(uint64(p), ph.Gen, geom.RectF{X: bl, Y: bt, W: icw, H: ich}); ok {
				return r
			}
		}
		sb := v.resolveDevNodeBounds(p, geom.RectF{X: cx, Y: cy, W: cw, H: ch})
		sx, sy := 1.0, 1.0
		if cw > 0 && sb.W > 0 {
			sx = sb.W / cw
		}
		if ch > 0 && sb.H > 0 {
			sy = sb.H / ch
		}
		return geom.RectF{
			X: sb.X + bl*sx,
			Y: sb.Y + bt*sy,
			W: max(sb.W-(bl+br)*sx, 0),
			H: max(sb.H-(bt+bb)*sy, 0),
		}
	}
	return v.resolveDevNodeBounds(p, geom.RectF{X: cx, Y: cy, W: cw, H: ch})
}

// resolveDevNodeVisibleRect computes a node's clipped visible rectangle in live surface-space DIPs.
func (v *View) resolveDevNodeVisibleRect(id NodeID, screenBounds geom.RectF) geom.RectF {
	if id == 0 || int(id) >= v.nodeLen() || !v.nodeAlive(id) || screenBounds.W <= 0 || screenBounds.H <= 0 {
		return geom.RectF{}
	}
	vis := screenBounds
	var vpW, vpH float64
	if v.surf != nil {
		vp := v.surf.DIPViewport()
		vpW, vpH = vp.W, vp.H
	}
	if vpW <= 0 || vpH <= 0 {
		vpW, vpH = v.lastResizeVP.W, v.lastResizeVP.H
	}
	if vpW > 0 && vpH > 0 {
		vis = intersectDevRect(vis, geom.RectF{X: 0, Y: 0, W: vpW, H: vpH})
		if vis.W <= 0 || vis.H <= 0 {
			return geom.RectF{}
		}
	}
	for cur := id; cur != 0 && v.nodeAlive(cur); {
		ch := v.hdr(cur)
		if ch.Flags&nodeFlagPortal != 0 {
			break
		}
		p := ch.Parent
		if p == 0 || !v.nodeAlive(p) {
			break
		}
		if v.hdr(p).ClipMode != ClipNone || v.sty(p).HasScroll {
			clipRect := v.resolveDevNodeClipRect(p)
			vis = intersectDevRect(vis, clipRect)
			if vis.W <= 0 || vis.H <= 0 {
				return geom.RectF{}
			}
		}
		cur = p
	}
	return vis
}

func (v *View) buildDevNodeInfo(id NodeID) DevNodeInfo {
	h := v.hdr(id)
	st := v.sty(id)
	vis := v.vis(id)
	box := v.box(id)
	b, _ := v.nodeBoundsAndVisible(id)
	b = v.resolveDevNodeBounds(id, b)
	visRect := v.resolveDevNodeVisibleRect(id, b)

	var txt string
	var segID uint64
	if tx := v.nodeText(id); tx != nil {
		txt = tx.str
		if txt == "" && tx.src != nil {
			txt = tx.src.String()
		}
		segID = uint64(tx.seg.segID)
	}
	if h.OwnedScope != 0 && int(h.OwnedScope) < len(v.scopes) {
		if sid := v.scopes[h.OwnedScope].seg.segID; sid != 0 {
			segID = uint64(sid)
		}
	}

	var bg Color
	var bgHex string
	if vis.HasBg {
		c := vis.BgRGBA
		bg = PremulRGBA(c[0], c[1], c[2], c[3])
		r8 := uint8(min(max(c[0]/max(c[3], 1e-4)*255+0.5, 0), 255))
		g8 := uint8(min(max(c[1]/max(c[3], 1e-4)*255+0.5, 0), 255))
		b8 := uint8(min(max(c[2]/max(c[3], 1e-4)*255+0.5, 0), 255))
		a8 := uint8(min(max(c[3]*255+0.5, 0), 255))
		bgHex = fmt.Sprintf("#%02X%02X%02X%02X", r8, g8, b8, a8)
	}

	testID := v.testIDs[id]
	var role input.AccessRole
	var label, val string
	var states input.AccessStates
	var actions input.AccessActions
	if a, ok := v.accesses[id]; ok {
		role, label, val, states, actions = a.Role, a.Label, a.Value, a.States, a.Actions
		if testID == "" {
			testID = a.TestID
		}
	}
	if label == "" && txt != "" {
		label = txt
	}
	if an, ok := v.buildAccessNode(id, b, b, false); ok {
		role, label, val, states, actions = an.Role, an.Label, an.Value, an.States, an.Actions
		if testID == "" {
			testID = an.TestID
		}
	}

	var borderArr [4]float32
	if vis.HasBorder {
		if brd, ok := v.borders[id]; ok && brd.active() {
			if brd.Width > 0 {
				borderArr = [4]float32{brd.Width, brd.Width, brd.Width, brd.Width}
			} else {
				borderArr = brd.Sides
			}
		}
	}
	var sx, sy float32
	if st.HasScroll {
		sx, sy = v.nodeScrollOffset(id)
	}
	var flexDir string
	var gap float32
	switch h.Kind {
	case nodeRow:
		flexDir = "row"
		gap = st.GapCol
	case nodeCol:
		flexDir = "col"
		gap = st.GapRow
	case nodeWrap:
		flexDir = "wrap"
		gap = st.GapCol
	case nodeGrid:
		flexDir = "grid"
		gap = st.GapRow
	}
	var childCount int
	for ch := h.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		childCount++
	}
	var hovered, pressed bool
	if v.surf != nil && v.surf.Router() != nil {
		hovered = v.surf.Router().Hovered() == uint64(id)
		pressed = v.surf.Router().Pressed() == uint64(id)
	}
	var rebCnt uint64
	var callsite string
	var actTasks int
	var ovActive bool
	if v.dev != nil {
		v.dev.mu.Lock()
		if h.OwnedScope != 0 {
			rebCnt = v.dev.scopeRebuildsMap[h.OwnedScope]
		}
		if v.dev.hasCallsites.Load() {
			callsite = v.dev.callsites[id]
		}
		if v.dev.overrides != nil {
			ovActive = v.dev.overrides[id] != nil
		}
		v.dev.mu.Unlock()
		if h.OwnedScope != 0 {
			actTasks = v.activeTaskCountForScope(h.OwnedScope)
		}
	}
	visible := h.Flags&(nodeFlagHidden|nodeFlagCollapsed) == 0 && b.W > 0 && b.H > 0
	opacity := vis.Opacity
	if !vis.HasOpacity {
		opacity = 1
	}

	return DevNodeInfo{
		ID:             id,
		Parent:         h.Parent,
		Key:            uint64(h.Key),
		Kind:           h.Kind.String(),
		Bounds:         b,
		ScreenBounds:   b,
		VisibleRect:    visRect,
		Portal:         h.Flags&nodeFlagPortal != 0,
		ScopeID:        uint32(h.Scope),
		SegmentID:      segID,
		Focused:        v.focusedNode == id,
		Hovered:        hovered,
		Pressed:        pressed,
		Disabled:       v.isNodeDisabled(id),
		Visible:        visible,
		Deferred:       h.Flags&nodeFlagDeferredLayout != 0,
		OverrideActive: ovActive,
		Text:           txt,
		TestID:         testID,
		Role:           role,
		RoleName:       accessRoleName(role),
		Label:          label,
		Value:          val,
		States:         states,
		Actions:        actions,
		Pad:            [4]float32{st.Pad.Top, st.Pad.Right, st.Pad.Bottom, st.Pad.Left},
		Border:         borderArr,
		Gap:            gap,
		FlexDir:        flexDir,
		MainAlign:      alignName(st.MainAlign),
		CrossAlign:     alignName(st.CrossAlign),
		Clip:           clipModeName(h.ClipMode),
		HasBg:          vis.HasBg,
		BgHex:          bgHex,
		Radius:         vis.Radii,
		Opacity:        opacity,
		ScrollX:        sx,
		ScrollY:        sy,
		ContentW:       box.ContentW,
		ContentH:       box.ContentH,
		ChildCount:     childCount,
		RebuildCount:   rebCnt,
		ActiveTasks:    actTasks,
		Callsite:       callsite,
		BgColor:        bg,
	}
}

func alignName(a Align) string {
	switch a {
	case AlignStart:
		return "start"
	case AlignCenter:
		return "center"
	case AlignEnd:
		return "end"
	case AlignSpaceBetween:
		return "between"
	case AlignSpaceAround:
		return "around"
	case AlignSpaceEvenly:
		return "evenly"
	case AlignStretch:
		return "stretch"
	default:
		return ""
	}
}

func clipModeName(m ClipMode) string {
	switch m {
	case ClipRect:
		return "rect"
	case ClipRounded:
		return "rounded"
	default:
		return ""
	}
}

func accessRoleName(r input.AccessRole) string {
	switch r {
	case input.RoleGroup:
		return "group"
	case input.RoleText:
		return "text"
	case input.RoleButton:
		return "button"
	case input.RoleLink:
		return "link"
	case input.RoleCheckBox:
		return "checkbox"
	case input.RoleRadio:
		return "radio"
	case input.RoleSwitch:
		return "switch"
	case input.RoleSlider:
		return "slider"
	case input.RoleProgress:
		return "progress"
	case input.RoleTextField:
		return "textfield"
	case input.RoleImage:
		return "image"
	case input.RoleList:
		return "list"
	case input.RoleScroll:
		return "scrollarea"
	case input.RoleDialog:
		return "dialog"
	case input.RolePopup:
		return "popup"
	case input.RoleTooltip:
		return "tooltip"
	case input.RolePopUpButton:
		return "popupbutton"
	case input.RoleTabList:
		return "tablist"
	case input.RoleTab:
		return "tab"
	default:
		return fmt.Sprintf("role(%d)", uint8(r))
	}
}

func (k nodeKind) String() string {
	switch k {
	case nodeBox:
		return "Box"
	case nodeRow:
		return "Row"
	case nodeCol:
		return "Col"
	case nodeWrap:
		return "Wrap"
	case nodeGrid:
		return "Grid"
	case nodeZStack:
		return "ZStack"
	case nodeSpacer:
		return "Spacer"
	case nodeText:
		return "Text"
	case nodeScope:
		return "Scope"
	default:
		return "None"
	}
}

func (v *View) devRecordScopeRebuild(sc ScopeID) {
	if v.dev == nil {
		return
	}
	v.dev.scopeRebuilds.Add(1)
	devActive := v.dev.enabled.Load() || v.dev.ctlAttached.Load()
	rec := probe.Default()
	attrOn := rec != nil && rec.Has(probe.MaskAttribution)
	if !devActive && !attrOn {
		return
	}
	v.dev.mu.Lock()
	if devActive {
		if v.dev.scopeRebuildsMap == nil {
			v.dev.scopeRebuildsMap = make(map[ScopeID]uint64, 16)
		}
		v.dev.scopeRebuildsMap[sc]++
	}
	trig := v.dev.scopeTriggers[sc]
	v.dev.mu.Unlock()
	if devActive && int(sc) < len(v.scopes) && v.scopes[sc].alive {
		nid := v.scopes[sc].node
		lbl := fmt.Sprintf("scope#%d", sc)
		if tid := v.testIDs[nid]; tid != "" {
			lbl = tid
		}
		meta := ctl.ScopeMeta{
			ScopeID:  uint32(sc),
			Label:    lbl,
			Callsite: v.devCallsiteSafe(nid),
			Trigger:  trig,
		}
		v.dev.scopeMetaMu.Lock()
		if v.dev.scopeMeta == nil {
			v.dev.scopeMeta = make(map[ScopeID]ctl.ScopeMeta, 16)
		}
		v.dev.scopeMeta[sc] = meta
		v.dev.scopeMetaMu.Unlock()
	}
	if attrOn {
		reason := probe.ReasonDirtyScope
		if trig == "env" {
			reason = probe.ReasonEnvChange
		} else if strings.Contains(trig, "state") {
			reason = probe.ReasonStateMutation
		}
		rec.RecordScope(v.frameSeq, uint32(sc), reason)
	}
}

func (v *View) devSetScopeTrigger(sc ScopeID, trigger string) {
	if v.dev == nil {
		return
	}
	rec := probe.Default()
	attrOn := rec != nil && rec.Has(probe.MaskAttribution)
	if !v.dev.enabled.Load() && !v.dev.ctlAttached.Load() && !attrOn {
		return
	}
	v.dev.mu.Lock()
	if v.dev.scopeTriggers == nil {
		v.dev.scopeTriggers = make(map[ScopeID]string, 16)
	}
	v.dev.scopeTriggers[sc] = trigger
	v.dev.mu.Unlock()
}

func (v *View) hasNodeCallsite(id NodeID) bool {
	if v.dev == nil || !v.dev.hasCallsites.Load() {
		return false
	}
	v.dev.mu.Lock()
	_, ok := v.dev.callsites[id]
	v.dev.mu.Unlock()
	return ok
}

func (v *View) captureNodeCallsite(id NodeID) {
	if v.dev == nil || !v.dev.callsitesEnabled.Load() {
		return
	}
	loc := captureCallerLoc(3)
	if loc != "" {
		v.dev.mu.Lock()
		if v.dev.callsites == nil {
			v.dev.callsites = make(map[NodeID]string, 16)
		}
		v.dev.callsites[id] = loc
		v.dev.hasCallsites.Store(true)
		v.dev.mu.Unlock()
	}
}

func (v *View) deleteNodeCallsite(id NodeID) {
	if v.dev != nil && v.dev.hasCallsites.Load() {
		v.dev.mu.Lock()
		delete(v.dev.callsites, id)
		v.dev.hasCallsites.Store(len(v.dev.callsites) > 0)
		v.dev.mu.Unlock()
	}
}

func (v *View) emitDevWarning(kind, severity, key, msg, suggestion string, nid NodeID, scID ScopeID, callsite string) {
	if v == nil || v.dev == nil {
		return
	}
	v.dev.mu.Lock()
	if v.dev.warnSeen == nil {
		v.dev.warnSeen = make(map[string]struct{}, 16)
	}
	if _, seen := v.dev.warnSeen[key]; !seen {
		v.dev.warnSeen[key] = struct{}{}
		v.dev.warnings = append(v.dev.warnings, DevWarning{
			Kind:       kind,
			Severity:   severity,
			Key:        key,
			Message:    msg,
			Suggestion: suggestion,
			NodeID:     nid,
			ScopeID:    scID,
			Callsite:   callsite,
		})
	}
	v.dev.mu.Unlock()
}

func captureCallerLoc(skip int) string {
	var pcs [20]uintptr
	n := runtime.Callers(skip, pcs[:])
	if n == 0 {
		return ""
	}
	frames := runtime.CallersFrames(pcs[:n])
	var kitLoc string
	for {
		fr, more := frames.Next()
		isRt := strings.HasPrefix(fr.Function, "runtime.") || strings.HasPrefix(fr.Function, "testing.")
		isTest := strings.HasSuffix(fr.File, "_test.go") || strings.Contains(fr.Function, ".Test") || strings.Contains(fr.Function, ".Benchmark")
		isUI := (strings.Contains(fr.Function, "github.com/ekesti/etch/ui.") || strings.Contains(fr.Function, "github.com/ekesti/etch/ui.(*")) && !isTest
		if !isRt && !isUI {
			file := filepath.Base(fr.File)
			if dir := filepath.Base(filepath.Dir(fr.File)); dir != "" && dir != "." {
				file = dir + "/" + file
			}
			loc := fmt.Sprintf("%s:%d", file, fr.Line)
			if !strings.Contains(fr.Function, "github.com/ekesti/etch/kit/") {
				return loc
			}
			if kitLoc == "" {
				kitLoc = loc
			}
		}
		if !more {
			break
		}
	}
	return kitLoc
}

var _ = rt.ChannelID(0)

