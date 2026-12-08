package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

type devOnLayoutTrack struct {
	lastSeq     uint64
	seenGen     uint64
	lastBounds  geom.RectF
	lastVisible geom.RectF
	streak      int
}

type devNodeOrig struct {
	sizeW         Size
	sizeH         Size
	pad           Edge
	gap           [2]float32
	hasBg         bool
	bgRGBA        uint32
	bgHandle      uint32
	hadBgRes      bool
	radius        float32
	radii         [4]float32
	hadCorners    bool
	opacity       float32
	op            Float
	hiddenFlags   uint8
	hadColdLayout bool
	hadColdLayer  bool
	hadColdPaint  bool
}

type devNodeOverride struct {
	patch             ctl.NodeOverridePatch
	orig              devNodeOrig
	lastBuildFrameSeq uint64
}

type devClipAncestor struct {
	id         NodeID
	bounds     geom.RectF
	scrollAxes ScrollAxes
}

func (v *View) ensureDevState() *viewDevState {
	if v.dev == nil {
		v.dev = &viewDevState{}
	}
	return v.dev
}

func toCtlRect(r geom.RectF) ctl.Rect {
	return ctl.Rect{
		X: float32(r.X),
		Y: float32(r.Y),
		W: float32(r.W),
		H: float32(r.H),
	}
}

func (v *View) devNodeAccessMeta(id NodeID) (testID, label string) {
	if in := v.nodeInteractIf(id); in != nil && in.accessIdx != 0 && int(in.accessIdx) < len(v.accessNodes) {
		acc := &v.accessNodes[in.accessIdx].access
		return acc.TestID, acc.Label
	}
	return "", ""
}

// AuditLayout inspects live View nodes and returns layout, clipping, viewport,
// and OnLayout oscillation diagnostics.
func (dv DevView) AuditLayout() ctl.AuditLayoutResult {
	v := dv.v
	res := ctl.AuditLayoutResult{
		Issues: []ctl.LayoutIssue{},
	}
	if v == nil || v.detached.Load() || v.rootNode == 0 || int(v.rootNode) >= v.nodes.len() || !v.nodes.at(int(v.rootNode)).isAlive() {
		return res
	}
	var vp geom.RectF
	if v.surf != nil {
		vp = v.surf.DIPViewport()
	}
	var clipStack [16]devClipAncestor
	v.auditLayoutDFS(v.rootNode, vp, clipStack[:0], &res)
	return res
}

