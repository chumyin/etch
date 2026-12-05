package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

// DevNodeInfo describes a retained UI node in dev-mode inspector snapshots and picks.
type DevNodeInfo struct {
	ID           NodeID     `json:"id"`
	Parent       NodeID     `json:"parent,omitempty"`
	Key          uint64     `json:"key,omitempty"`
	Kind         string     `json:"kind"`
	Bounds       geom.RectF `json:"bounds"`
	VisibleRect  geom.RectF `json:"visible_rect,omitempty"`
	LayerID       uint32     `json:"layer_id,omitempty"`
	ScrollLayerID uint32     `json:"scroll_layer_id,omitempty"`
	Portal        bool       `json:"portal,omitempty"`
	ChunkID       uint32     `json:"chunk_id,omitempty"`
	ScopeID      uint32     `json:"scope_id,omitempty"`
	Focused      bool       `json:"focused,omitempty"`
	Hovered      bool       `json:"hovered,omitempty"`
	Pressed      bool       `json:"pressed,omitempty"`
	Visible      bool       `json:"visible"`
	Text         string     `json:"text,omitempty"`
	Role         string     `json:"role,omitempty"`
	TestID       string     `json:"test_id,omitempty"`
	Label        string     `json:"label,omitempty"`
	Pad          [4]float32 `json:"pad,omitempty"`
	Gap          float32    `json:"gap,omitempty"`
	FlexDir      string     `json:"flex_dir,omitempty"`
	MainAlign    string     `json:"main_align,omitempty"`
	CrossAlign   string     `json:"cross_align,omitempty"`
	Clip         string     `json:"clip,omitempty"`
	BgHex        string     `json:"bg_hex,omitempty"`
	Radius       [4]float32 `json:"radius,omitempty"`
	Opacity      float32    `json:"opacity,omitempty"`
	ScrollX      float32    `json:"scroll_x,omitempty"`
	ScrollY      float32    `json:"scroll_y,omitempty"`
	ContentW     float32    `json:"content_w,omitempty"`
	ContentH     float32    `json:"content_h,omitempty"`
	ChildCount   int        `json:"child_count,omitempty"`
	RebuildCount uint64     `json:"rebuild_count,omitempty"`
}

type devScrollEntry struct {
	Key uint64  `json:"key"`
	X   float32 `json:"x"`
	Y   float32 `json:"y"`
}

type devViewSnapshot struct {
	Scrolls      []devScrollEntry `json:"scrolls,omitempty"`
	FocusedKey   uint64           `json:"focused_key,omitempty"`
	FocusVisible bool             `json:"focus_visible,omitempty"`
}

const (
	devViewRestoreWindow    = 1500 * time.Millisecond
	devViewMaxRestorePasses = 16
)

var (
	devViewNowFn = time.Now
	devNoopFn    = func() {}
)

type viewDevState struct {
	viewSeq           uint64
	unsubs            []func()
	highlightID       NodeID
	layoutOverlayPrev bool
	hasPendingRestore bool
	pendingRestore    devViewSnapshot
	restoreDeadline   time.Time
	restorePasses     int
	forceFullRebuild  atomic.Bool
	hasOverrides      bool
	overrides         map[NodeID]*devNodeOverride
	postLayoutSeq     uint64
	onLayoutTracks    map[NodeID]devOnLayoutTrack
	scopeRebuilds     map[ScopeID]uint64
}

type devStateSlot[T any] struct {
	state *State[T]
	unsub func()
}

func (s *devStateSlot[T]) Dispose() {
	if s.unsub != nil {
		s.unsub()
		s.unsub = nil
	}
}

