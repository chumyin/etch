package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

var (
	parityAuditorMu sync.RWMutex
	parityAuditorFn func(v *View, maxDelta float64) error
)

// SetParityAuditor installs an optional custom Reference Oracle vs GPU parity hook.
func SetParityAuditor(fn func(v *View, maxDelta float64) error) {
	parityAuditorMu.Lock()
	parityAuditorFn = fn
	parityAuditorMu.Unlock()
}

func (v *View) attachDevControl() {
	if v == nil || v.dev == nil || v.detached.Load() || v.opts.DisableDevControl || ctl.Active() == nil {
		return
	}
	d := v.dev
	d.mu.Lock()
	if d.ctlAttached.Load() {
		d.mu.Unlock()
		return
	}
	d.ctlAttached.Store(true)
	d.mu.Unlock()

	unsubs := []func(){
		ctl.RegisterCommand("tree", func(_ []string) (any, error) {
			return v.runOnViewThread(func() (any, error) {
				return v.Dev().TreeSnapshot(), nil
			})
		}),
		ctl.RegisterCommand("pick", func(args []string) (any, error) {
			if len(args) < 2 {
				return nil, errors.New("usage: pick <x> <y>")
			}
			x, err := strconv.ParseFloat(args[0], 32)
			if err != nil {
				return nil, fmt.Errorf("invalid x %q: %w", args[0], err)
			}
			y, err := strconv.ParseFloat(args[1], 32)
			if err != nil {
				return nil, fmt.Errorf("invalid y %q: %w", args[1], err)
			}
			return v.runOnViewThread(func() (any, error) {
				id, ok := v.Dev().Pick(float32(x), float32(y))
				var info *DevNodeInfo
				if ok {
					inf := v.buildDevNodeInfo(id)
					info = &inf
				}
				return map[string]any{"hit": ok, "node_id": id, "node": info}, nil
			})
		}),
		ctl.RegisterCommand("highlight", func(args []string) (any, error) {
			if len(args) == 0 || strings.EqualFold(args[0], "off") || strings.EqualFold(args[0], "clear") {
				return v.runOnViewThread(func() (any, error) {
					v.Dev().ClearHighlight()
					return map[string]any{"highlighted": 0}, nil
				})
			}
			id, err := strconv.ParseUint(args[0], 10, 32)
			if err != nil {
				return nil, fmt.Errorf("invalid node id %q: %w", args[0], err)
			}
			return v.runOnViewThread(func() (any, error) {
				v.Dev().Highlight(NodeID(id))
				return map[string]any{"highlighted": id}, nil
			})
		}),
		ctl.RegisterCommand(ctl.CmdAudit, func(args []string) (any, error) {
			sub := "all"
			if len(args) > 0 {
				sub = strings.ToLower(args[0])
			}
			return v.runOnViewThread(func() (any, error) {
				switch sub {
				case "layout":
					return v.Dev().AuditLayout(), nil
				case "idle":
					return v.Dev().AuditIdle(), nil
				case "parity":
					err := v.Dev().AuditParity(2)
					res := ctl.AuditParityResult{
						OK:      err == nil,
						Backend: "software",
					}
					if v.surf != nil {
						vp := v.surf.DIPViewport()
						res.Viewport = [2]int{int(vp.W), int(vp.H)}
						res.Scale = v.surf.Scale()
					}
					if err != nil {
						res.Note = err.Error()
					}
					return res, nil
				case "all":
					l := v.Dev().AuditLayout()
					id := v.Dev().AuditIdle()
					return ctl.AuditAllResult{Layout: &l, Idle: &id}, nil
				default:
					return nil, fmt.Errorf("unknown audit subcommand %q (usage: audit <layout|idle|parity|all>)", sub)
				}
			})
		}),
		ctl.RegisterCommand(ctl.CmdTasks, func(args []string) (any, error) {
			limit := 0
			for i := 0; i < len(args); i++ {
				a := args[i]
				if strings.EqualFold(a, "clear") {
					return v.runOnViewThread(func() (any, error) {
						v.Dev().ClearTaskHistory()
						return v.Dev().TasksSnapshot(0), nil
					})
				}
				if val, ok := strings.CutPrefix(a, "--limit="); ok {
					n, err := strconv.Atoi(val)
					if err != nil || n < 0 {
						return nil, fmt.Errorf("invalid --limit %q", val)
					}
					limit = n
					continue
				}
				if a == "--limit" {
					if i+1 >= len(args) {
						return nil, errors.New("--limit requires a value")
					}
					i++
					n, err := strconv.Atoi(args[i])
					if err != nil || n < 0 {
						return nil, fmt.Errorf("invalid --limit %q", args[i])
					}
					limit = n
					continue
				}
				n, err := strconv.Atoi(a)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("invalid tasks arg %q", a)
				}
				limit = n
			}
			return v.runOnViewThread(func() (any, error) {
				return v.Dev().TasksSnapshot(limit), nil
			})
		}),
		ctl.RegisterRawCommand(ctl.CmdNode, func(args []string, rawArgs string) (any, error) {
			return v.handleCtlNode(args, rawArgs)
		}),
		ctl.RegisterCommand(ctl.CmdCallsites, func(args []string) (any, error) {
			op := "status"
			if len(args) > 0 {
				op = strings.ToLower(args[0])
			}
			return v.runOnViewThread(func() (any, error) {
				switch op {
				case "on", "enable", "true", "1":
					v.Dev().SetCallsites(true)
				case "off", "disable", "false", "0":
					v.Dev().SetCallsites(false)
				case "status", "get":
				default:
					return nil, fmt.Errorf("unknown callsites op %q (usage: callsites [on|off|status])", op)
				}
				return map[string]bool{"enabled": v.Dev().CallsitesEnabled()}, nil
			})
		}),
		ctl.RegisterCommand(ctl.CmdWarnings, func(args []string) (any, error) {
			if len(args) > 0 && strings.EqualFold(args[0], "clear") {
				return v.runOnViewThread(func() (any, error) {
					v.Dev().ClearDiagnostics()
					return v.Dev().WarningsSnapshot(), nil
				})
			}
			return v.runOnViewThread(func() (any, error) {
				return v.Dev().WarningsSnapshot(), nil
			})
		}),
		ctl.RegisterCommand(ctl.CmdFocus, func(_ []string) (any, error) {
			return v.runOnViewThread(func() (any, error) {
				return v.Dev().FocusState(), nil
			})
		}),
		ctl.RegisterNodeBoundsLookup(func(id uint64) (ctl.Rect, bool, error) {
			type boundsRes struct {
				rect ctl.Rect
				ok   bool
			}
			out, err := v.runOnViewThread(func() (any, error) {
				nid := NodeID(id)
				if !v.nodeAlive(nid) {
					return boundsRes{}, nil
				}
				sb, _ := v.nodeBoundsAndVisible(nid)
				return boundsRes{
					rect: ctl.Rect{X: float32(sb.X), Y: float32(sb.Y), W: float32(sb.W), H: float32(sb.H)},
					ok:   true,
				}, nil
			})
			if err != nil {
				return ctl.Rect{}, false, err
			}
			res, _ := out.(boundsRes)
			return res.rect, res.ok, nil
		}),
		ctl.RegisterNodeTargetLookup(func(q ctl.NodeTargetQuery) (ctl.NodeTargetMatch, bool, error) {
			type targetRes struct {
				match ctl.NodeTargetMatch
				ok    bool
			}
			out, err := v.runOnViewThread(func() (any, error) {
				toMatch := func(nd DevNodeInfo) ctl.NodeTargetMatch {
					return ctl.NodeTargetMatch{
						NodeID:       uint64(nd.ID),
						TestID:       nd.TestID,
						Label:        nd.Label,
						Text:         nd.Text,
						Bounds:       toCtlRect(nd.Bounds),
						ScreenBounds: toCtlRect(nd.ScreenBounds),
					}
				}
				if q.NodeID != 0 {
					nid := NodeID(q.NodeID)
					if v.nodeAlive(nid) {
						return targetRes{match: toMatch(v.buildDevNodeInfo(nid)), ok: true}, nil
					}
					return targetRes{}, nil
				}
				snap := v.Dev().TreeSnapshot()
				var fallback *DevNodeInfo
				textQ := strings.ToLower(strings.TrimSpace(q.Text))
				labelQ := strings.ToLower(strings.TrimSpace(q.Label))
				for i := len(snap) - 1; i >= 0; i-- {
					nd := &snap[i]
					if !nd.Visible || nd.Kind == "Scope" {
						continue
					}
					if q.TestID != "" && nd.TestID == q.TestID {
						return targetRes{match: toMatch(*nd), ok: true}, nil
					}
					if labelQ != "" && strings.EqualFold(strings.TrimSpace(nd.Label), labelQ) {
						return targetRes{match: toMatch(*nd), ok: true}, nil
					}
					if textQ != "" && (strings.EqualFold(strings.TrimSpace(nd.Text), textQ) || strings.EqualFold(strings.TrimSpace(nd.Label), textQ)) {
						return targetRes{match: toMatch(*nd), ok: true}, nil
					}
					if fallback == nil {
						if labelQ != "" && strings.Contains(strings.ToLower(nd.Label), labelQ) {
							cp := *nd
							fallback = &cp
						} else if textQ != "" && (strings.Contains(strings.ToLower(nd.Text), textQ) || strings.Contains(strings.ToLower(nd.Label), textQ)) {
							cp := *nd
							fallback = &cp
						}
					}
				}
				if fallback != nil {
					return targetRes{match: toMatch(*fallback), ok: true}, nil
				}
				return targetRes{}, nil
			})
			if err != nil {
				return ctl.NodeTargetMatch{}, false, err
			}
			res, _ := out.(targetRes)
			return res.match, res.ok, nil
		}),
		ctl.RegisterArenaStatsLookup(func() (uint32, uint32, uint32, uint64, bool) {
			type arenaRes struct {
				nodeCap, nodeLive, textCap uint32
				bytes                      uint64
				ok                         bool
			}
			out, err := v.runOnViewThread(func() (any, error) {
				st := v.Dev().ArenaStats()
				return arenaRes{
					nodeCap:  uint32(len(v.headers.pages) * arenaPageSize),
					nodeLive: uint32(max(st.LiveNodes, 0)),
					textCap:  uint32(v.textPool.n),
					bytes:    uint64(max(st.TotalBytes, 0)),
					ok:       true,
				}, nil
			})
			if err != nil {
				return 0, 0, 0, 0, false
			}
			res, _ := out.(arenaRes)
			return res.nodeCap, res.nodeLive, res.textCap, res.bytes, res.ok
		}),
		ctl.RegisterScopeMetaLookup(func(scopeID uint32) (ctl.ScopeMeta, bool) {
			if scopeID == 0 || v.dev == nil {
				return ctl.ScopeMeta{}, false
			}
			v.dev.scopeMetaMu.RLock()
			meta, ok := v.dev.scopeMeta[ScopeID(scopeID)]
			v.dev.scopeMetaMu.RUnlock()
			if ok {
				return meta, true
			}
			if scopeID == 1 {
				return ctl.ScopeMeta{ScopeID: 1, Label: "root"}, true
			}
			return ctl.ScopeMeta{}, false
		}),
	}

	d.mu.Lock()
	if v.detached.Load() {
		d.mu.Unlock()
		for _, fn := range unsubs {
			fn()
		}
		return
	}
	d.unsubs = append(d.unsubs, unsubs...)
	d.mu.Unlock()
}

