package ctl

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/rt/probe"
)

// CommandHandler handles one registered dev/control command on the control server.
type CommandHandler func(args []string) (any, error)

// RawCommandHandler handles one registered dev/control command with access to the
// unsplit argument remainder (preserving whitespace inside JSON payloads).
type RawCommandHandler func(args []string, rawArgs string) (any, error)

type registeredCmd struct {
	id  uint64
	fn  CommandHandler
	raw RawCommandHandler
}

type registeredHook struct {
	id uint64
	h  Hooks
}

var (
	regMu       sync.RWMutex
	regNextID   uint64
	regCommands map[string][]registeredCmd
	regHooks     []registeredHook
	regBounds    []registeredBoundsLookup
	regTargets   []registeredTargetLookup
	regArenas    []registeredArenaLookup
	regScopeMeta []registeredScopeMetaLookup

	activeMu     sync.Mutex
	activeServer atomic.Pointer[Server]
)

var builtinCommandNames = []string{
	"buckets",
	CmdCapabilities,
	CmdChain,
	"commands",
	"frames",
	CmdJank,
	"memory",
	"ping",
	CmdProbe,
	"quit",
	CmdRule,
	"scopes",
	"spans",
	"status",
	"stream",
	"summary",
}

// CommandSpec describes a canonical v2 DevTools command for discovery and CLI help.
type CommandSpec struct {
	Name    string
	Group   string
	Summary string
}

var canonicalCommandCatalog = []CommandSpec{
	// 1. Session & Server
	{Name: "ping", Group: "session", Summary: "Check control server connectivity"},
	{Name: "status", Group: "session", Summary: "Show probe, trigger, capture, and runtime status"},
	{Name: CmdCapabilities, Group: "session", Summary: "Show supported DevTools host capabilities & commands"},
	{Name: "commands", Group: "session", Summary: "List all supported server commands"},
	{Name: "windows", Group: "session", Summary: "List open Etch windows & geometry (or windows resize <w> <h> [id])"},
	{Name: "i18n", Group: "session", Summary: "Inspect active locale & catalogs (or i18n locale <tag|reset>)"},
	{Name: CmdDiag, Group: "session", Summary: "Aggregate status, env, l1, audits, and recent jank in one shot"},
	{Name: CmdSession, Group: "session", Summary: "Manage session lifecycle (reload-prepare|reload-clear|quit)"},

	// 2. UI Inspection
	{Name: "tree", Group: "ui", Summary: "Inspect live ui.View node tree & bounds"},
	{Name: CmdFocus, Group: "ui", Summary: "Inspect active text/keyboard focus & IME state"},
	{Name: "pick", Group: "ui", Summary: "Hit-pick UI element at (x, y) and highlight"},
	{Name: "highlight", Group: "ui", Summary: "Highlight node bounds in live overlay"},
	{Name: CmdNode, Group: "ui", Summary: "Inspect node or manage live node overrides (get|override)"},
	{Name: CmdPixel, Group: "ui", Summary: "Inspect L0 primitives, color, and L2 hits at pixel (x, y)"},
	{Name: CmdCallsites, Group: "ui", Summary: "Toggle node creation source file:line attribution"},
	{Name: CmdWarnings, Group: "ui", Summary: "Inspect or clear deduplicated dev-mode warnings"},
	{Name: CmdTasks, Group: "ui", Summary: "Inspect or clear scope-bound ui.Task goroutines"},

	// 3. Interactive Input & Trace
	{Name: CmdInput, Group: "input", Summary: "Inject click/rclick/dblclick/hover/type/key/scroll or inspect input log"},
	{Name: "trace", Group: "input", Summary: "Record, inspect, or replay deterministic input traces"},

	// 4. Audits
	{Name: CmdAudit, Group: "audit", Summary: "Run layout, idle, parity, or combined audits"},

	// 5. Performance & Telemetry
	{Name: "summary", Group: "perf", Summary: "Show P50/P95/max phase breakdown"},
	{Name: "frames", Group: "perf", Summary: "Dump recent frame records (--since S, --limit N)"},
	{Name: CmdJank, Group: "perf", Summary: "Dump jank outliers or correlated jank bundle"},
	{Name: "scopes", Group: "perf", Summary: "Dump scope rebuild attributions (--since S, --limit N)"},
	{Name: "spans", Group: "perf", Summary: "Dump probe span stats and records"},
	{Name: "buckets", Group: "perf", Summary: "Dump per-second aggregated buckets"},
	{Name: "memory", Group: "perf", Summary: "Snapshot atlas, image, GPU, arena, and Go heap memory"},
	{Name: CmdL1, Group: "perf", Summary: "Inspect live L1 Surface, Pacer, Motion, Bindings, and Scene state"},
	{Name: CmdXray, Group: "perf", Summary: "Capture or inspect L0 FramePlan layers, batches, and tiles"},
	{Name: CmdProbe, Group: "perf", Summary: "Configure probe mask, overlay, trigger, capture, reset, release"},
	{Name: "stream", Group: "perf", Summary: "Stream live telemetry ticks"},

	// 6. Capture & Automation
	{Name: CmdScreenshot, Group: "capture", Summary: "Render & save PNG screenshot of live app or node"},
	{Name: CmdChain, Group: "capture", Summary: "Run sequential/conditional command chain"},
	{Name: CmdRule, Group: "capture", Summary: "Manage zero-overhead trigger rules"},

	// 7. Live Environment & Overrides
	{Name: "env", Group: "env", Summary: "Inspect or override Dark/RTL/Scale/ReduceMotion/Locale"},
	{Name: "motion", Group: "env", Summary: "Inspect, pause, resume, scale, or step Motion clock"},
	{Name: "token", Group: "env", Summary: "Inspect or apply live theme tokens"},
	{Name: CmdVault, Group: "env", Summary: "List or clear preserved dev StateVault entries"},
	{Name: CmdMount, Group: "env", Summary: "Inspect or configure DevTools workbench mount placement"},
	{Name: "devparam", Group: "env", Summary: "Inspect or set registered DevParams"},
}

