package ui

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

const devTaskLeakThreshold = 500 * time.Millisecond

// TreeSnapshot returns a depth-first inspector snapshot of all live UI nodes.
func (dv DevView) TreeSnapshot() []DevNodeInfo {
	v := dv.v
	if v == nil || v.detached.Load() || v.rootNode == 0 {
		return nil
	}
	var taskCounts map[NodeID]int
	if v.ActiveTasks() > 0 {
		taskCounts = v.snapshotActiveTaskNodeCounts()
	}
	out := make([]DevNodeInfo, 0, min(v.liveNodes, 128))
	v.appendDevTreeDFS(v.rootNode, taskCounts, &out)
	return out
}

func (v *View) appendDevTreeDFS(id NodeID, taskCounts map[NodeID]int, out *[]DevNodeInfo) {
	if id == 0 || int(id) >= len(v.nodes) {
		return
	}
	n := &v.nodes[id]
	if !n.isAlive() {
		return
	}
	*out = append(*out, v.buildDevNodeInfoWithTasks(id, taskCounts))
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		v.appendDevTreeDFS(ch, taskCounts, out)
	}
}

func (v *View) devSetScopeTrigger(scID ScopeID, trigger string) {
	if v == nil || v.dev == nil || scID == 0 || trigger == "" {
		return
	}
	v.dev.scopeMetaMu.Lock()
	if v.dev.scopeTriggers == nil {
		v.dev.scopeTriggers = make(map[ScopeID]string, 8)
	}
	v.dev.scopeTriggers[scID] = trigger
	v.dev.scopeMetaMu.Unlock()
}

func (v *View) devScopeLabelLocked(scID ScopeID) (label, callsite string) {
	if scID == 1 {
		label = "root"
	}
	if int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		return label, ""
	}
	root := v.scopes[scID].node
	if root == 0 || int(root) >= len(v.nodes) || !v.nodes[root].isAlive() {
		return label, ""
	}
	callsite = v.nodeCallsite(root)
	if label == "" {
		if tid, lbl := v.devNodeAccessMeta(root); tid != "" {
			label = tid
		} else if lbl != "" {
			label = lbl
		}
	}
	for ch := v.nodes[root].firstChild; ch != 0 && int(ch) < len(v.nodes); ch = v.nodes[ch].nextSibling {
		if !v.nodes[ch].isAlive() {
			continue
		}
		if callsite == "" {
			callsite = v.nodeCallsite(ch)
		}
		if label == "" {
			if tid, lbl := v.devNodeAccessMeta(ch); tid != "" {
				label = tid
			} else if lbl != "" {
				label = lbl
			} else if v.nodes[ch].coldText != 0 && int(v.nodes[ch].coldText) < len(v.coldTexts) && v.coldTexts[v.nodes[ch].coldText].str != "" {
				s := v.coldTexts[v.nodes[ch].coldText].str
				if len(s) > 24 {
					s = s[:24]
				}
				label = s
			} else if v.nodes[ch].kind != nodeScope {
				label = devNodeKindName(v.nodes[ch].kind)
			}
		}
		if label != "" && callsite != "" {
			break
		}
	}
	if label == "" {
		label = fmt.Sprintf("scope:%d", scID)
	}
	return label, callsite
}

func (v *View) devRecordScopeRebuild(scID ScopeID) {
	if v == nil || v.dev == nil || scID == 0 {
		return
	}
	if v.dev.scopeRebuilds == nil {
		v.dev.scopeRebuilds = make(map[ScopeID]uint64, 8)
	}
	v.dev.scopeRebuilds[scID]++
	label, callsite := v.devScopeLabelLocked(scID)
	v.dev.scopeMetaMu.Lock()
	if v.dev.scopeMeta == nil {
		v.dev.scopeMeta = make(map[ScopeID]ctl.ScopeMeta, 8)
	}
	trigger := v.dev.scopeTriggers[scID]
	delete(v.dev.scopeTriggers, scID)
	if trigger == "" {
		if scID == 1 && v.dev.scopeRebuilds[scID] == 1 {
			trigger = "mount"
		} else {
			trigger = "dirty"
		}
	}
	v.dev.scopeMeta[scID] = ctl.ScopeMeta{
		ScopeID:  uint32(scID),
		Label:    label,
		Callsite: callsite,
		Trigger:  trigger,
	}
	v.dev.scopeMetaMu.Unlock()
}