func (v *View) detachDev() {
	if v == nil || v.dev == nil {
		return
	}
	d := v.dev
	d.mu.Lock()
	unsubs := append([]func(){}, d.unsubs...)
	d.unsubs = nil
	d.ctlAttached.Store(false)
	d.overrides = nil
	d.hasOverrides.Store(false)
	d.mu.Unlock()
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
}

func (v *View) devCallsiteSafe(id NodeID) string {
	if v == nil || v.dev == nil || !v.dev.hasCallsites.Load() {
		return ""
	}
	v.dev.mu.Lock()
	loc := v.dev.callsites[id]
	v.dev.mu.Unlock()
	return loc
}

func (v *View) runOnViewThread(fn func() (any, error)) (any, error) {
	if v == nil || v.detached.Load() {
		return nil, errors.New("ui: view detached")
	}
	if v.surf == nil || !v.surf.HasConn() {
		if v.dev != nil {
			v.dev.headlessCtlMu.Lock()
			defer v.dev.headlessCtlMu.Unlock()
		}
		if v.detached.Load() {
			return nil, errors.New("ui: view detached")
		}
		return fn()
	}
	type res struct {
		v   any
		err error
	}
	ch := make(chan res, 1)
	v.surf.Post(func() {
		if v.detached.Load() {
			ch <- res{err: errors.New("ui: view detached")}
			return
		}
		out, err := fn()
		ch <- res{v: out, err: err}
	})
	select {
	case out := <-ch:
		return out.v, out.err
	case <-time.After(1500 * time.Millisecond):
		return nil, errors.New("ui: view thread request timed out")
	}
}