// CommandCatalog returns the canonical v2 DevTools command catalog.
func CommandCatalog() []CommandSpec {
	out := make([]CommandSpec, len(canonicalCommandCatalog))
	copy(out, canonicalCommandCatalog)
	return out
}

// SuggestCommand returns the closest candidate within Levenshtein edit distance <= 2,
// or "" if no close match exists.
func SuggestCommand(input string, candidates []string) string {
	target := strings.ToLower(strings.TrimSpace(input))
	if target == "" {
		return ""
	}
	if len(candidates) == 0 {
		for _, spec := range canonicalCommandCatalog {
			candidates = append(candidates, spec.Name)
		}
	}
	best := ""
	bestDist := 3
	for _, cand := range candidates {
		cl := strings.ToLower(strings.TrimSpace(cand))
		if cl == "" || cl == target {
			continue
		}
		d := levenshteinDist(target, cl)
		if d < bestDist || (d == bestDist && d <= 2 && cand < best) {
			best = cand
			bestDist = d
		}
	}
	return best
}

func levenshteinDist(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			m := prev[j] + 1
			if cur[j-1]+1 < m {
				m = cur[j-1] + 1
			}
			if prev[j-1]+cost < m {
				m = prev[j-1] + cost
			}
			cur[j] = m
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

// EnvAddr returns the configured control server address from ETCH_DEV_CTL,
// falling back to ETCH_PROBE_ADDR. Returns "" when neither is set.
func EnvAddr() string {
	if addr := strings.TrimSpace(os.Getenv("ETCH_DEV_CTL")); addr != "" {
		return addr
	}
	return strings.TrimSpace(os.Getenv("ETCH_PROBE_ADDR"))
}

// Active returns the running process-singleton control Server started by StartEnv,
// or nil if dev/probe control is inactive.
func Active() *Server {
	return activeServer.Load()
}

// StartEnv starts the process-singleton control Server if ETCH_DEV_CTL or
// ETCH_PROBE_ADDR is set, using rec (or probe.Default() when nil) and dynamic
// process hooks. Calling StartEnv repeatedly while active returns the same Server.
// When neither env var is set, it returns (nil, nil) with zero goroutines or allocations.
func StartEnv(rec *probe.Recorder) (*Server, error) {
	if s := activeServer.Load(); s != nil {
		return s, nil
	}
	addr := EnvAddr()
	if addr == "" {
		return nil, nil
	}
	activeMu.Lock()
	defer activeMu.Unlock()
	if s := activeServer.Load(); s != nil {
		return s, nil
	}
	s, err := Listen(addr, rec, dynamicHooks())
	if err != nil {
		return nil, err
	}
	activeServer.Store(s)
	if shouldAutoRegisterSession() && strings.TrimSpace(os.Getenv("ETCH_DEV_SUPERVISED")) == "" {
		wd, _ := os.Getwd()
		app := ""
		if len(os.Args) > 0 {
			app = filepath.Base(os.Args[0])
		}
		_ = RegisterSession(SessionRecord{
			PID:       os.Getpid(),
			Addr:      s.Addr(),
			CWD:       wd,
			App:       app,
			Mode:      "app",
			StartedAt: time.Now().UnixNano(),
		})
	}
	return s, nil
}

// CloseActive shuts down and clears the process-singleton control Server if active.
func CloseActive() error {
	activeMu.Lock()
	defer activeMu.Unlock()
	s := activeServer.Swap(nil)
	if s == nil {
		return nil
	}
	if shouldAutoRegisterSession() {
		_ = UnregisterSession(os.Getpid(), s.Addr())
	}
	return s.Close()
}

// RegisterCommand registers a custom control command (case-insensitive) and returns
// an idempotent unregister function.
func RegisterCommand(name string, fn CommandHandler) func() {
	if fn == nil {
		return func() {}
	}
	return registerCommandEntry(name, registeredCmd{fn: fn})
}

// RegisterRawCommand registers a custom control command that receives both split args
// and the unsplit raw argument string. Returns an idempotent unregister function.
func RegisterRawCommand(name string, fn RawCommandHandler) func() {
	if fn == nil {
		return func() {}
	}
	return registerCommandEntry(name, registeredCmd{raw: fn})
}

func registerCommandEntry(name string, entry registeredCmd) func() {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return func() {}
	}
	regMu.Lock()
	regNextID++
	id := regNextID
	entry.id = id
	if regCommands == nil {
		regCommands = make(map[string][]registeredCmd, 8)
	}
	regCommands[key] = append(regCommands[key], entry)
	regMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			regMu.Lock()
			list := regCommands[key]
			for i := range list {
				if list[i].id == id {
					list = slices.Delete(list, i, i+1)
					break
				}
			}
			if len(list) == 0 {
				delete(regCommands, key)
			} else {
				regCommands[key] = list
			}
			regMu.Unlock()
		})
	}
}