func (v *View) buildDevNodeInfo(id NodeID) DevNodeInfo {
	var taskCounts map[NodeID]int
	if v.ActiveTasks() > 0 {
		taskCounts = v.snapshotActiveTaskNodeCounts()
	}
	return v.buildDevNodeInfoWithTasks(id, taskCounts)
}

func (v *View) buildDevNodeInfoWithTasks(id NodeID, taskCounts map[NodeID]int) DevNodeInfo {
	n := &v.nodes[id]
	v.ensureNodeKeyIndexed(id)
	b, vis := v.nodeBoundsAndVisible(id)
	sb, okSB := v.nodeScreenBounds(id)
	if !okSB {
		sb = b
	}
	info := DevNodeInfo{
		ID:           id,
		Parent:       n.parent,
		Key:          uint64(n.key),
		Kind:         devNodeKindName(n.kind),
		Bounds:       b,
		ScreenBounds: sb,
		VisibleRect:  vis,
		LayerID:     uint32(n.layer),
		Portal:      v.isPortalNode(id),
		ChunkID:     uint32(n.chunk),
		ScopeID:     uint32(n.scope),
		Focused:     v.focusedNode == id,
		Hovered:     slices.Contains(v.hoverChain, id),
		Pressed:     slices.Contains(v.pressedChain, id),
		Visible:     v.isNodeVisibleInTree(id) && !n.isCollapsed(),
		Radius:      v.nodeRadii(n),
	}
	switch n.kind {
	case nodeRow:
		info.FlexDir = "row"
		info.MainAlign = devAlignName(n.mainAlign())
		info.CrossAlign = devAlignName(n.crossAlign())
	case nodeCol:
		info.FlexDir = "col"
		info.MainAlign = devAlignName(n.mainAlign())
		info.CrossAlign = devAlignName(n.crossAlign())
	case nodeZStack:
		info.FlexDir = "stack"
		info.MainAlign = devAlignName(n.mainAlign())
		info.CrossAlign = devAlignName(n.crossAlign())
	case nodeWrap, nodeGrid:
		info.MainAlign = devAlignName(n.mainAlign())
		info.CrossAlign = devAlignName(n.crossAlign())
	case nodeBox:
		if n.align != 0 {
			info.MainAlign = devAlignName(n.mainAlign())
			info.CrossAlign = devAlignName(n.crossAlign())
		}
	}
	if n.coldLayout != 0 && int(n.coldLayout) < len(v.coldLayouts) {
		cl := &v.coldLayouts[n.coldLayout]
		info.Pad = [4]float32{cl.pad.Top, cl.pad.Right, cl.pad.Bottom, cl.pad.Left}
		if n.kind == nodeRow {
			info.Gap = cl.gap[0]
		} else if n.kind == nodeCol {
			info.Gap = cl.gap[1]
		} else if cl.gap[0] != 0 {
			info.Gap = cl.gap[0]
		} else {
			info.Gap = cl.gap[1]
		}
		if n.layoutFlags&layoutFlagScroll != 0 && cl.scrollIdx != 0 && int(cl.scrollIdx) < len(v.coldScrolls) {
			if v.surf != nil {
				info.ScrollX, info.ScrollY = v.nodeScrollOffset(id)
			}
			cs := &v.coldScrolls[cl.scrollIdx]
			info.ScrollLayerID = uint32(cs.contentLayer)
			info.ContentW = cs.contentW
			info.ContentH = cs.contentH
		}
	}
	if n.coldLayer != 0 && int(n.coldLayer) < len(v.coldLayers) {
		clay := &v.coldLayers[n.coldLayer]
		switch clay.clip {
		case ClipRect:
			info.Clip = "rect"
		case ClipRounded:
			info.Clip = "rounded"
			if n.coldPaint != 0 && int(n.coldPaint) < len(v.coldPaints) && v.coldPaints[n.coldPaint].cornerStyle() == CornerContinuous {
				info.Clip = "squircle"
			}
		}
		op := clay.opacity
		if clay.op.handle != 0 && n.layer != 0 && v.surf != nil && v.surf.Scene() != nil {
			if desc, ok := v.surf.Scene().Layers().Get(n.layer); ok {
				op = desc.Opacity
			}
		}
		if op < 1 {
			info.Opacity = op
		}
	}
	if n.flags&nodeFlagHasBg != 0 {
		var premul [4]float32
		gotLive := false
		if n.coldPaint != 0 && int(n.coldPaint) < len(v.coldPaints) {
			bgRes := v.coldPaints[n.coldPaint].bgRes
			if bgRes != 0 && int(bgRes) < len(v.colorBinds) {
				if param := v.colorBinds[bgRes].param; param != 0 && v.surf != nil && v.surf.Scene() != nil {
					if entry, ok := v.surf.Scene().Params().Get(param); ok {
						premul = entry.Color
						gotLive = true
					}
				}
			}
		}
		if !gotLive {
			premul = unpackRGBA8Premul(n.bgRGBA)
		}
		info.BgHex = formatPremulHexRGBA(premul)
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		if int(ch) < len(v.nodes) && v.nodes[ch].isAlive() {
			info.ChildCount++
		}
	}
	if v.dev != nil && v.dev.scopeRebuilds != nil {
		sc := n.scope
		if n.ownedScope != 0 {
			sc = n.ownedScope
		}
		info.RebuildCount = v.dev.scopeRebuilds[sc]
	}
	if n.coldText != 0 && int(n.coldText) < len(v.coldTexts) {
		ct := &v.coldTexts[n.coldText]
		if ex := v.coldTextExtraOf(ct); ex != nil && ex.st != nil {
			info.Text = ex.st.Peek()
		} else {
			info.Text = ct.str
		}
	}
	if in := v.nodeInteractIf(id); in != nil && in.accessIdx != 0 && int(in.accessIdx) < len(v.accessNodes) {
		acc := &v.accessNodes[in.accessIdx].access
		if acc.Role != 0 {
			info.Role = fmt.Sprintf("role(%d)", acc.Role)
		}
		info.TestID = acc.TestID
		info.Label = acc.Label
	}
	if len(taskCounts) > 0 {
		info.ActiveTasks = taskCounts[id]
	}
	info.Callsite = v.nodeCallsite(id)
	return info
}