func toCtlRect(r geom.RectF) ctl.Rect {
	return ctl.Rect{X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H)}
}

// WarningsSnapshot converts View.Dev().Diagnostics() into ctl.DevWarningsResult.
func (dv DevView) WarningsSnapshot() ctl.DevWarningsResult {
	diag := dv.Diagnostics()
	out := ctl.DevWarningsResult{Total: uint64(len(diag.Warnings))}
	for _, w := range diag.Warnings {
		out.Warnings = append(out.Warnings, ctl.DevDiagnostic{
			Code:     w.Kind,
			Severity: w.Severity,
			Message:  w.Message,
			Hint:     w.Suggestion,
			NodeID:   uint64(w.NodeID),
			ScopeID:  uint32(w.ScopeID),
			Callsite: w.Callsite,
			Count:    1,
		})
	}
	return out
}

// AuditLayout inspects the live UI tree for zero-size interactive boxes, NaN/negative geometry,
// parent overflow (unclipped non-scroll containers), and clipped-to-empty visible boxes.
func (dv DevView) AuditLayout() ctl.AuditLayoutResult {
	v := dv.v
	if v == nil || v.detached.Load() || v.rootNode == 0 {
		return ctl.AuditLayoutResult{}
	}
	var res ctl.AuditLayoutResult
	for i := 1; i < v.nodeLen(); i++ {
		id := NodeID(i)
		h := v.hdr(id)
		if !h.isAlive() {
			continue
		}
		res.NodeCount++
		if h.Flags&(nodeFlagHidden|nodeFlagCollapsed|nodeFlagDeferredLayout) != 0 {
			continue
		}
		ancestorHidden := false
		for p := h.Parent; p != 0 && v.nodeAlive(p); p = v.hdr(p).Parent {
			if v.hdr(p).Flags&(nodeFlagHidden|nodeFlagCollapsed|nodeFlagDeferredLayout) != 0 {
				ancestorHidden = true
				break
			}
		}
		if ancestorHidden {
			continue
		}
		b, vis := v.nodeBoundsAndVisible(id)
		if math.IsNaN(b.X) || math.IsNaN(b.Y) || math.IsNaN(b.W) || math.IsNaN(b.H) || b.W < 0 || b.H < 0 {
			info := v.buildDevNodeInfo(id)
			res.Issues = append(res.Issues, ctl.LayoutIssue{
				Kind:     "invalid_bounds",
				NodeID:   uint64(id),
				TestID:   info.TestID,
				Label:    info.Label,
				Detail:   fmt.Sprintf("invalid bounds %.1fx%.1f at (%.1f,%.1f)", b.W, b.H, b.X, b.Y),
				Bounds:   toCtlRect(b),
				Callsite: info.Callsite,
			})
			continue
		}
		in := v.nodeInteractIf(id)
		if (b.W <= 0 || b.H <= 0) && in != nil && h.Kind != nodeScope && h.Kind != nodeSpacer {
			info := v.buildDevNodeInfo(id)
			res.Issues = append(res.Issues, ctl.LayoutIssue{
				Kind:     "zero_size",
				NodeID:   uint64(id),
				TestID:   info.TestID,
				Label:    info.Label,
				Detail:   fmt.Sprintf("interactive %s collapsed to %.1fx%.1f", info.Kind, b.W, b.H),
				Bounds:   toCtlRect(b),
				Callsite: info.Callsite,
			})
			continue
		}
		if h.Parent != 0 && v.nodeAlive(h.Parent) && h.Flags&(nodeFlagPortal|nodeFlagFloat) == 0 {
			ph := v.hdr(h.Parent)
			ps := v.sty(h.Parent)
			pb, _ := v.nodeBoundsAndVisible(h.Parent)
			if ph.ClipMode == ClipNone && !ps.HasScroll && pb.W > 0 && pb.H > 0 && b.W > 0 && b.H > 0 {
				const eps = 1.5
				if b.X < pb.X-eps || b.Y < pb.Y-eps || b.X+b.W > pb.X+pb.W+eps || b.Y+b.H > pb.Y+pb.H+eps {
					info := v.buildDevNodeInfo(id)
					res.Issues = append(res.Issues, ctl.LayoutIssue{
						Kind:         "parent_overflow",
						NodeID:       uint64(id),
						TestID:       info.TestID,
						Label:        info.Label,
						Detail:       fmt.Sprintf("child exceeds unclipped parent by >1.5dp"),
						Bounds:       toCtlRect(b),
						ParentBounds: toCtlRect(pb),
						Callsite:     info.Callsite,
					})
				}
			}
		}
		if b.W > 0 && b.H > 0 && (vis.W <= 0 || vis.H <= 0) && in != nil && h.Kind != nodeScope {
			// Skip children inside scroll containers where offscreen scroll items naturally clip out.
			insideScroll := false
			for p := h.Parent; p != 0 && v.nodeAlive(p); p = v.hdr(p).Parent {
				if v.sty(p).HasScroll {
					insideScroll = true
					break
				}
			}
			if !insideScroll {
				info := v.buildDevNodeInfo(id)
				res.Issues = append(res.Issues, ctl.LayoutIssue{
					Kind:     "clipped_empty",
					NodeID:   uint64(id),
					TestID:   info.TestID,
					Label:    info.Label,
					Detail:   "visible interactive node completely clipped out of viewport",
					Bounds:   toCtlRect(b),
					Callsite: info.Callsite,
				})
			}
		}
	}
	return res
}

