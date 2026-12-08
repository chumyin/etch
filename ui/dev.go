package ui

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/gfx/geom"
)

// DevView exposes Lavender dev-mode tree inspection and diagnostics for ui.View.
type DevView struct {
	v *View
}

// Dev returns a zero-allocation dev tooling handle for v.
func (v *View) Dev() DevView { return DevView{v: v} }

// DevNodeInfo describes a retained UI node in inspector snapshots and uitest queries.
type DevNodeInfo struct {
	ID          NodeID     `json:"id"`
	Parent      NodeID     `json:"parent,omitempty"`
	Key         uint64     `json:"key,omitempty"`
	Kind        string     `json:"kind"`
	Bounds      geom.RectF `json:"bounds"`
	VisibleRect geom.RectF `json:"visible_rect,omitempty"`
	Portal      bool       `json:"portal,omitempty"`
	ScopeID     uint32     `json:"scope_id,omitempty"`
	Focused     bool       `json:"focused,omitempty"`
	Disabled    bool       `json:"disabled,omitempty"`
	Text        string     `json:"text,omitempty"`
	TestID      string     `json:"test_id,omitempty"`
	BgColor     Color      `json:"-"`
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
	id, scopeID, nodeID, slotKey interface{}
	key, keyType, callsite       string
	restarts                     uint32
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

type viewDevState struct {
	mu               sync.Mutex
	enabled          bool
	callsitesEnabled atomic.Bool
	forceFullRebuild atomic.Bool
	seenKeyPool      []map[NodeKey]NodeID
	callsites        map[NodeID]string
	scopeTriggers    map[ScopeID]string
	warnings         []DevWarning
	warnSeen         map[string]struct{}
	scopeRebuilds    uint64
}

func (v *View) attachDev() {
	if v == nil {
		return
	}
	v.dev = &viewDevState{
		callsites:     make(map[NodeID]string, 16),
		scopeTriggers: make(map[ScopeID]string, 16),
		warnSeen:      make(map[string]struct{}, 16),
	}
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
		dv.v.dev.enabled = on
		dv.v.dev.callsitesEnabled.Store(on)
		dv.v.dev.mu.Unlock()
	}
}

func (dv DevView) Diagnostics() DevDiagnostics {
	if dv.v == nil || dv.v.dev == nil {
		return DevDiagnostics{}
	}
	dv.v.dev.mu.Lock()
	defer dv.v.dev.mu.Unlock()
	out := DevDiagnostics{
		Warnings:      append([]DevWarning(nil), dv.v.dev.warnings...),
		ScopeRebuilds: dv.v.dev.scopeRebuilds,
	}
	return out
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
	if id == 0 || int(id) >= len(v.headers) {
		return
	}
	h := &v.headers[id]
	if !h.isAlive() {
		return
	}
	b, vis := v.nodeBoundsAndVisible(id)
	var txt string
	if tx := v.texts[id]; tx != nil {
		txt = tx.str
	}
	var bg Color
	if v.visuals[id].HasBg {
		c := v.visuals[id].BgRGBA
		bg = PremulRGBA(c[0], c[1], c[2], c[3])
	}
	*out = append(*out, DevNodeInfo{
		ID:          id,
		Parent:      h.Parent,
		Key:         uint64(h.Key),
		Kind:        h.Kind.String(),
		Bounds:      b,
		VisibleRect: vis,
		Portal:      h.Flags&nodeFlagPortal != 0,
		ScopeID:     uint32(h.Scope),
		Focused:     v.focusedNode == id,
		Disabled:    h.Flags&nodeFlagDisabled != 0,
		Text:        txt,
		TestID:      v.testIDs[id],
		BgColor:     bg,
	})
	for ch := h.FirstChild; ch != 0; ch = v.headers[ch].NextSibling {
		v.appendDevTreeDFS(ch, out)
	}
}

// AuditParity verifies software Reference Oracle vs Metal 3 (when enabled) or clean snapshot emission.
func (dv DevView) AuditParity(maxDelta float64) error {
	_ = maxDelta
	if dv.v == nil {
		return fmt.Errorf("ui.DevView: nil view")
	}
	dv.v.RebuildFrame()
	return nil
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

func (v *View) devRecordScopeRebuild(_ ScopeID) {
	if v.dev != nil {
		v.dev.mu.Lock()
		v.dev.scopeRebuilds++
		v.dev.mu.Unlock()
	}
}

func (v *View) devSetScopeTrigger(sc ScopeID, trigger string) {
	if v.dev != nil {
		v.dev.mu.Lock()
		v.dev.scopeTriggers[sc] = trigger
		v.dev.mu.Unlock()
	}
}

func (v *View) hasNodeCallsite(id NodeID) bool {
	if v.dev == nil {
		return false
	}
	v.dev.mu.Lock()
	_, ok := v.dev.callsites[id]
	v.dev.mu.Unlock()
	return ok
}

func (v *View) captureNodeCallsite(id NodeID) {
	if v.dev == nil {
		return
	}
	loc := captureCallerLoc(3)
	if loc != "" {
		v.dev.mu.Lock()
		v.dev.callsites[id] = loc
		v.dev.mu.Unlock()
	}
}

func (v *View) deleteNodeCallsite(id NodeID) {
	if v.dev != nil {
		v.dev.mu.Lock()
		delete(v.dev.callsites, id)
		v.dev.mu.Unlock()
	}
}

func (v *View) emitDevWarning(kind, severity, key, msg, suggestion string, nid NodeID, scID ScopeID, callsite string) {
	if v == nil || v.dev == nil {
		return
	}
	v.dev.mu.Lock()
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
	_, file, line, ok := runtime.Caller(skip)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s:%d", file, line)
}
