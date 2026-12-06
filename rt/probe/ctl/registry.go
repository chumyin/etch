package ctl

import (
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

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
	regHooks    []registeredHook
	regBounds   []registeredBoundsLookup

	activeMu     sync.Mutex
	activeServer atomic.Pointer[Server]
)

var builtinCommandNames = []string{
	"buckets",
	"capabilities",
	"capture",
	CmdChain,
	"commands",
	"frames",
	"jank",
	"mask",
	"memory",
	"overlay",
	"ping",
	"quit",
	"release",
	"reset",
	CmdRule,
	"scopes",
	"spans",
	"status",
	"stream",
	"summary",
	"trigger",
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