// AuditIdle reports active channels, hover leases, pending scopes, active tasks, and timers blocking idle settle.
func (dv DevView) AuditIdle() ctl.AuditIdleResult {
	v := dv.v
	if v == nil || v.detached.Load() {
		return ctl.AuditIdleResult{Idle: true}
	}
	var out ctl.AuditIdleResult
	if v.surf != nil && v.surf.ChannelBank() != nil {
		b := v.surf.ChannelBank()
		out.ActiveChannels = b.ActiveChannelCount
		out.ActiveHoverLeases = b.ActiveHoverLeases
		if b.ActiveChannelCount > 0 {
			out.Blockers = append(out.Blockers, ctl.IdleBlocker{
				Kind:   "channels",
				ID:     fmt.Sprintf("%d", b.ActiveChannelCount),
				Detail: "active motion/scroll channels stepping",
			})
		}
		if b.ActiveHoverLeases > 0 {
			out.Blockers = append(out.Blockers, ctl.IdleBlocker{
				Kind:   "hover_leases",
				ID:     fmt.Sprintf("%d", b.ActiveHoverLeases),
				Detail: "active GPU hover lease springs",
			})
		}
	}
	pendingScopes := 0
	for i := 1; i < len(v.scopes); i++ {
		if v.scopes[i].alive && v.scopes[i].dirty {
			pendingScopes++
		}
	}
	out.PendingScopes = pendingScopes
	if pendingScopes > 0 {
		out.Blockers = append(out.Blockers, ctl.IdleBlocker{
			Kind:   "dirty_scopes",
			ID:     fmt.Sprintf("%d", pendingScopes),
			Detail: "scopes waiting for rebuild",
		})
	}
	out.ActiveTasks = int(v.activeTasks.Load())
	if out.ActiveTasks > 0 {
		out.Blockers = append(out.Blockers, ctl.IdleBlocker{
			Kind:   "tasks",
			ID:     fmt.Sprintf("%d", out.ActiveTasks),
			Detail: "running ui.Task goroutines",
		})
	}
	v.timersMu.Lock()
	activeTimers := 0
	for _, tm := range v.timerHeap {
		if tm != nil && !tm.disposed && (!tm.oneShot || !tm.fired) {
			activeTimers++
		}
	}
	v.timersMu.Unlock()
	out.ActiveTimers = activeTimers
	if activeTimers > 0 {
		out.Blockers = append(out.Blockers, ctl.IdleBlocker{
			Kind:   "timers",
			ID:     fmt.Sprintf("%d", activeTimers),
			Detail: "armed UI timers",
		})
	}
	out.Idle = len(out.Blockers) == 0 && !v.needsBuild.Load() && !v.needsLayout.Load()
	return out
}