func (v *View) auditLayoutDFS(id NodeID, vp geom.RectF, clipStack []devClipAncestor, res *ctl.AuditLayoutResult) {
	if id == 0 || int(id) >= v.nodes.len() {
		return
	}
	n := v.nodes.at(int(id))
	if !n.isAlive() {
		return
	}
		// Offscreen deferred subtrees have not been laid out yet;
		// descending into them emits false zero_size warnings.
		return
	}
	res.NodeCount++

	vis := v.isNodeVisibleInTree(id) && !n.isCollapsed()
	b, _ := v.nodeBoundsAndVisible(id)
	testID, label := v.devNodeAccessMeta(id)

	if vis && n.kind != nodeScope {
		if n.kind != nodeSpacer && (b.W <= 0 || b.H <= 0) {
			res.Issues = append(res.Issues, ctl.LayoutIssue{
				Kind:     "zero_size",
				NodeID:   uint64(id),
				TestID:   testID,
				Label:    label,
				Detail:   fmt.Sprintf("%s node laid out at %.1fx%.1f", devNodeKindName(n.kind), b.W, b.H),
				Bounds:   toCtlRect(b),
				Callsite: v.nodeCallsite(id),
			})
		}

		if !v.isPortalNode(id) && len(clipStack) > 0 {
			anc := clipStack[len(clipStack)-1]
			const eps = 0.05
			overflowX := (anc.scrollAxes&ScrollHorizontal == 0) && (b.X < anc.bounds.X-eps || b.X+b.W > anc.bounds.X+anc.bounds.W+eps)
			overflowY := (anc.scrollAxes&ScrollVertical == 0) && (b.Y < anc.bounds.Y-eps || b.Y+b.H > anc.bounds.Y+anc.bounds.H+eps)
			if overflowX || overflowY {
				res.Issues = append(res.Issues, ctl.LayoutIssue{
					Kind:         "clipped_overflow",
					NodeID:       uint64(id),
					TestID:       testID,
					Label:        label,
					Detail:       fmt.Sprintf("%s child (%.1f,%.1f %.1fx%.1f) overflows clipped ancestor %d (%.1f,%.1f %.1fx%.1f)", devNodeKindName(n.kind), b.X, b.Y, b.W, b.H, anc.id, anc.bounds.X, anc.bounds.Y, anc.bounds.W, anc.bounds.H),
					Bounds:       toCtlRect(b),
					ParentBounds: toCtlRect(anc.bounds),
					Callsite:     v.nodeCallsite(id),
				})
			}
		}

		if vp.W > 0 && vp.H > 0 {
			sb, okSB := v.nodeScreenBounds(id)
			if !okSB {
				sb = b
			}
			var scrollX, scrollY bool
			if !v.isPortalNode(id) {
				for i := range clipStack {
					if clipStack[i].scrollAxes&ScrollHorizontal != 0 {
						scrollX = true
					}
					if clipStack[i].scrollAxes&ScrollVertical != 0 {
						scrollY = true
					}
				}
			}
			var outside bool
			if sb.W > 0 && sb.H > 0 {
				outsideX := !scrollX && (sb.X+sb.W <= 0 || sb.X >= vp.W)
				outsideY := !scrollY && (sb.Y+sb.H <= 0 || sb.Y >= vp.H)
				outside = outsideX || outsideY
			} else if n.kind != nodeSpacer {
				outsideX := !scrollX && (sb.X < 0 || sb.X >= vp.W)
				outsideY := !scrollY && (sb.Y < 0 || sb.Y >= vp.H)
				outside = outsideX || outsideY
			}
			if outside {
				res.Issues = append(res.Issues, ctl.LayoutIssue{
					Kind:     "off_viewport",
					NodeID:   uint64(id),
					TestID:   testID,
					Label:    label,
					Detail:   fmt.Sprintf("%s node bounds (%.1f,%.1f %.1fx%.1f) lie outside viewport (%.1fx%.1f)", devNodeKindName(n.kind), sb.X, sb.Y, sb.W, sb.H, vp.W, vp.H),
					Bounds:   toCtlRect(sb),
					Callsite: v.nodeCallsite(id),
				})
			}
		}
	}

	if v.dev != nil && v.dev.onLayoutTracks != nil {
		if tr, ok := v.dev.onLayoutTracks[id]; ok && tr.streak >= 3 {
			res.Issues = append(res.Issues, ctl.LayoutIssue{
				Kind:   "layout_oscillation",
				NodeID: uint64(id),
				TestID: testID,
				Label:  label,
				Detail: fmt.Sprintf("OnLayout fired across %d consecutive layout frames", tr.streak),
				Bounds: toCtlRect(b),
			})
		}
	}

	nextClip := clipStack
	if vis {
		isScroll := n.layoutFlags&layoutFlagScroll != 0
		if isClip {
			var axes ScrollAxes
			}
			nextClip = append(clipStack, devClipAncestor{
				id:         id,
				bounds:     b,
				scrollAxes: axes,
			})
		}
	}

	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		v.auditLayoutDFS(ch, vp, nextClip, res)
	}
}