// NodeBoundsLookup resolves a retained UI node's viewport DIP bounds by NodeID.
type NodeBoundsLookup func(id uint64) (Rect, bool, error)

type registeredBoundsLookup struct {
	id uint64
	fn NodeBoundsLookup
}

// RegisterNodeBoundsLookup registers an O(1) node bounds resolver for screenshot --node
// on standalone ctl servers, returning an idempotent unregister function.
func RegisterNodeBoundsLookup(fn NodeBoundsLookup) func() {
	if fn == nil {
		return func() {}
	}
	regMu.Lock()
	regNextID++
	id := regNextID
	regBounds = append(regBounds, registeredBoundsLookup{id: id, fn: fn})
	regMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			regMu.Lock()
			for i := range regBounds {
				if regBounds[i].id == id {
					regBounds = slices.Delete(regBounds, i, i+1)
					break
				}
			}
			regMu.Unlock()
		})
	}
}

// ResolveNodeBounds resolves node bounds using registered standalone UI lookups.
func ResolveNodeBounds(id uint64) (Rect, bool, error) {
	regMu.RLock()
	fns := make([]NodeBoundsLookup, len(regBounds))
	for i := range regBounds {
		fns[i] = regBounds[len(regBounds)-1-i].fn
	}
	regMu.RUnlock()
	for _, fn := range fns {
		if fn == nil {
			continue
		}
		rect, ok, err := fn(id)
		if err != nil {
			return Rect{}, false, err
		}
		if ok {
			return rect, true, nil
		}
	}
	return Rect{}, false, nil
}