func (v *View) recordTaskStart(id uint64, meta taskLaunchMeta) {
	if v == nil || v.dev == nil || !meta.tracked {
		return
	}
	d := v.dev
	if !d.enabled.Load() && !d.ctlAttached.Load() && ctl.Active() == nil {
		return
	}
	d.tasksMu.Lock()
	if d.tasks == nil {
		d.tasks = make(map[uint64]*devTaskRecord, 8)
	}
	rec := &devTaskRecord{
		id:          id,
		scopeID:     uint64(meta.scopeID),
		nodeID:      uint64(meta.nodeID),
		slotKey:     meta.slotKey,
		key:         meta.key,
		keyType:     meta.keyType,
		callsite:    meta.callsite,
		restarts:    meta.restarts,
		startedAtNS: time.Now().UnixNano(),
		running:     true,
	}
	d.tasks[id] = rec
	d.taskOrder = append(d.taskOrder, id)
	if len(d.taskOrder) > 256 {
		old := d.taskOrder[0]
		d.taskOrder = d.taskOrder[1:]
		delete(d.tasks, old)
	}
	d.tasksMu.Unlock()
}

func (v *View) recordTaskEnd(id uint64, reason string) {
	if v == nil || v.dev == nil || id == 0 {
		return
	}
	d := v.dev
	d.tasksMu.Lock()
	if rec := d.tasks[id]; rec != nil && rec.running {
		rec.running = false
		rec.endedAtNS = time.Now().UnixNano()
		rec.endReason = reason
	}
	d.tasksMu.Unlock()
}

func (v *View) activeTaskCountForScope(sc ScopeID) int {
	if v == nil || v.dev == nil || sc == 0 {
		return 0
	}
	d := v.dev
	d.tasksMu.Lock()
	defer d.tasksMu.Unlock()
	cnt := 0
	for _, r := range d.tasks {
		if r.running && r.scopeID == uint64(sc) {
			cnt++
		}
	}
	return cnt
}

// ClearTaskHistory deletes completed task records from v.Dev().
func (dv DevView) ClearTaskHistory() {
	if dv.v == nil || dv.v.dev == nil {
		return
	}
	d := dv.v.dev
	d.tasksMu.Lock()
	kept := d.taskOrder[:0]
	for _, id := range d.taskOrder {
		if rec := d.tasks[id]; rec != nil && rec.running {
			kept = append(kept, id)
		} else {
			delete(d.tasks, id)
		}
	}
	d.taskOrder = kept
	d.tasksMu.Unlock()
}

// TasksSnapshot returns active and historical scope-bound ui.Task records.
func (dv DevView) TasksSnapshot(limit int) ctl.TasksResult {
	v := dv.v
	if v == nil || v.dev == nil {
		return ctl.TasksResult{}
	}
	d := v.dev
	d.tasksMu.Lock()
	defer d.tasksMu.Unlock()
	var out ctl.TasksResult
	nowNS := time.Now().UnixNano()
	for _, id := range d.taskOrder {
		r := d.tasks[id]
		if r == nil {
			continue
		}
		out.TotalStarted++
		out.TotalRestarts += uint64(r.restarts)
		durNS := nowNS - r.startedAtNS
		if !r.running && r.endedAtNS > r.startedAtNS {
			durNS = r.endedAtNS - r.startedAtNS
		}
		status := "running"
		if !r.running {
			if r.endReason == "completed" || r.endReason == "" {
				status = "completed"
				out.TotalCompleted++
			} else {
				status = "canceled"
				out.TotalCanceled++
			}
		} else {
			out.ActiveCount++
		}
		ti := ctl.TaskInfo{
			ID:           r.id,
			ScopeID:      uint32(r.scopeID),
			NodeID:       r.nodeID,
			SlotKey:      r.slotKey,
			Key:          r.key,
			KeyType:      r.keyType,
			Status:       status,
			CancelReason: r.endReason,
			StartedAtNS:  r.startedAtNS,
			EndedAtNS:    r.endedAtNS,
			DurationMS:   float64(max(durNS, 0)) / 1e6,
			Restarts:     r.restarts,
			Callsite:     r.callsite,
		}
		if r.running {
			ti.AgeMS = ti.DurationMS
			out.Active = append(out.Active, ti)
		} else {
			out.History = append(out.History, ti)
		}
	}
	if limit > 0 && len(out.History) > limit {
		out.History = out.History[len(out.History)-limit:]
	}
	return out
}