// PersistDev binds s to etch.OnReload under "ui.state."+key so its JSON-encoded
// value survives dev reloads. Unmarshaling errors during reload (for example after
// schema edits) are safely ignored so s keeps its initial value.
// Outside dev mode (etch.IsDev() == false), PersistDev is a zero-cost no-op.
func PersistDev[T any](key string, s *State[T]) func() {
	if !etch.IsDev() || s == nil || strings.TrimSpace(key) == "" {
		return devNoopFn
	}
	return etch.OnReload("ui.state."+key,
		func() ([]byte, error) {
			return json.Marshal(s.Peek())
		},
		func(b []byte) error {
			var v T
			if err := json.Unmarshal(b, &v); err != nil {
				return err
			}
			s.Set(v)
			return nil
		},
	)
}

// UseDevState creates a scope-pinned State[T] via Use(c, ...) whose JSON value is
// preserved across dev reloads under key and automatically unregistered when the
// scope unmounts. Outside dev mode (etch.IsDev() == false), it lowers directly to
// Use(c, func() *State[T] { return NewState(initial) }) with zero wrapper overhead.
func UseDevState[T any](c *Ctx, key string, initial T) *State[T] {
	if !etch.IsDev() || strings.TrimSpace(key) == "" {
		return Use(c, func() *State[T] { return NewState(initial) })
	}
	slot := Use(c, func() *devStateSlot[T] {
		st := NewState(initial)
		return &devStateSlot[T]{
			state: st,
			unsub: PersistDev(key, st),
		}
	})
	return slot.state
}

type devTokenEntry struct {
	id         uint64
	colorState *State[Color]
	floatState *State[float32]
}

var (
	devViewSeq atomic.Uint64

	devTokenMu     sync.RWMutex
	devTokenNextID uint64
	devColorTokens map[string][]devTokenEntry
	devFloatTokens map[string][]devTokenEntry
)

// DevColor registers a named Color state token for zero-rebuild dev hot-patching
// via `etch ctl token` or `--watch-tokens`. Outside dev mode (etch.IsDev() == false),
// it is a no-op returning an empty func.
func DevColor(name string, s *State[Color]) func() {
	if !etch.IsDev() || s == nil || strings.TrimSpace(name) == "" {
		return func() {}
	}
	devTokenMu.Lock()
	devTokenNextID++
	id := devTokenNextID
	if devColorTokens == nil {
		devColorTokens = make(map[string][]devTokenEntry, 16)
	}
	devColorTokens[name] = append(devColorTokens[name], devTokenEntry{id: id, colorState: s})
	devTokenMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			devTokenMu.Lock()
			list := devColorTokens[name]
			for i := range list {
				if list[i].id == id {
					list = slices.Delete(list, i, i+1)
					break
				}
			}
			if len(list) == 0 {
				delete(devColorTokens, name)
			} else {
				devColorTokens[name] = list
			}
			devTokenMu.Unlock()
		})
	}
}

// DevFloat registers a named float32 state token for zero-rebuild dev hot-patching
// via `etch ctl token` or `--watch-tokens`. Outside dev mode (etch.IsDev() == false),
// it is a no-op returning an empty func.
func DevFloat(name string, s *State[float32]) func() {
	if !etch.IsDev() || s == nil || strings.TrimSpace(name) == "" {
		return func() {}
	}
	devTokenMu.Lock()
	devTokenNextID++
	id := devTokenNextID
	if devFloatTokens == nil {
		devFloatTokens = make(map[string][]devTokenEntry, 16)
	}
	devFloatTokens[name] = append(devFloatTokens[name], devTokenEntry{id: id, floatState: s})
	devTokenMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			devTokenMu.Lock()
			list := devFloatTokens[name]
			for i := range list {
				if list[i].id == id {
					list = slices.Delete(list, i, i+1)
					break
				}
			}
			if len(list) == 0 {
				delete(devFloatTokens, name)
			} else {
				devFloatTokens[name] = list
			}
			devTokenMu.Unlock()
		})
	}
}

