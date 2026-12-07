package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

// DevView exposes Tier 2 dev-mode inspection, audit, and live-override hooks
// for a ui.View without polluting View's Tier 1 application method set.
type DevView struct {
	v *View
}

// Dev returns a zero-allocation dev-tooling and inspector handle for v.
func (v *View) Dev() DevView {
	return DevView{v: v}
}

// DevNodeInfo describes a retained UI node in dev-mode inspector snapshots and picks.
type DevNodeInfo struct {
	ID            NodeID     `json:"id"`
	Parent        NodeID     `json:"parent,omitempty"`
	Key           uint64     `json:"key,omitempty"`
	Kind          string     `json:"kind"`
	Bounds        geom.RectF `json:"bounds"`
	ScreenBounds  geom.RectF `json:"screen_bounds,omitempty"`
	VisibleRect   geom.RectF `json:"visible_rect,omitempty"`
	LayerID       uint32     `json:"layer_id,omitempty"`
	ScrollLayerID uint32     `json:"scroll_layer_id,omitempty"`
	Portal        bool       `json:"portal,omitempty"`
	ChunkID       uint32     `json:"chunk_id,omitempty"`
	ScopeID       uint32     `json:"scope_id,omitempty"`
	Focused       bool       `json:"focused,omitempty"`
	Hovered       bool       `json:"hovered,omitempty"`
	Pressed       bool       `json:"pressed,omitempty"`
	Visible       bool       `json:"visible"`
	Text          string     `json:"text,omitempty"`
	Role          string     `json:"role,omitempty"`
	TestID        string     `json:"test_id,omitempty"`
	Label         string     `json:"label,omitempty"`
	Pad           [4]float32 `json:"pad,omitempty"`
	Gap           float32    `json:"gap,omitempty"`
	FlexDir       string     `json:"flex_dir,omitempty"`
	MainAlign     string     `json:"main_align,omitempty"`
	CrossAlign    string     `json:"cross_align,omitempty"`
	Clip          string     `json:"clip,omitempty"`
	BgHex         string     `json:"bg_hex,omitempty"`
	Radius        [4]float32 `json:"radius,omitempty"`
	Opacity       float32    `json:"opacity,omitempty"`
	ScrollX       float32    `json:"scroll_x,omitempty"`
	ScrollY       float32    `json:"scroll_y,omitempty"`
	ContentW      float32    `json:"content_w,omitempty"`
	ContentH      float32    `json:"content_h,omitempty"`
	ChildCount    int        `json:"child_count,omitempty"`
	RebuildCount  uint64     `json:"rebuild_count,omitempty"`
	ActiveTasks   int        `json:"active_tasks,omitempty"`
	Callsite      string     `json:"callsite,omitempty"`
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
	scopeMetaMu       sync.RWMutex
	scopeMeta         map[ScopeID]ctl.ScopeMeta
	scopeTriggers     map[ScopeID]string
	callsitesEnabled atomic.Bool
	hasCallsites     atomic.Bool
	callsitesMu      sync.RWMutex
	callsites        map[NodeID]string
	diagMu           sync.Mutex
	diags            []ctl.DevDiagnostic
	diagIndex        map[string]int
	diagTotal        uint64
	logWarnings      bool
	seenKeyPool      []map[NodeKey]NodeID
}

// SetCallsites toggles opt-in node creation callsite attribution on v.Dev().
// When disabled, node allocation pays zero callstack/map overhead.
func (dv DevView) SetCallsites(on bool) {
	if dv.v == nil {
		return
	}
	d := dv.v.dev
	if d == nil {
		if !on {
			return
		}
		d = &viewDevState{viewSeq: devViewSeq.Add(1)}
		dv.v.dev = d
	}
	d.callsitesEnabled.Store(on)
	d.callsitesMu.Lock()
	if !on {
		clear(d.callsites)
		d.hasCallsites.Store(false)
	} else if d.callsites == nil {
		d.callsites = make(map[NodeID]string, 64)
	}
	d.callsitesMu.Unlock()
	if on {
		d.forceFullRebuild.Store(true)
		if dv.v.surf != nil {
			dv.v.surf.MarkScopeDirty(1)
			dv.v.surf.MarkDirty(input.DirtyTree)
		}
	}
}

// CallsitesEnabled reports whether opt-in callsite attribution is active on v.Dev().
func (dv DevView) CallsitesEnabled() bool {
	return dv.v != nil && dv.v.dev != nil && dv.v.dev.callsitesEnabled.Load()
}

func (v *View) nodeCallsite(id NodeID) string {
	if v == nil || v.dev == nil || !v.dev.hasCallsites.Load() {
		return ""
	}
	v.dev.callsitesMu.RLock()
	loc := v.dev.callsites[id]
	v.dev.callsitesMu.RUnlock()
	return loc
}

func (v *View) hasNodeCallsite(id NodeID) bool {
	return v.nodeCallsite(id) != ""
}

func (v *View) deleteNodeCallsite(id NodeID) {
	if v == nil || v.dev == nil || !v.dev.hasCallsites.Load() {
		return
	}
	v.dev.callsitesMu.Lock()
	delete(v.dev.callsites, id)
	if len(v.dev.callsites) == 0 {
		v.dev.hasCallsites.Store(false)
	}
	v.dev.callsitesMu.Unlock()
}