// FocusState returns detailed focus & IME state for `etch ctl focus`.
func (dv DevView) FocusState() ctl.FocusStateResult {
	v := dv.v
	if v == nil || v.detached.Load() {
		return ctl.FocusStateResult{}
	}
	var routerFocused uint64
	if v.surf != nil && v.surf.Router() != nil {
		routerFocused = v.surf.Router().Focused()
	}
	out := ctl.FocusStateResult{
		FocusedNodeID: uint64(v.focusedNode),
		RouterFocused: routerFocused,
		IMEActive:     v.imeActive,
	}
	if v.focusedNode != 0 && v.nodeAlive(v.focusedNode) {
		info := v.buildDevNodeInfo(v.focusedNode)
		out.TestID = info.TestID
		out.Label = info.Label
		out.Kind = info.Kind
		out.Role = info.RoleName
		r := toCtlRect(info.Bounds)
		sb := toCtlRect(info.ScreenBounds)
		out.Bounds = &r
		out.ScreenBounds = &sb
		if ti, ok := v.textInputs[v.focusedNode]; ok && ti.Client != nil {
			out.TextEditing = true
		}
	}
	return out
}

func (v *View) applyOverrideToNode(id NodeID, ov *devNodeOverride) {
	if !v.nodeAlive(id) || ov == nil {
		return
	}
	st, vis, hdr := v.sty(id), v.vis(id), v.hdr(id)
	if !ov.origSaved {
		ov.origW, ov.origH = st.W, st.H
		ov.origPad = st.Pad
		ov.origGapRow, ov.origGapCol = st.GapRow, st.GapCol
		ov.origHasBg, ov.origBg = vis.HasBg, vis.BgRGBA
		ov.origHasOp, ov.origOp = vis.HasOpacity, vis.Opacity
		ov.origRadii = vis.Radii
		ov.origHidden = hdr.Flags&nodeFlagHidden != 0
		ov.origSaved = true
	}
	p := ov.patch
	if p.W != nil {
		st.W = Px(max(*p.W, 0))
	} else {
		st.W = ov.origW
	}
	if p.H != nil {
		st.H = Px(max(*p.H, 0))
	} else {
		st.H = ov.origH
	}
	if p.Pad != nil {
		st.Pad = Edge{Top: (*p.Pad)[0], Right: (*p.Pad)[1], Bottom: (*p.Pad)[2], Left: (*p.Pad)[3]}
	} else {
		st.Pad = ov.origPad
	}
	if p.Gap != nil {
		st.GapRow = *p.Gap
		st.GapCol = *p.Gap
	} else {
		st.GapRow = ov.origGapRow
		st.GapCol = ov.origGapCol
	}
	if p.Bg != nil {
		if col, ok := ParseHexColor(*p.Bg); ok {
			vis.BgRGBA = col.Premul()
			vis.HasBg = true
		}
	} else {
		vis.HasBg = ov.origHasBg
		vis.BgRGBA = ov.origBg
	}
	if p.Opacity != nil {
		vis.Opacity = clamp01(*p.Opacity)
		vis.HasOpacity = true
	} else {
		vis.HasOpacity = ov.origHasOp
		vis.Opacity = ov.origOp
	}
	if p.Radius != nil {
		r := max(*p.Radius, 0)
		vis.Radii = [4]float32{r, r, r, r}
	} else {
		vis.Radii = ov.origRadii
	}
	if p.Hidden != nil {
		if *p.Hidden {
			hdr.Flags |= nodeFlagHidden
		} else {
			hdr.Flags &^= nodeFlagHidden
		}
	} else if ov.origHidden {
		hdr.Flags |= nodeFlagHidden
	} else {
		hdr.Flags &^= nodeFlagHidden
	}
}

func (v *View) applyDevOverridesBeforeLayout() {
	if v == nil || v.dev == nil || !v.dev.hasOverrides.Load() {
		return
	}
	for id, ov := range v.dev.overrides {
		if v.nodeAlive(id) {
			v.applyOverrideToNode(id, ov)
		} else {
			delete(v.dev.overrides, id)
		}
	}
	v.dev.hasOverrides.Store(len(v.dev.overrides) > 0)
}

// SetNodeOverride applies a non-destructive transient layout/visual override onto nodeID.
func (dv DevView) SetNodeOverride(id NodeID, patch ctl.NodeOverridePatch) error {
	v := dv.v
	if v == nil || !v.nodeAlive(id) {
		return fmt.Errorf("node #%d not found", id)
	}
	if patch.Bg != nil {
		if _, ok := ParseHexColor(*patch.Bg); !ok {
			return fmt.Errorf("invalid hex color %q", *patch.Bg)
		}
	}
	if v.dev == nil {
		v.attachDev()
	}
	if v.dev.overrides == nil {
		v.dev.overrides = make(map[NodeID]*devNodeOverride, 8)
	}
	patch.NodeID = uint64(id)
	ov := v.dev.overrides[id]
	if ov == nil {
		ov = &devNodeOverride{patch: patch}
		v.dev.overrides[id] = ov
	} else {
		if patch.Bg != nil {
			ov.patch.Bg = patch.Bg
		}
		if patch.Opacity != nil {
			ov.patch.Opacity = patch.Opacity
		}
		if patch.Pad != nil {
			ov.patch.Pad = patch.Pad
		}
		if patch.Gap != nil {
			ov.patch.Gap = patch.Gap
		}
		if patch.W != nil {
			ov.patch.W = patch.W
		}
		if patch.H != nil {
			ov.patch.H = patch.H
		}
		if patch.Radius != nil {
			ov.patch.Radius = patch.Radius
		}
		if patch.Hidden != nil {
			ov.patch.Hidden = patch.Hidden
		}
	}
	v.dev.hasOverrides.Store(true)
	v.applyOverrideToNode(id, ov)
	v.markNodeDirty(id, nodeDirtyLayout|nodeDirtySubtreeEmit)
	v.RebuildFrame()
	return nil
}