// ParseHexColor parses #rgb, #rrggbb, or #rrggbbaa hex strings into sRGB Color (0..1).
func ParseHexColor(s string) (Color, bool) {
	raw := strings.TrimSpace(s)
	raw = strings.TrimPrefix(raw, "#")
	switch len(raw) {
	case 3:
		r, ok1 := parseHexNibble(raw[0])
		g, ok2 := parseHexNibble(raw[1])
		b, ok3 := parseHexNibble(raw[2])
		if !ok1 || !ok2 || !ok3 {
			return Color{}, false
		}
		return Color{R: float32(r*17) / 255, G: float32(g*17) / 255, B: float32(b*17) / 255, A: 1}, true
	case 6, 8:
		v, err := strconv.ParseUint(raw, 16, 32)
		if err != nil {
			return Color{}, false
		}
		if len(raw) == 6 {
			r := uint8((v >> 16) & 0xff)
			g := uint8((v >> 8) & 0xff)
			b := uint8(v & 0xff)
			return Color{R: float32(r) / 255, G: float32(g) / 255, B: float32(b) / 255, A: 1}, true
		}
		r := uint8((v >> 24) & 0xff)
		g := uint8((v >> 16) & 0xff)
		b := uint8((v >> 8) & 0xff)
		a := uint8(v & 0xff)
		return Color{R: float32(r) / 255, G: float32(g) / 255, B: float32(b) / 255, A: float32(a) / 255}, true
	default:
		return Color{}, false
	}
}