// NodeTargetLookup resolves a retained UI node matching q by ID, TestID, Label, or Text.
type NodeTargetLookup func(q NodeTargetQuery) (NodeTargetMatch, bool, error)

type registeredTargetLookup struct {
	id uint64
	fn NodeTargetLookup
}

// RegisterNodeTargetLookup registers a node target resolver used by input click/hover/scroll
// on standalone ctl servers, returning an idempotent unregister function.
func RegisterNodeTargetLookup(fn NodeTargetLookup) func() {
	if fn == nil {
		return func() {}
	}
	regMu.Lock()
	regNextID++
	id := regNextID
	regTargets = append(regTargets, registeredTargetLookup{id: id, fn: fn})
	regMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			regMu.Lock()
			for i := range regTargets {
				if regTargets[i].id == id {
					regTargets = slices.Delete(regTargets, i, i+1)
					break
				}
			}
			regMu.Unlock()
		})
	}
}

// ResolveNodeTarget resolves a UI node target across registered standalone UI lookups.
func ResolveNodeTarget(q NodeTargetQuery) (NodeTargetMatch, bool, error) {
	regMu.RLock()
	fns := make([]NodeTargetLookup, len(regTargets))
	for i := range regTargets {
		fns[i] = regTargets[len(regTargets)-1-i].fn
	}
	regMu.RUnlock()
	for _, fn := range fns {
		if fn == nil {
			continue
		}
		m, ok, err := fn(q)
		if err != nil {
			return NodeTargetMatch{}, false, err
		}
		if ok {
			return m, true, nil
		}
	}
	return NodeTargetMatch{}, false, nil
}

// ArenaStatsLookup returns UI retained arena capacities and byte footprint.
type ArenaStatsLookup func() (nodeCap, nodeLive, textCap uint32, bytes uint64, ok bool)

type registeredArenaLookup struct {
	id uint64
	fn ArenaStatsLookup
}

// RegisterArenaStatsLookup registers a retained UI arena stats lookup used by `ctl memory`,
// returning an idempotent unregister function.
func RegisterArenaStatsLookup(fn ArenaStatsLookup) func() {
	if fn == nil {
		return func() {}
	}
	regMu.Lock()
	regNextID++
	id := regNextID
	regArenas = append(regArenas, registeredArenaLookup{id: id, fn: fn})
	regMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			regMu.Lock()
			for i := range regArenas {
				if regArenas[i].id == id {
					regArenas = slices.Delete(regArenas, i, i+1)
					break
				}
			}
			regMu.Unlock()
		})
	}
}

// LookupArenaStats queries the latest registered UI arena stats provider.
func LookupArenaStats() (nodeCap, nodeLive, textCap uint32, bytes uint64, ok bool) {
	regMu.RLock()
	fns := make([]ArenaStatsLookup, len(regArenas))
	for i := range regArenas {
		fns[i] = regArenas[len(regArenas)-1-i].fn
	}
	regMu.RUnlock()
	for _, fn := range fns {
		if fn == nil {
			continue
		}
		if nc, nl, tc, ab, hit := fn(); hit {
			return nc, nl, tc, ab, true
		}
	}
	return 0, 0, 0, 0, false
}