// ClearNodeOverride reverts any transient override on nodeID.
func (dv DevView) ClearNodeOverride(id NodeID) {
	v := dv.v
	if v == nil || v.dev == nil || v.dev.overrides == nil {
		return
	}
	ov := v.dev.overrides[id]
	if ov == nil {
		return
	}
	ov.patch = ctl.NodeOverridePatch{NodeID: uint64(id)}
	v.applyOverrideToNode(id, ov)
	delete(v.dev.overrides, id)
	v.dev.hasOverrides.Store(len(v.dev.overrides) > 0)
	if v.nodeAlive(id) {
		v.markNodeDirty(id, nodeDirtyLayout|nodeDirtySubtreeEmit)
	}
	v.RebuildFrame()
}

// ClearAllOverrides reverts all transient node overrides on View.
func (dv DevView) ClearAllOverrides() {
	v := dv.v
	if v == nil || v.dev == nil || len(v.dev.overrides) == 0 {
		return
	}
	for id, ov := range v.dev.overrides {
		ov.patch = ctl.NodeOverridePatch{NodeID: uint64(id)}
		v.applyOverrideToNode(id, ov)
		if v.nodeAlive(id) {
			v.markNodeDirty(id, nodeDirtyLayout|nodeDirtySubtreeEmit)
		}
	}
	clear(v.dev.overrides)
	v.dev.hasOverrides.Store(false)
	v.RebuildFrame()
}

func (dv DevView) overridesResult(snippet string) ctl.NodeOverrideResult {
	res := ctl.NodeOverrideResult{GoSnippet: snippet}
	if dv.v != nil && dv.v.dev != nil {
		for _, ov := range dv.v.dev.overrides {
			res.Active = append(res.Active, ov.patch)
		}
	}
	return res
}

func (v *View) handleCtlNode(args []string, rawArgs string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: node <get <id>|override <json/kv>|reset <id>|clear>")
	}
	sub := strings.ToLower(args[0])
	switch sub {
	case "get", "inspect":
		if len(args) < 2 {
			return nil, errors.New("usage: node get <id>")
		}
		id, err := strconv.ParseUint(args[1], 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid node id %q: %w", args[1], err)
		}
		return v.runOnViewThread(func() (any, error) {
			nid := NodeID(id)
			if !v.nodeAlive(nid) {
				return nil, fmt.Errorf("node #%d not found", id)
			}
			return v.buildDevNodeInfo(nid), nil
		})
	case "clear":
		return v.runOnViewThread(func() (any, error) {
			v.Dev().ClearAllOverrides()
			return v.Dev().overridesResult(""), nil
		})
	case "reset":
		if len(args) < 2 {
			return nil, errors.New("usage: node reset <id>")
		}
		id, err := strconv.ParseUint(args[1], 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid node id %q: %w", args[1], err)
		}
		return v.runOnViewThread(func() (any, error) {
			v.Dev().ClearNodeOverride(NodeID(id))
			return v.Dev().overridesResult(""), nil
		})
	case "override":
		rest := strings.TrimSpace(rawArgs)
		if idx := strings.IndexAny(rest, " \t"); idx >= 0 {
			rest = strings.TrimSpace(rest[idx+1:])
		} else {
			rest = ""
		}
		if rest == "" {
			return v.runOnViewThread(func() (any, error) {
				return v.Dev().overridesResult(""), nil
			})
		}
		var patch ctl.NodeOverridePatch
		if strings.HasPrefix(rest, "{") {
			if err := json.Unmarshal([]byte(rest), &patch); err != nil {
				return nil, fmt.Errorf("invalid override json: %w", err)
			}
		} else {
			var err error
			patch, err = parseOverrideKVArgs(args[1:])
			if err != nil {
				return nil, err
			}
		}
		if patch.NodeID == 0 {
			return nil, errors.New("override requires node_id")
		}
		return v.runOnViewThread(func() (any, error) {
			if err := v.Dev().SetNodeOverride(NodeID(patch.NodeID), patch); err != nil {
				return nil, err
			}
			return v.Dev().overridesResult(formatOverrideSnippet(patch)), nil
		})
	default:
		return nil, fmt.Errorf("unknown node subcommand %q", sub)
	}
}