func (v *View) snapshotActiveTaskNodeCounts() map[NodeID]int {
	if v == nil {
		return nil
	}
	v.taskMu.Lock()
	defer v.taskMu.Unlock()
	if len(v.taskActiveRecs) == 0 {
		return nil
	}
	counts := make(map[NodeID]int, len(v.taskActiveRecs))
	for _, rec := range v.taskActiveRecs {
		nid := rec.nodeID
		if nid == 0 && rec.scopeID != 0 && int(rec.scopeID) < len(v.scopes) && v.scopes[rec.scopeID].alive {
			nid = v.scopes[rec.scopeID].node
		}
		if nid != 0 {
			counts[nid]++
		}
	}
	return counts
}

// ClearTaskHistory clears completed/canceled ui.Task history records.
func (dv DevView) ClearTaskHistory() {
	v := dv.v
	if v == nil {
		return
	}
	v.taskMu.Lock()
	v.taskHistory = v.taskHistory[:0]
	v.taskMu.Unlock()
}

// TasksSnapshot returns live and recent historical ui.Task executions and leak heuristics.
func (dv DevView) TasksSnapshot(historyLimit int) ctl.TasksResult {
	v := dv.v
	if v == nil {
		return ctl.TasksResult{}
	}
	now := time.Now().UnixNano()
	leakNS := int64(devTaskLeakThreshold)

	v.taskMu.Lock()
	res := ctl.TasksResult{
		ActiveCount:    v.activeTaskCount,
		TotalStarted:   v.taskStartedTot,
		TotalCompleted: v.taskDoneTot,
		TotalCanceled:  v.taskCancelTot,
		TotalRestarts:  v.taskRestartTot,
	}
	if len(v.taskActiveRecs) > 0 {
		res.Active = make([]ctl.TaskInfo, 0, len(v.taskActiveRecs))
		for _, rec := range v.taskActiveRecs {
			ti := buildDevTaskInfo(rec, now, leakNS)
			if ti.Status == "canceling" {
				res.CancelingCount++
			}
			if ti.LeakSuspect {
				res.LeakSuspects++
			}
			res.Active = append(res.Active, ti)
		}
	}
	if len(v.taskHistory) > 0 {
		res.History = make([]ctl.TaskInfo, 0, len(v.taskHistory))
		for i := len(v.taskHistory) - 1; i >= 0; i-- {
			rec := v.taskHistory[i]
			res.History = append(res.History, buildDevTaskInfo(&rec, now, leakNS))
			if historyLimit > 0 && len(res.History) >= historyLimit {
				break
			}
		}
	}
	v.taskMu.Unlock()

	if len(res.Active) > 1 {
		slices.SortFunc(res.Active, func(a, b ctl.TaskInfo) int {
			if c := cmp.Compare(a.StartedAtNS, b.StartedAtNS); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	v.enrichTaskInfos(res.Active)
	v.enrichTaskInfos(res.History)
	return res
}

func buildDevTaskInfo(rec *devTaskRecord, nowNS, leakNS int64) ctl.TaskInfo {
	endRef := nowNS
	if rec.endedAtNS != 0 {
		endRef = rec.endedAtNS
	}
	ti := ctl.TaskInfo{
		ID:           rec.id,
		ScopeID:      uint32(rec.scopeID),
		NodeID:       uint64(rec.nodeID),
		SlotKey:      rec.slotKey,
		Key:          rec.key,
		KeyType:      rec.keyType,
		Status:       rec.status,
		CancelReason: rec.cancelReason,
		StartedAtNS:  rec.startedAtNS,
		CanceledAtNS: rec.canceledAtNS,
		EndedAtNS:    rec.endedAtNS,
		Restarts:     rec.restarts,
		Callsite:     rec.callsite,
	}
	if rec.startedAtNS > 0 && endRef >= rec.startedAtNS {
		ms := float64(endRef-rec.startedAtNS) / float64(time.Millisecond)
		if rec.endedAtNS == 0 {
			ti.AgeMS = ms
		} else {
			ti.DurationMS = ms
		}
	}
	if rec.canceledAtNS > 0 && endRef >= rec.canceledAtNS {
		drainNS := endRef - rec.canceledAtNS
		ti.DrainMS = float64(drainNS) / float64(time.Millisecond)
		if rec.endedAtNS == 0 && drainNS >= leakNS {
			ti.LeakSuspect = true
		}
	}
	return ti
}

func (v *View) enrichTaskInfos(items []ctl.TaskInfo) {
	for i := range items {
		nid := NodeID(items[i].NodeID)
		if nid == 0 && items[i].ScopeID != 0 && int(items[i].ScopeID) < len(v.scopes) && v.scopes[items[i].ScopeID].alive {
			nid = v.scopes[items[i].ScopeID].node
			items[i].NodeID = uint64(nid)
		}
		if nid == 0 || int(nid) >= len(v.nodes) || !v.nodes[nid].isAlive() {
			continue
		}
		if in := v.nodeInteractIf(nid); in != nil && in.accessIdx != 0 && int(in.accessIdx) < len(v.accessNodes) {
			acc := &v.accessNodes[in.accessIdx].access
			items[i].TestID = acc.TestID
			items[i].Label = acc.Label
		}
	}
}

func devAlignName(a Align) string {
	switch a {
	case AlignStart:
		return "start"
	case AlignCenter:
		return "center"
	case AlignEnd:
		return "end"
	case AlignStretch:
		return "stretch"
	case AlignBaseline:
		return "baseline"
	case AlignSpaceBetween:
		return "space-between"
	case AlignSpaceAround:
		return "space-around"
	case AlignSpaceEvenly:
		return "space-evenly"
	default:
		return ""
	}
}

func formatPremulHexRGBA(premul [4]float32) string {
	a := clamp01(premul[3])
	if a <= 0 {
		return "#00000000"
	}
	r, g, b := clamp01(premul[0]), clamp01(premul[1]), clamp01(premul[2])
	if a < 1 {
		invA := 1.0 / a
		r = clamp01(r * invA)
		g = clamp01(g * invA)
		b = clamp01(b * invA)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x",
		uint8(math.Round(float64(r*255))),
		uint8(math.Round(float64(g*255))),
		uint8(math.Round(float64(b*255))),
		uint8(math.Round(float64(a*255))),
	)
}

func devNodeKindName(k nodeKind) string {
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

// Pick returns visible nodes intersecting DIP coordinate (x, y), ordered from
// deepest (topmost) node (using transform/clip-aware rt/hit first, then screen_bounds)
// to root, and highlights the topmost match on the surface.
func (dv DevView) Pick(x, y float32) []DevNodeInfo {
	v := dv.v
	if v == nil || v.detached.Load() || v.rootNode == 0 {
		return nil
	}
	var all []DevNodeInfo
	var taskCounts map[NodeID]int
	if v.ActiveTasks() > 0 {
		taskCounts = v.snapshotActiveTaskNodeCounts()
	}
	v.appendDevTreeDFS(v.rootNode, taskCounts, &all)

	byID := make(map[uint64]DevNodeInfo, len(all))
	for _, nd := range all {
		byID[uint64(nd.ID)] = nd
	}

	var hits []DevNodeInfo
	seen := make(map[NodeID]bool, 8)
	if v.surf != nil && v.surf.Hit() != nil {
		var planPtr *scene.FramePlan
		if sc := v.surf.Scene(); sc != nil {
			planPtr = sc.LastPlan()
		}
		var regions []hit.Region
		hitRegions := v.surf.Hit().HitTestAll(regions, planPtr, v.surf.DIPViewport(), x, y)
		for _, hr := range hitRegions {
			nid := NodeID(hr.NodeID)
			if nid == 0 || seen[nid] {
				continue
			}
			if nd, ok := byID[hr.NodeID]; ok && nd.Visible {
				hits = append(hits, nd)
				seen[nid] = true
			}
		}
	}

	for i := len(all) - 1; i >= 0; i-- {
		nd := all[i]
		if seen[nd.ID] || !nd.Visible || nd.Kind == "Scope" {
			continue
		}
		b := nd.ScreenBounds
		if b.W <= 0 || b.H <= 0 {
			b = nd.Bounds
		}
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		if float64(x) >= b.X && float64(x) <= b.X+b.W && float64(y) >= b.Y && float64(y) <= b.Y+b.H {
			hits = append(hits, nd)
			seen[nd.ID] = true
		}
	}
	if len(hits) > 0 {
		dv.Highlight(hits[0].ID)
	} else {
		dv.ClearHighlight()
	}
	return hits
}

// FocusState returns the active UI focus, router focus, text-input/IME, and modal barrier state.
func (dv DevView) FocusState() ctl.FocusStateResult {
	var res ctl.FocusStateResult
	v := dv.v
	if v == nil || v.detached.Load() {
		return res
	}
	res.FocusedNodeID = uint64(v.focusedNode)
	if v.surf != nil && v.surf.Router() != nil {
		res.RouterFocused = v.surf.Router().Focused()
		if m, ok := v.surf.Router().ActiveModal(); ok && m.ID != 0 {
			res.ModalStack = []uint64{m.ID}
		}
	}
	if v.focusedNode != 0 && int(v.focusedNode) < len(v.nodes) && v.nodes[v.focusedNode].isAlive() {
		info := v.buildDevNodeInfo(v.focusedNode)
		res.TestID = info.TestID
		res.Label = info.Label
		res.Kind = info.Kind
		res.Role = info.Role
		if in := v.nodeInteractIf(v.focusedNode); in != nil && in.hasTextInput {
			res.TextEditing = true
		}
		res.IMEActive = v.imeActive && v.imeNode == v.focusedNode
		b := toCtlRect(info.Bounds)
		res.Bounds = &b
		sb := toCtlRect(info.ScreenBounds)
		res.ScreenBounds = &sb
	}
	return res
}

// Highlight highlights id's resolved DIP bounds on the backing surface debug overlay.
func (dv DevView) Highlight(id NodeID) {
	v := dv.v
	if v == nil || v.detached.Load() || v.surf == nil {
		return
	}
	if v.dev == nil {
		v.dev = &viewDevState{}
	}
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		dv.ClearHighlight()
		return
	}
	v.dev.highlightID = id
	mode := probe.Default().Overlay()
	v.syncDevDebugOverlay(mode == probe.OverlayLayout || mode == probe.OverlayAll)
}

// ClearHighlight clears any dev highlight rectangle set via Highlight or Pick.
func (dv DevView) ClearHighlight() {
	v := dv.v
	if v == nil || v.detached.Load() || v.surf == nil || v.dev == nil {
		return
	}
	v.dev.highlightID = 0
	mode := probe.Default().Overlay()
	v.syncDevDebugOverlay(mode == probe.OverlayLayout || mode == probe.OverlayAll)
}

func (v *View) syncDevDebugOverlay(includeLayout bool) {
	if v == nil || v.surf == nil {
		return
	}
	var rects []engine.DebugRect
	if includeLayout && v.rootNode != 0 {
		for i := 1; i < len(v.nodes); i++ {
			n := &v.nodes[i]
			if !n.isAlive() || n.kind == nodeScope || !v.isNodeVisibleInTree(NodeID(i)) || n.isCollapsed() {
				continue
			}
			b, vis := v.nodeBoundsAndVisible(NodeID(i))
			if vis.W <= 0 || vis.H <= 0 {
				continue
			}
			rects = append(rects, engine.DebugRect{
				Rect:      b,
				Color:     HexA(0x6366F1A0).PackRGBA8(), // calm 1px indigo hairline, no fill wash on scroll
				FillColor: 0,
				Stroke:    1,
			})
		}
	}
	if v.dev != nil && v.dev.highlightID != 0 {
		id := v.dev.highlightID
		if int(id) < len(v.nodes) && v.nodes[id].isAlive() {
			b, _ := v.nodeBoundsAndVisible(id)
			if b.W > 0 && b.H > 0 {
				rects = append(rects, engine.DebugRect{
					Rect:      b,
					Color:     HexA(0x38BDF8E6).PackRGBA8(),
					FillColor: HexA(0x38BDF824).PackRGBA8(),
					Stroke:    1.5,
				})
			}
		}
	}
	v.surf.SetDebugRects(rects)
}

func handleCtlToken(args []string, rawArgs string) (any, error) {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "list", "get":
		devTokenMu.RLock()
		colors := make([]string, 0, len(devColorTokens))
		for k := range devColorTokens {
			colors = append(colors, k)
		}
		floats := make([]string, 0, len(devFloatTokens))
		for k := range devFloatTokens {
			floats = append(floats, k)
		}
		devTokenMu.RUnlock()
		slices.Sort(colors)
		slices.Sort(floats)
		return map[string]any{"colors": colors, "floats": floats}, nil

	case "set":
		if len(args) < 3 {
			return nil, errors.New("usage: token set <name> <hex-color|float>")
		}
		applied, err := applySingleDevToken(args[1], args[2])
		if err != nil {
			return nil, err
		}
		return map[string]any{"applied": applied}, nil

	case "apply":
		payload := rawArgs
		if idx := strings.IndexAny(payload, " \t"); idx >= 0 {
			payload = strings.TrimSpace(payload[idx+1:])
		} else {
			payload = ""
		}
		if payload == "" {
			return nil, errors.New("usage: token apply <json-object>")
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(payload), &m); err != nil {
			return nil, fmt.Errorf("invalid token JSON: %w", err)
		}
		total := 0
		for k, val := range m {
			switch tv := val.(type) {
			case string:
				n, err := applySingleDevToken(k, tv)
				if err == nil {
					total += n
				}
			case float64:
				if !math.IsNaN(tv) && !math.IsInf(tv, 0) {
					total += applyFloatDevToken(k, float32(tv))
				}
			}
		}
		return map[string]any{"applied": total}, nil

	default:
		return nil, fmt.Errorf("unknown token subcommand %q", sub)
	}
}

func applySingleDevToken(name, val string) (int, error) {
	devTokenMu.RLock()
	hasColor := len(devColorTokens[name]) > 0
	hasFloat := len(devFloatTokens[name]) > 0
	devTokenMu.RUnlock()

	if c, ok := ParseHexColor(val); ok && hasColor {
		devTokenMu.RLock()
		list := append([]devTokenEntry(nil), devColorTokens[name]...)
		devTokenMu.RUnlock()
		for _, e := range list {
			e.colorState.Set(c)
		}
		return len(list), nil
	}
	if f, err := strconv.ParseFloat(val, 32); err == nil && hasFloat {
		return applyFloatDevToken(name, float32(f)), nil
	}
	if !hasColor && !hasFloat {
		return 0, fmt.Errorf("unknown dev token %q", name)
	}
	return 0, fmt.Errorf("invalid value %q for token %q", val, name)
}

func applyFloatDevToken(name string, val float32) int {
	devTokenMu.RLock()
	list := append([]devTokenEntry(nil), devFloatTokens[name]...)
	devTokenMu.RUnlock()
	for _, e := range list {
		e.floatState.Set(val)
	}
	return len(list)
}