func parseHexNibble(b byte) (uint8, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func (v *View) attachDev() {
	if v == nil {
		return
	}
	isDev := etch.IsDev()
	hasCtl := ctl.Active() != nil
	if !isDev && !hasCtl {
		return
	}
	seq := devViewSeq.Add(1)
	d := &viewDevState{viewSeq: seq}
	v.dev = d

	if isDev {
		hookKey := fmt.Sprintf("ui.view.%d", seq)
		unregReload := etch.OnReload(hookKey,
			func() ([]byte, error) {
				snap := v.captureDevViewSnapshot()
				return json.Marshal(snap)
			},
			func(b []byte) error {
				var snap devViewSnapshot
				if err := json.Unmarshal(b, &snap); err != nil {
					return err
				}
				if len(snap.Scrolls) == 0 && snap.FocusedKey == 0 {
					return nil
				}
				d.pendingRestore = snap
				d.restoreDeadline = devViewNowFn().Add(devViewRestoreWindow)
				d.restorePasses = 0
				d.hasPendingRestore = true
				return nil
			},
		)
		d.unsubs = append(d.unsubs, unregReload, etch.OnDevParamChange(func() {
			d.forceFullRebuild.Store(true)
			if v.surf != nil && !v.detached.Load() {
				v.surf.Post(func() {
					if !v.detached.Load() {
						v.surf.MarkScopeDirty(1)
						v.surf.MarkDirty(input.DirtyTree | input.DirtyLayout | input.DirtyPaint)
					}
				})
			}
		}))
	}

	if hasCtl {
		d.unsubs = append(d.unsubs,
			probe.Default().OnOverlayChange(func(mode probe.OverlayMode) {
				if v.surf != nil && !v.detached.Load() {
					v.surf.Post(func() {
						if !v.detached.Load() {
							v.syncDevOverlayIfActive(true)
						}
					})
				}
			}),
			ctl.RegisterCommand("tree", func(_ []string) (any, error) {
				return v.runOnViewThread(func() (any, error) {
					return v.DevTreeSnapshot(), nil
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
					return v.DevPick(float32(x), float32(y)), nil
				})
			}),
			ctl.RegisterCommand("highlight", func(args []string) (any, error) {
				if len(args) == 0 || strings.EqualFold(args[0], "off") || strings.EqualFold(args[0], "clear") {
					return v.runOnViewThread(func() (any, error) {
						v.DevClearHighlight()
						return map[string]any{"highlighted": 0}, nil
					})
				}
				id, err := strconv.ParseUint(args[0], 10, 32)
				if err != nil {
					return nil, fmt.Errorf("invalid node id %q: %w", args[0], err)
				}
				return v.runOnViewThread(func() (any, error) {
					v.DevHighlight(NodeID(id))
					return map[string]any{"highlighted": id}, nil
				})
			}),
			ctl.RegisterRawCommand("token", func(args []string, rawArgs string) (any, error) {
				return handleCtlToken(args, rawArgs)
			}),
			ctl.RegisterCommand(ctl.CmdAuditLayout, func(_ []string) (any, error) {
				return v.runOnViewThread(func() (any, error) {
					return v.DevAuditLayout(), nil
				})
			}),
			ctl.RegisterCommand(ctl.CmdAuditIdle, func(_ []string) (any, error) {
				return v.runOnViewThread(func() (any, error) {
					return v.DevAuditIdle(), nil
				})
			}),
			ctl.RegisterRawCommand(ctl.CmdNodeOverride, func(args []string, rawArgs string) (any, error) {
				return v.handleCtlNodeOverride(args, rawArgs)
			}),
		)
	}
}

func (v *View) detachDev() {
	if v == nil || v.dev == nil {
		return
	}
	unsubs := v.dev.unsubs
	v.dev.unsubs = nil
	v.dev.overrides = nil
	v.dev.onLayoutTracks = nil
	v.dev.scopeRebuilds = nil
	v.dev.hasOverrides = false
	v.dev = nil
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
}

func (v *View) runOnViewThread(fn func() (any, error)) (any, error) {
	if v == nil || v.detached.Load() {
		return nil, errors.New("ui: view detached")
	}
	if v.surf != nil {
		type result struct {
			v   any
			err error
		}
		ch := make(chan result, 1)
		if v.surf.Post(func() {
			if v.detached.Load() {
				ch <- result{err: errors.New("ui: view detached")}
				return
			}
			res, err := fn()
			ch <- result{v: res, err: err}
		}) {
			select {
			case out := <-ch:
				return out.v, out.err
			case <-time.After(1500 * time.Millisecond):
				return nil, errors.New("ui: view thread request timed out")
			}
		}
	}
	return fn()
}

func (v *View) findNodeByKey(k NodeKey) NodeID {
	if k == 0 {
		return 0
	}
	if v.keyToNode != nil {
		if id := v.keyToNode[k]; id != 0 && int(id) < len(v.nodes) && v.nodes[id].isAlive() {
			return id
		}
	}
	for i := 1; i < len(v.nodes); i++ {
		if v.nodes[i].isAlive() && v.nodes[i].key == k {
			return NodeID(i)
		}
	}
	return 0
}

func (v *View) captureDevViewSnapshot() devViewSnapshot {
	if v == nil || v.detached.Load() {
		return devViewSnapshot{}
	}
	var snap devViewSnapshot
	if v.focusedNode != 0 && int(v.focusedNode) < len(v.nodes) && v.nodes[v.focusedNode].isAlive() {
		snap.FocusedKey = uint64(v.nodes[v.focusedNode].key)
		snap.FocusVisible = v.focusVisible
	}
	for i := 1; i < len(v.nodes); i++ {
		n := &v.nodes[i]
		if !n.isAlive() || n.layoutFlags&layoutFlagScroll == 0 || n.coldLayout == 0 {
			continue
		}
		sx, sy := v.nodeScrollOffset(NodeID(i))
		if sx != 0 || sy != 0 {
			snap.Scrolls = append(snap.Scrolls, devScrollEntry{
				Key: uint64(n.key),
				X:   sx,
				Y:   sy,
			})
		}
	}
	return snap
}

func (v *View) applyDevPostLayout() {
	d := v.dev
	if d == nil {
		return
	}
	if d.hasOverrides {
		v.reapplyDevOverridesPostLayout()
	}
	v.trackDevOnLayoutOscillation()
	if d.hasPendingRestore {
		now := devViewNowFn()
		if d.restoreDeadline.IsZero() {
			d.restoreDeadline = now.Add(devViewRestoreWindow)
		}
		d.restorePasses++
		finalPass := d.restorePasses >= devViewMaxRestorePasses || !now.Before(d.restoreDeadline)
		v.applyDevRestorePass(&d.pendingRestore, finalPass)
		if (len(d.pendingRestore.Scrolls) == 0 && d.pendingRestore.FocusedKey == 0) || finalPass {
			d.hasPendingRestore = false
			d.pendingRestore = devViewSnapshot{}
			d.restoreDeadline = time.Time{}
			d.restorePasses = 0
		}
	}

	mode := probe.Default().Overlay()
	layoutActive := mode == probe.OverlayLayout || mode == probe.OverlayAll
	if layoutActive {
		v.syncDevDebugOverlay(true)
		d.layoutOverlayPrev = true
	} else if d.layoutOverlayPrev {
		d.layoutOverlayPrev = false
		v.syncDevDebugOverlay(false)
	}
}

func (v *View) syncDevOverlayIfActive(force bool) {
	if v == nil || v.dev == nil || v.detached.Load() {
		return
	}
	mode := probe.Default().Overlay()
	layoutActive := mode == probe.OverlayLayout || mode == probe.OverlayAll
	if layoutActive || v.dev.layoutOverlayPrev || v.dev.highlightID != 0 || force {
		if layoutActive {
			v.syncDevDebugOverlay(true)
			v.dev.layoutOverlayPrev = true
		} else if v.dev.layoutOverlayPrev || v.dev.highlightID != 0 {
			v.dev.layoutOverlayPrev = false
			v.syncDevDebugOverlay(false)
		}
	}
}

func (v *View) applyDevRestorePass(rest *devViewSnapshot, finalPass bool) {
	if len(rest.Scrolls) > 0 && v.surf != nil && v.surf.Motion() != nil {
		mot := v.surf.Motion()
		changed := false
		unclaimed := rest.Scrolls[:0]
		for _, sc := range rest.Scrolls {
			id := v.findNodeByKey(NodeKey(sc.Key))
			if id == 0 {
				unclaimed = append(unclaimed, sc)
				continue
			}
			clIdx := v.nodes[id].coldLayout
			if clIdx == 0 || int(clIdx) >= len(v.coldLayouts) {
				unclaimed = append(unclaimed, sc)
				continue
			}
			cl := &v.coldLayouts[clIdx]
			if cl.scrollIdx == 0 || int(cl.scrollIdx) >= len(v.coldScrolls) {
				unclaimed = append(unclaimed, sc)
				continue
			}
			// Never overwrite if the user already scrolled this container.
			if curX, curY := v.nodeScrollOffset(id); curX != 0 || curY != 0 {
				continue
			}
			cs := &v.coldScrolls[cl.scrollIdx]
			maxX := max(cs.contentW-cs.viewportW, 0)
			maxY := max(cs.contentH-cs.viewportH, 0)
			readyX := sc.X <= 0 || cs.axes&ScrollHorizontal == 0 || maxX > 0
			readyY := sc.Y <= 0 || cs.axes&ScrollVertical == 0 || maxY > 0
			if !(readyX && readyY) && !finalPass {
				unclaimed = append(unclaimed, sc)
				continue
			}
			cx := min(max(sc.X, 0), maxX)
			cy := min(max(sc.Y, 0), maxY)
			if cs.trackX.IsValid() && cs.axes&ScrollHorizontal != 0 {
				changed = mot.SetScrollOffset(cs.trackX, cx) || changed
			}
			if cs.trackY.IsValid() && cs.axes&ScrollVertical != 0 {
				changed = mot.SetScrollOffset(cs.trackY, cy) || changed
			}
			if cl.hookIdx != 0 && int(cl.hookIdx) < len(v.nodeHooks) {
				if st := v.nodeHooks[cl.hookIdx].scrollState; st != nil {
					st.mu.Lock()
					st.offsetX, st.offsetY = cx, cy
					st.mu.Unlock()
				}
			}
		}
		rest.Scrolls = unclaimed
		if changed {
			v.surf.MarkDirty(input.DirtyMotion)
		}
	}
	if rest.FocusedKey != 0 {
		if v.focusedNode != 0 {
			// Preserve user focus if another node became focused first.
			rest.FocusedKey = 0
		} else if fid := v.findNodeByKey(NodeKey(rest.FocusedKey)); fid != 0 && v.isNodeFocusable(fid) {
			v.setFocusedNode(fid, FocusOpts{Quiet: !rest.FocusVisible, PreventScroll: true}, rest.FocusVisible)
			rest.FocusedKey = 0
		}
	}
}

// DevTreeSnapshot returns a depth-first inspector snapshot of all live UI nodes in v.
func (v *View) DevTreeSnapshot() []DevNodeInfo {
	if v == nil || v.detached.Load() || v.rootNode == 0 {
		return nil
	}
	out := make([]DevNodeInfo, 0, min(v.liveNodes, 128))
	v.appendDevTreeDFS(v.rootNode, &out)
	return out
}

func (v *View) appendDevTreeDFS(id NodeID, out *[]DevNodeInfo) {
	if id == 0 || int(id) >= len(v.nodes) {
		return
	}
	n := &v.nodes[id]
	if !n.isAlive() {
		return
	}
	*out = append(*out, v.buildDevNodeInfo(id))
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		v.appendDevTreeDFS(ch, out)
	}
}