func parseOverrideKVArgs(args []string) (ctl.NodeOverridePatch, error) {
	var p ctl.NodeOverridePatch
	if len(args) == 0 {
		return p, errors.New("usage: node override <id> key=val ...")
	}
	start := 0
	if !strings.Contains(args[0], "=") {
		id, err := strconv.ParseUint(args[0], 10, 64)
		if err != nil {
			return p, fmt.Errorf("invalid node id %q: %w", args[0], err)
		}
		p.NodeID = id
		start = 1
	}
	for i := start; i < len(args); i++ {
		kv := strings.SplitN(args[i], "=", 2)
		if len(kv) != 2 {
			continue
		}
		k, val := strings.ToLower(kv[0]), kv[1]
		switch k {
		case "node_id", "id":
			id, err := strconv.ParseUint(val, 10, 64)
			if err != nil {
				return p, err
			}
			p.NodeID = id
		case "bg":
			s := val
			p.Bg = &s
		case "opacity":
			f, err := strconv.ParseFloat(val, 32)
			if err != nil {
				return p, err
			}
			v32 := float32(f)
			p.Opacity = &v32
		case "gap":
			f, err := strconv.ParseFloat(val, 32)
			if err != nil {
				return p, err
			}
			v32 := float32(f)
			p.Gap = &v32
		case "w":
			f, err := strconv.ParseFloat(val, 32)
			if err != nil {
				return p, err
			}
			v32 := float32(f)
			p.W = &v32
		case "h":
			f, err := strconv.ParseFloat(val, 32)
			if err != nil {
				return p, err
			}
			v32 := float32(f)
			p.H = &v32
		case "radius":
			f, err := strconv.ParseFloat(val, 32)
			if err != nil {
				return p, err
			}
			v32 := float32(f)
			p.Radius = &v32
		case "hidden":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return p, err
			}
			p.Hidden = &b
		case "pad":
			parts := strings.Split(val, ",")
			var pad [4]float32
			for pi := 0; pi < len(parts) && pi < 4; pi++ {
				f, err := strconv.ParseFloat(parts[pi], 32)
				if err != nil {
					return p, err
				}
				pad[pi] = float32(f)
			}
			if len(parts) == 1 {
				pad = [4]float32{pad[0], pad[0], pad[0], pad[0]}
			} else if len(parts) == 2 {
				pad = [4]float32{pad[1], pad[0], pad[1], pad[0]}
			}
			p.Pad = &pad
		}
	}
	return p, nil
}

func formatOverrideSnippet(p ctl.NodeOverridePatch) string {
	var parts []string
	if p.Bg != nil {
		parts = append(parts, fmt.Sprintf("Bg(ui.HexString(%q))", *p.Bg))
	}
	if p.Opacity != nil {
		parts = append(parts, fmt.Sprintf("Opacity(%.2f)", *p.Opacity))
	}
	if p.Pad != nil {
		parts = append(parts, fmt.Sprintf("PadTRBL(%.1f, %.1f, %.1f, %.1f)", p.Pad[0], p.Pad[1], p.Pad[2], p.Pad[3]))
	}
	if p.Gap != nil {
		parts = append(parts, fmt.Sprintf("Gap(%.1f)", *p.Gap))
	}
	if p.W != nil {
		parts = append(parts, fmt.Sprintf("W(ui.Px(%.1f))", *p.W))
	}
	if p.H != nil {
		parts = append(parts, fmt.Sprintf("H(ui.Px(%.1f))", *p.H))
	}
	if p.Radius != nil {
		parts = append(parts, fmt.Sprintf("Radius(%.1f)", *p.Radius))
	}
	if len(parts) == 0 {
		return ""
	}
	return "." + strings.Join(parts, ".")
}

// AuditParity verifies incremental View output against a fresh offscreen Reference Oracle build
// (or a custom ParityAuditor when registered).
func (dv DevView) AuditParity(maxDelta float64) error {
	v := dv.v
	if v == nil || v.surf == nil {
		return fmt.Errorf("ui.DevView: nil view")
	}
	parityAuditorMu.RLock()
	fn := parityAuditorFn
	parityAuditorMu.RUnlock()
	if fn != nil {
		return fn(v, maxDelta)
	}
	v.RebuildFrame()
	if v.rootFn == nil || v.surf.Renderer() == nil {
		return nil
	}
	if _, ok := v.surf.Renderer().(gpu.ReadbackRenderer); !ok {
		return nil
	}
	vp := v.surf.DIPViewport()
	sc := max(v.surf.Scale(), 1)
	pw := max(int(math.Round(vp.W*float64(sc))), 1)
	ph := max(int(math.Round(vp.H*float64(sc))), 1)
	var gotBuf []byte
	gw, gh, got := gpu.ReadbackPixels(v.surf.Renderer(), pw, ph, &gotBuf)
	if len(got) == 0 || gw != pw || gh != ph {
		return nil
	}
	refR, err := rt.NewOffscreenRenderer("software", pw, ph, sc)
	if err != nil {
		return err
	}
	defer refR.Destroy()
	freshOpts := v.opts
	freshOpts.DisableTasks = true
	refV := NewHeadlessView(refR, float32(vp.W), float32(vp.H), sc, v.rootFn, freshOpts)
	defer refV.Detach()
	refV.surf.SetEnv(v.surf.Env(), input.EnvAll)
	refV.RebuildFrame()
	_, _ = refV.surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	var wantBuf []byte
	ww, wh, want := gpu.ReadbackPixels(refR, pw, ph, &wantBuf)
	if len(want) == 0 || ww != pw || wh != ph {
		return nil
	}
	tol := int(math.Max(math.Round(maxDelta), 0))
	for i := 0; i < len(got) && i < len(want); i += 4 {
		for c := range 4 {
			d := int(got[i+c]) - int(want[i+c])
			if d < 0 {
				d = -d
			}
			if d > tol {
				pxIdx := i / 4
				return fmt.Errorf("ui parity mismatch at (%d,%d) channel %d: got=%d want=%d (maxDelta=%d)", pxIdx%pw, pxIdx/pw, c, got[i+c], want[i+c], tol)
			}
		}
	}
	return nil
}

var _ = unsafe.Sizeof(DevNodeInfo{})