func (v *View) captureNodeCallsite(id NodeID) {
	var pcs [24]uintptr
	n := runtime.Callers(2, pcs[:])
	if n == 0 {
		return
	}
	formatFrame := func(fr runtime.Frame) string {
		file := fr.File
		if dir := filepath.Base(filepath.Dir(file)); dir != "" && dir != "." {
			file = dir + "/" + filepath.Base(file)
		} else {
			file = filepath.Base(file)
		}
		return fmt.Sprintf("%s:%d", file, fr.Line)
	}
	frames := runtime.CallersFrames(pcs[:n])
	var kitFallback string
	for {
		fr, more := frames.Next()
		isRuntime := strings.HasPrefix(fr.Function, "runtime.") ||
			strings.HasPrefix(fr.Function, "testing.")
		isTestOrBench := strings.HasSuffix(fr.File, "_test.go") ||
			strings.Contains(fr.Function, ".Test") ||
			strings.Contains(fr.Function, ".Benchmark")
		isUIInternal := (strings.Contains(fr.Function, "github.com/ekesti/etch/ui.") ||
			strings.Contains(fr.Function, "github.com/ekesti/etch/ui.(*")) && !isTestOrBench
		if !isRuntime && !isUIInternal {
			loc := formatFrame(fr)
			isKit := strings.Contains(fr.Function, "github.com/ekesti/etch/kit/")
			if !isKit {
				v.dev.callsitesMu.Lock()
				if v.dev.callsites == nil {
					v.dev.callsites = make(map[NodeID]string, 64)
				}
				v.dev.callsites[id] = loc
				v.dev.hasCallsites.Store(true)
				v.dev.callsitesMu.Unlock()
				return
			}
			if kitFallback == "" {
				kitFallback = loc
			}
		}
		if !more {
			break
		}
	}
	if kitFallback != "" {
		v.dev.callsitesMu.Lock()
		if v.dev.callsites == nil {
			v.dev.callsites = make(map[NodeID]string, 64)
		}
		v.dev.callsites[id] = kitFallback
		v.dev.hasCallsites.Store(true)
		v.dev.callsitesMu.Unlock()
	}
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
	d := &viewDevState{viewSeq: seq, logWarnings: isDev}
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
		d.unsubs = append(d.unsubs, unregReload, ctl.OnDevParamChange(func() {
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
					return v.Dev().Pick(float32(x), float32(y)), nil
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
			ctl.RegisterRawCommand("token", func(args []string, rawArgs string) (any, error) {
				return handleCtlToken(args, rawArgs)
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
					case "all":
						l := v.Dev().AuditLayout()
						id := v.Dev().AuditIdle()
						return ctl.AuditAllResult{Layout: &l, Idle: &id}, nil
					default:
						return nil, fmt.Errorf("unknown audit subcommand %q (usage: audit <layout|idle|all>)", sub)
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
							return nil, fmt.Errorf("invalid --limit %q (usage: tasks [--limit N|clear])", val)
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
							return nil, fmt.Errorf("invalid --limit %q (usage: tasks [--limit N|clear])", args[i])
						}
						limit = n
						continue
					}
					n, err := strconv.Atoi(a)
					if err != nil || n < 0 {
						return nil, fmt.Errorf("invalid tasks arg %q (usage: tasks [--limit N|clear])", a)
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
						return v.Dev().Diagnostics(), nil
					})
				}
				return v.runOnViewThread(func() (any, error) {
					return v.Dev().Diagnostics(), nil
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
					if nid == 0 || int(nid) >= len(v.nodes) || !v.nodes[nid].isAlive() {
						return boundsRes{}, nil
					}
					sb, ok := v.nodeScreenBounds(nid)
					if !ok || sb.W <= 0 || sb.H <= 0 {
						sb, _ = v.nodeBoundsAndVisible(nid)
					}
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
						if int(nid) < len(v.nodes) && v.nodes[nid].isAlive() {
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
					bytes := uint64(cap(v.nodes))*uint64(unsafe.Sizeof(hotNode{})) +
						uint64(cap(v.scopes))*uint64(unsafe.Sizeof(scopeSlot{})) +
						uint64(cap(v.coldTexts))*uint64(unsafe.Sizeof(coldText{})) +
						uint64(cap(v.coldLayouts))*uint64(unsafe.Sizeof(coldLayout{})) +
						uint64(cap(v.coldGrids))*uint64(unsafe.Sizeof(coldGrid{})) +
						uint64(cap(v.coldAnchors))*uint64(unsafe.Sizeof(coldAnchor{})) +
						uint64(cap(v.coldScrolls))*uint64(unsafe.Sizeof(coldScroll{})) +
						uint64(cap(v.drawNodes))*uint64(unsafe.Sizeof(nodeDraw{})) +
						uint64(cap(v.interacts))*uint64(unsafe.Sizeof(nodeInteract{})) +
						uint64(cap(v.accessNodes))*uint64(unsafe.Sizeof(nodeAccess{}))
					return arenaRes{
						nodeCap:  uint32(cap(v.nodes)),
						nodeLive: uint32(max(v.liveNodes, 0)),
						textCap:  uint32(cap(v.coldTexts)),
						bytes:    bytes,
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
				if d == nil || scopeID == 0 {
					return ctl.ScopeMeta{}, false
				}
				d.scopeMetaMu.RLock()
				meta, ok := d.scopeMeta[ScopeID(scopeID)]
				d.scopeMetaMu.RUnlock()
				if ok {
					return meta, true
				}
				if scopeID == 1 {
					return ctl.ScopeMeta{ScopeID: 1, Label: "root"}, true
				}
				return ctl.ScopeMeta{}, false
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
	v.dev.scopeMetaMu.Lock()
	v.dev.scopeMeta = nil
	v.dev.scopeTriggers = nil
	v.dev.scopeMetaMu.Unlock()
	v.dev.callsitesEnabled.Store(false)
	v.dev.callsites = nil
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