func (v *View) trackDevOnLayoutOscillation() {
	d := v.dev
	if d == nil {
		return
	}
	d.postLayoutSeq++
	seq := d.postLayoutSeq
	if len(v.onLayoutNodes) == 0 {
		if len(d.onLayoutTracks) > 0 {
			clear(d.onLayoutTracks)
		}
		return
	}
	if d.onLayoutTracks == nil {
		d.onLayoutTracks = make(map[NodeID]devOnLayoutTrack, len(v.onLayoutNodes))
	}
	for _, id := range v.onLayoutNodes {
		if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
			continue
		}
			continue
		}
		if hkIdx == 0 || int(hkIdx) >= v.nodeHooks.len() {
			continue
		}
		hk := v.nodeHooks.at(int(hkIdx))
		if hk.onLayout == nil || !hk.firedOnce {
			continue
		}
		tr, ok := d.onLayoutTracks[id]
		if !ok {
			d.onLayoutTracks[id] = devOnLayoutTrack{
				lastSeq:     seq,
				seenGen:     seq,
				lastBounds:  hk.lastBounds,
				lastVisible: hk.lastVisible,
				streak:      1,
			}
			continue
		}
		if hk.lastBounds != tr.lastBounds || hk.lastVisible != tr.lastVisible {
			if motionActive {
				// Active motion/spring animations legitimately move/resize nodes across frames.
				tr.streak = 0
			} else if tr.lastSeq == seq-1 {
				tr.streak++
			} else {
				tr.streak = 1
			}
			tr.lastSeq = seq
			tr.lastBounds = hk.lastBounds
			tr.lastVisible = hk.lastVisible
		} else {
			tr.streak = 0
		}
		tr.seenGen = seq
		d.onLayoutTracks[id] = tr
		if tr.streak >= 3 {
			v.emitDevWarning("layout_cycle", "warning",
				fmt.Sprintf("osc:%d", id),
				fmt.Sprintf("OnLayout bounds/visibility changed on node #%d for %d consecutive frames", id, tr.streak),
				"avoid mutating layout-affecting State in OnLayout without guarding unchanged bounds",
				id, 0, v.nodeCallsite(id))
		}
	}
	for id, tr := range d.onLayoutTracks {
		if tr.seenGen != seq {
			delete(d.onLayoutTracks, id)
		}
	}
}

// AuditIdle inspects surface motion tracks and pending reactive scopes to report settle readiness.
func (dv DevView) AuditIdle() ctl.AuditIdleResult {
	v := dv.v
	if v == nil || v.detached.Load() || v.surf == nil {
		return ctl.AuditIdleResult{Idle: true}
	}
	var res ctl.AuditIdleResult
	if len(v.dirtyScopes) > 0 {
		res.PendingScopes += len(v.dirtyScopes)
		for _, scID := range v.dirtyScopes {
			res.Blockers = append(res.Blockers, ctl.IdleBlocker{
				Kind:   "scope",
				ID:     fmt.Sprintf("scope:%d", scID),
				Detail: "queued dirty scope",
			})
		}
	}

	if v.ActiveTasks() > 0 {
		tasksSnap := dv.TasksSnapshot(0)
		res.ActiveTasks = tasksSnap.ActiveCount
		for _, ti := range tasksSnap.Active {
			if ti.LeakSuspect {
				res.Blockers = append(res.Blockers, ctl.IdleBlocker{
					Kind:   "task",
					ID:     fmt.Sprintf("task:%d/S%d", ti.ID, ti.ScopeID),
					Detail: fmt.Sprintf("canceling %.0fms reason=%s key=%s", ti.DrainMS, ti.CancelReason, ti.Key),
				})
			}
		}
	}
	if timers := v.surf.SnapshotTimers(); len(timers) > 0 {
		res.ActiveTimers = len(timers)
		for _, tm := range timers {
			name := tm.Name
			if name == "" {
				name = "unnamed"
			}
			var detail string
			if tm.RepeatMS > 0 {
				detail = fmt.Sprintf("name=%s repeat=%.1fms next=%.1fms", name, tm.RepeatMS, tm.NextFireMS)
			} else {
				detail = fmt.Sprintf("name=%s oneshot next=%.1fms", name, tm.NextFireMS)
			}
			res.Blockers = append(res.Blockers, ctl.IdleBlocker{
				Kind:   "timer",
				ID:     fmt.Sprintf("timer:%d", tm.ID),
				Detail: detail,
			})
		}
	}
	res.Idle = res.ActiveMotions == 0 && pendingSettles == 0 && res.PendingScopes == 0
	return res
}

func motionTrackKindName(k motion.TrackKind) string {
	switch k {
	case motion.TrackSpring:
		return "spring"
	case motion.TrackTween:
		return "tween"
	case motion.TrackScroll:
		return "scroll"
	case motion.TrackTransition:
		return "transition"
	default:
		return "unknown"
	}
}

// NodeOverrides returns all currently active dev node overrides and their Go modifier snippet.
func (dv DevView) NodeOverrides() ctl.NodeOverrideResult {
	v := dv.v
	if v == nil || v.detached.Load() || v.dev == nil || !v.dev.hasOverrides {
		return ctl.NodeOverrideResult{Active: []ctl.NodeOverridePatch{}}
	}
	return v.buildNodeOverrideResultLocked()
}