// ScopeMetaLookup resolves identity, callsite, and trigger metadata for a UI scope ID.
type ScopeMetaLookup func(scopeID uint32) (ScopeMeta, bool)

type registeredScopeMetaLookup struct {
	id uint64
	fn ScopeMetaLookup
}

// RegisterScopeMetaLookup registers a UI scope metadata resolver used by `ctl scopes`,
// returning an idempotent unregister function.
func RegisterScopeMetaLookup(fn ScopeMetaLookup) func() {
	if fn == nil {
		return func() {}
	}
	regMu.Lock()
	regNextID++
	id := regNextID
	regScopeMeta = append(regScopeMeta, registeredScopeMetaLookup{id: id, fn: fn})
	regMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			regMu.Lock()
			for i := range regScopeMeta {
				if regScopeMeta[i].id == id {
					regScopeMeta = slices.Delete(regScopeMeta, i, i+1)
					break
				}
			}
			regMu.Unlock()
		})
	}
}

// LookupScopeMeta queries registered UI scope metadata resolvers for scopeID.
func LookupScopeMeta(scopeID uint32) (ScopeMeta, bool) {
	if scopeID == 0 {
		return ScopeMeta{}, false
	}
	regMu.RLock()
	fns := make([]ScopeMetaLookup, len(regScopeMeta))
	for i := range regScopeMeta {
		fns[i] = regScopeMeta[len(regScopeMeta)-1-i].fn
	}
	regMu.RUnlock()
	for _, fn := range fns {
		if fn == nil {
			continue
		}
		if meta, ok := fn(scopeID); ok {
			return meta, true
		}
	}
	return ScopeMeta{}, false
}

// RegisterHooks registers dynamic RuntimeInfo / SnapshotMemory hooks used by the
// process-singleton control server, returning an idempotent unregister function.
func RegisterHooks(h Hooks) func() {
	if h.Info == nil && h.SnapshotMemory == nil {
		return func() {}
	}
	regMu.Lock()
	regNextID++
	id := regNextID
	regHooks = append(regHooks, registeredHook{id: id, h: h})
	regMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			regMu.Lock()
			for i := range regHooks {
				if regHooks[i].id == id {
					regHooks = slices.Delete(regHooks, i, i+1)
					break
				}
			}
			regMu.Unlock()
		})
	}
}

func dynamicHooks() Hooks {
	return Hooks{
		Info: func() RuntimeInfo {
			regMu.RLock()
			defer regMu.RUnlock()
			for i := len(regHooks) - 1; i >= 0; i-- {
				if regHooks[i].h.Info != nil {
					return regHooks[i].h.Info()
				}
			}
			return RuntimeInfo{}
		},
		SnapshotMemory: func(includeGoMemStats bool) probe.MemSample {
			regMu.RLock()
			defer regMu.RUnlock()
			for i := len(regHooks) - 1; i >= 0; i-- {
				if regHooks[i].h.SnapshotMemory != nil {
					return regHooks[i].h.SnapshotMemory(includeGoMemStats)
				}
			}
			var out probe.MemSample
			if includeGoMemStats {
				probe.FillGoMemStats(&out)
			}
			return out
		},
	}
}

func dispatchRegisteredCommand(cmd string, args []string, rawArgs string) (any, bool, error) {
	regMu.RLock()
	list := regCommands[cmd]
	var entry registeredCmd
	has := len(list) > 0
	if has {
		entry = list[len(list)-1]
	}
	regMu.RUnlock()
	if !has {
		return nil, false, nil
	}
	if entry.raw != nil {
		res, err := entry.raw(args, rawArgs)
		return res, true, err
	}
	if entry.fn != nil {
		res, err := entry.fn(args)
		return res, true, err
	}
	return nil, false, nil
}

func listAllCommands() []string {
	out := make([]string, len(builtinCommandNames))
	copy(out, builtinCommandNames)
	regMu.RLock()
	for name := range regCommands {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	regMu.RUnlock()
	slices.Sort(out)
	return out
}