func (v *View) devRecordScopeRebuild(scID ScopeID) {
	if v == nil || v.dev == nil || scID == 0 {
		return
	}
	if v.dev.scopeRebuilds == nil {
		v.dev.scopeRebuilds = make(map[ScopeID]uint64, 8)
	}
	v.dev.scopeRebuilds[scID]++
}

func (v *View) buildDevNodeInfo(id NodeID) DevNodeInfo {
	n := &v.nodes[id]
	b, vis := v.nodeBoundsAndVisible(id)
	info := DevNodeInfo{
		ID:          id,
		Parent:      n.parent,
		Key:         uint64(n.key),
		Kind:        devNodeKindName(n.kind),
		Bounds:      b,
		VisibleRect: vis,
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
		case ClipSquircle:
			info.Clip = "squircle"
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
		if ct.st != nil {
			info.Text = ct.st.Peek()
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
	return info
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

// DevPick returns visible nodes intersecting DIP coordinate (x, y), ordered from
// deepest (topmost) node to root, and highlights the topmost match on the surface.
func (v *View) DevPick(x, y float32) []DevNodeInfo {
	if v == nil || v.detached.Load() || v.rootNode == 0 {
		return nil
	}
	var all []DevNodeInfo
	v.appendDevTreeDFS(v.rootNode, &all)
	var hits []DevNodeInfo
	for i := len(all) - 1; i >= 0; i-- {
		nd := all[i]
		if !nd.Visible || nd.Kind == "Scope" {
			continue
		}
		b := nd.Bounds
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		if float64(x) >= b.X && float64(x) <= b.X+b.W && float64(y) >= b.Y && float64(y) <= b.Y+b.H {
			hits = append(hits, nd)
		}
	}
	if len(hits) > 0 {
		v.DevHighlight(hits[0].ID)
	} else {
		v.DevClearHighlight()
	}
	return hits
}

// DevHighlight highlights id's resolved DIP bounds on the backing surface debug overlay.
func (v *View) DevHighlight(id NodeID) {
	if v == nil || v.detached.Load() || v.surf == nil {
		return
	}
	if v.dev == nil {
		v.dev = &viewDevState{}
	}
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		v.DevClearHighlight()
		return
	}
	v.dev.highlightID = id
	mode := probe.Default().Overlay()
	v.syncDevDebugOverlay(mode == probe.OverlayLayout || mode == probe.OverlayAll)
}

// DevClearHighlight clears any dev highlight rectangle set via DevHighlight or DevPick.
func (v *View) DevClearHighlight() {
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