// SetNodeOverride applies or merges a non-destructive live property patch onto patch.NodeID.
func (dv DevView) SetNodeOverride(patch ctl.NodeOverridePatch) (ctl.NodeOverrideResult, error) {
	v := dv.v
	if v == nil || v.detached.Load() {
		return ctl.NodeOverrideResult{}, errors.New("ui: view detached")
	}
	id := NodeID(patch.NodeID)
	if id == 0 && patch.TestID != "" {
		id = v.findNodeByTestID(patch.TestID)
	}
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return ctl.NodeOverrideResult{}, fmt.Errorf("node %d not found or not alive", patch.NodeID)
	}
	patch.NodeID = uint64(id)
	if testID, _ := v.devNodeAccessMeta(id); testID != "" {
		patch.TestID = testID
	}
	if patch.Bg != nil {
		if _, ok := ParseHexColor(*patch.Bg); !ok {
			return ctl.NodeOverrideResult{}, fmt.Errorf("invalid bg hex color %q", *patch.Bg)
		}
	}

	d := v.ensureDevState()
	if d.overrides == nil {
		d.overrides = make(map[NodeID]*devNodeOverride, 4)
	}
	ov, exists := d.overrides[id]
	if !exists {
		ov = &devNodeOverride{
			orig: v.captureNodeOrig(id),
		}
		d.overrides[id] = ov
	}
	mergeNodeOverridePatch(&ov.patch, patch)
	d.hasOverrides = true

	v.applySingleNodeOverride(id, ov)
	v.markOverrideDirty(id, patch)
	return v.buildNodeOverrideResultLocked(), nil
}

// ClearNodeOverride restores original properties for nodeID (or all nodes when nodeID == 0).
func (dv DevView) ClearNodeOverride(nodeID uint64) (ctl.NodeOverrideResult, error) {
	v := dv.v
	if v == nil || v.detached.Load() {
		return ctl.NodeOverrideResult{}, errors.New("ui: view detached")
	}
	d := v.dev
	if d == nil || !d.hasOverrides {
		return ctl.NodeOverrideResult{Active: []ctl.NodeOverridePatch{}}, nil
	}
	if nodeID == 0 {
		for id, ov := range d.overrides {
			v.restoreNodeOrig(id, ov)
			v.markOverrideDirty(id, ov.patch)
		}
		clear(d.overrides)
		d.hasOverrides = false
		return ctl.NodeOverrideResult{Active: []ctl.NodeOverridePatch{}}, nil
	}
	id := NodeID(nodeID)
	ov, ok := d.overrides[id]
	if !ok {
		return v.buildNodeOverrideResultLocked(), nil
	}
	v.restoreNodeOrig(id, ov)
	v.markOverrideDirty(id, ov.patch)
	delete(d.overrides, id)
	d.hasOverrides = len(d.overrides) > 0
	return v.buildNodeOverrideResultLocked(), nil
}

func (v *View) findNodeByTestID(testID string) NodeID {
	for i := 1; i < v.nodes.len(); i++ {
		if !v.nodes.at(int(i)).isAlive() {
			continue
		}
		if tid, _ := v.devNodeAccessMeta(NodeID(i)); tid == testID {
			return NodeID(i)
		}
	}
	return 0
}

func (v *View) reapplyDevOverridesPostLayout() {
	d := v.dev
	if d == nil || !d.hasOverrides {
		return
	}
	needRelayout := false
	for id, ov := range d.overrides {
		if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
			delete(d.overrides, id)
			continue
		}
		n := v.nodes.at(int(id))
		if n.dirty&nodeDirtyBuild != 0 && ov.lastBuildFrameSeq != v.frameSeq {
			ov.orig = v.captureNodeOrig(id)
			ov.lastBuildFrameSeq = v.frameSeq
			v.applySingleNodeOverride(id, ov)
			if ov.patch.W != nil || ov.patch.H != nil || ov.patch.Pad != nil || ov.patch.Gap != nil || ov.patch.Hidden != nil {
				needRelayout = true
			}
		}
	}
	d.hasOverrides = len(d.overrides) > 0
	if needRelayout {
		v.layoutAll()
	}
}

func (v *View) applyDevCommitOverrides() {
	d := v.dev
	if d == nil || !d.hasOverrides {
		return
	}
	for id, ov := range d.overrides {
		if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
			delete(d.overrides, id)
			continue
		}
		n := v.nodes.at(int(id))
		if n.dirty&nodeDirtyBuild != 0 && ov.lastBuildFrameSeq != v.frameSeq {
			ov.orig = v.captureNodeOrig(id)
			ov.lastBuildFrameSeq = v.frameSeq
		}
		v.applySingleNodeOverride(id, ov)
	}
	d.hasOverrides = len(d.overrides) > 0
}

func mergeNodeOverridePatch(dst *ctl.NodeOverridePatch, src ctl.NodeOverridePatch) {
	dst.NodeID = src.NodeID
	if src.TestID != "" {
		dst.TestID = src.TestID
	}
	if src.Pad != nil {
		p := *src.Pad
		dst.Pad = &p
	}
	if src.Gap != nil {
		g := *src.Gap
		dst.Gap = &g
	}
	if src.W != nil {
		w := *src.W
		dst.W = &w
	}
	if src.H != nil {
		h := *src.H
		dst.H = &h
	}
	if src.Radius != nil {
		r := *src.Radius
		dst.Radius = &r
	}
	if src.Opacity != nil {
		o := *src.Opacity
		dst.Opacity = &o
	}
	if src.Bg != nil {
		b := *src.Bg
		dst.Bg = &b
	}
	if src.Hidden != nil {
		hd := *src.Hidden
		dst.Hidden = &hd
	}
}

func cloneNodeOverridePatch(src ctl.NodeOverridePatch) ctl.NodeOverridePatch {
	var out ctl.NodeOverridePatch
	mergeNodeOverridePatch(&out, src)
	return out
}

func (v *View) buildNodeOverrideResultLocked() ctl.NodeOverrideResult {
	d := v.dev
	if d == nil || len(d.overrides) == 0 {
		return ctl.NodeOverrideResult{Active: []ctl.NodeOverridePatch{}}
	}
	active := make([]ctl.NodeOverridePatch, 0, len(d.overrides))
	for id, ov := range d.overrides {
		if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
			delete(d.overrides, id)
			continue
		}
		p := cloneNodeOverridePatch(ov.patch)
		if tid, _ := v.devNodeAccessMeta(id); tid != "" {
			p.TestID = tid
		}
		active = append(active, p)
	}
	d.hasOverrides = len(d.overrides) > 0
	slices.SortFunc(active, func(a, b ctl.NodeOverridePatch) int {
		if a.NodeID < b.NodeID {
			return -1
		}
		if a.NodeID > b.NodeID {
			return 1
		}
		return 0
	})
	return ctl.NodeOverrideResult{
		Active:    active,
		GoSnippet: formatNodeOverridesSnippet(active),
	}
}

func formatNodeOverridesSnippet(active []ctl.NodeOverridePatch) string {
	if len(active) == 0 {
		return ""
	}
	if len(active) == 1 {
		return formatSingleNodeOverrideSnippet(active[0])
	}
	var b strings.Builder
	for i, p := range active {
		if i > 0 {
			b.WriteByte('\n')
		}
		if p.TestID != "" {
			fmt.Fprintf(&b, "// node %d (%s)\n", p.NodeID, p.TestID)
		} else {
			fmt.Fprintf(&b, "// node %d\n", p.NodeID)
		}
		b.WriteString(formatSingleNodeOverrideSnippet(p))
	}
	return b.String()
}

func formatSingleNodeOverrideSnippet(p ctl.NodeOverridePatch) string {
	var b strings.Builder
	if p.W != nil && p.H != nil {
		fmt.Fprintf(&b, ".Size(ui.Px(%s), ui.Px(%s))", fmtFloat32(*p.W), fmtFloat32(*p.H))
	} else {
		if p.W != nil {
			fmt.Fprintf(&b, ".W(ui.Px(%s))", fmtFloat32(*p.W))
		}
		if p.H != nil {
			fmt.Fprintf(&b, ".H(ui.Px(%s))", fmtFloat32(*p.H))
		}
	}
	if p.Pad != nil {
		pad := *p.Pad
		if pad[0] == pad[1] && pad[1] == pad[2] && pad[2] == pad[3] {
			fmt.Fprintf(&b, ".PadAll(%s)", fmtFloat32(pad[0]))
		} else if pad[0] == pad[2] && pad[1] == pad[3] {
			fmt.Fprintf(&b, ".PadXY(%s, %s)", fmtFloat32(pad[1]), fmtFloat32(pad[0]))
		} else {
			fmt.Fprintf(&b, ".Pad(ui.PadTRBL(%s, %s, %s, %s))",
				fmtFloat32(pad[0]), fmtFloat32(pad[1]), fmtFloat32(pad[2]), fmtFloat32(pad[3]))
		}
	}
	if p.Gap != nil {
		fmt.Fprintf(&b, ".Gap(%s)", fmtFloat32(*p.Gap))
	}
	if p.Radius != nil {
		fmt.Fprintf(&b, ".Radius(%s)", fmtFloat32(*p.Radius))
	}
	if p.Bg != nil {
		fmt.Fprintf(&b, ".Bg(%s)", formatGoHexColor(*p.Bg))
	}
	if p.Opacity != nil {
		fmt.Fprintf(&b, ".Opacity(%s)", fmtFloat32(*p.Opacity))
	}
	if p.Hidden != nil && *p.Hidden {
		b.WriteString(".Hidden()")
	}
	return b.String()
}

func fmtFloat32(v float32) string {
	return strconv.FormatFloat(float64(v), 'g', -1, 32)
}

func formatGoHexColor(raw string) string {
	s := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	switch len(s) {
	case 3:
		return fmt.Sprintf("ui.Hex(0x%c%c%c%c%c%c)", s[0], s[0], s[1], s[1], s[2], s[2])
	case 6:
		return "ui.Hex(0x" + s + ")"
	case 8:
		if strings.HasSuffix(s, "FF") {
			return "ui.Hex(0x" + s[:6] + ")"
		}
		return "ui.HexA(0x" + s + ")"
	default:
		return fmt.Sprintf("/* %s */", raw)
	}
}

func (v *View) handleCtlNode(args []string, rawArgs string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: node <get <id>|override [get|set <json>|clear [node_id]]>")
	}
	sub := strings.ToLower(args[0])
	switch sub {
	case "get":
		if len(args) < 2 {
			return nil, errors.New("usage: node get <id>")
		}
		id, err := strconv.ParseUint(args[1], 10, 32)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("invalid node id %q: %w", args[1], err)
		}
		return v.runOnViewThread(func() (any, error) {
			nid := NodeID(id)
			if int(nid) >= v.nodes.len() || !v.nodes.at(int(nid)).isAlive() {
				return nil, fmt.Errorf("node %d not found", id)
			}
			return v.buildDevNodeInfo(nid), nil
		})
	case "override":
		ovArgs := args[1:]
		ovRaw := ""
		if idx := strings.Index(strings.ToLower(rawArgs), "override"); idx >= 0 {
			ovRaw = strings.TrimSpace(rawArgs[idx+len("override"):])
		}
		return v.handleCtlNodeOverride(ovArgs, ovRaw)
	default:
		return nil, fmt.Errorf("unknown node subcommand %q (usage: node <get <id>|override [get|set <json>|clear [node_id]]>)", sub)
	}
}

func (v *View) handleCtlNodeOverride(args []string, rawArgs string) (any, error) {
	sub := "get"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "get", "list":
		return v.runOnViewThread(func() (any, error) {
			return v.Dev().NodeOverrides(), nil
		})
	case "set":
		payload := rawArgs
		if idx := strings.IndexAny(payload, " \t"); idx >= 0 {
			payload = strings.TrimSpace(payload[idx+1:])
		} else {
			payload = ""
		}
		if payload == "" {
			return nil, errors.New("usage: node override set <json>")
		}
		var patch ctl.NodeOverridePatch
		if err := json.Unmarshal([]byte(payload), &patch); err != nil {
			return nil, fmt.Errorf("invalid node override JSON: %w", err)
		}
		return v.runOnViewThread(func() (any, error) {
			return v.Dev().SetNodeOverride(patch)
		})
	case "clear":
		var id uint64
		if len(args) > 1 {
			vID, err := strconv.ParseUint(args[1], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid node id %q: %w", args[1], err)
			}
			id = vID
		}
		return v.runOnViewThread(func() (any, error) {
			return v.Dev().ClearNodeOverride(id)
		})
	default:
		return nil, fmt.Errorf("unknown node override subcommand %q (usage: node override [get|set <json>|clear [node_id]])", sub)
	}
}
