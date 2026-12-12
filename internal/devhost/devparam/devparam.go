// Package devparam provides Etch dev-session state handover, Tier 0 live-patch
// literal access, and dev-session detection. It lives under internal/devhost so
// root package etch stays free of dev-CLI and compiler-overlay plumbing.
package devparam

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	devclient "github.com/ekesti/etch/internal/devhost/client"
	lowdevparam "github.com/ekesti/etch/internal/devparam"
)

const (
	// VaultStatePrefix is the key prefix for user OnReload state entries in the Host State Vault.
	VaultStatePrefix = "etch.state."
	// VaultWindowPrefix is the key prefix for saved window geometry entries in the Host State Vault.
	VaultWindowPrefix = "etch.win."

	devRestoreTTL = 3 * time.Second
)

// DevParamScalar constrains all scalar types (including user-defined named
// types with matching underlying types) eligible for Tier 0 live-patching.
type DevParamScalar = lowdevparam.Scalar

// DevParam reads a live-patchable literal slot indexed by id, returning any
// active runtime override converted to T, or def when unpatched. Call sites are
// emitted by `etch dev`'s Tier 0 instrumentation overlay.
func DevParam[T DevParamScalar](id uint32, def T) T {
	return lowdevparam.Get(id, def)
}

type reloadSnapshot struct {
	Windows map[string]json.RawMessage `json:"windows,omitempty"`
	State   map[string]json.RawMessage `json:"state,omitempty"`
}

type reloadHookEntry struct {
	id       uint64
	key      string
	save     func() ([]byte, error)
	restore  func([]byte) error
	hydrated bool
}

var (
	nowFn = time.Now

	mu             sync.Mutex
	nextHookID     uint64
	hooks          []reloadHookEntry
	loadedPath     string
	pendingAt      time.Time
	pendingState   map[string][]byte
	pendingWindows map[string]json.RawMessage
	vaultHydrated  bool
	claimedKeys    map[string]struct{}
	claimedWindows map[string]struct{}
)

// IsDev reports whether the process is running under an Etch dev session
// (ETCH_DEV=1, ETCH_DEV_CTL non-empty, ETCH_DEV_STATE non-empty, or ETCH_DEV_HOST non-empty).
func IsDev() bool {
	if os.Getenv("ETCH_DEV") == "1" {
		return true
	}
	if strings.TrimSpace(os.Getenv("ETCH_DEV_CTL")) != "" {
		return true
	}
	if strings.TrimSpace(os.Getenv("ETCH_DEV_STATE")) != "" {
		return true
	}
	if strings.TrimSpace(os.Getenv("ETCH_DEV_HOST")) != "" {
		return true
	}
	return false
}

// OnReload registers state save/restore callbacks keyed by key for dev-mode
// state-handover restarts. If saved state for key is pending from ETCH_DEV_STATE
// or the live Host State Vault (and has not yet been claimed or expired), restore
// is invoked once immediately.
// Outside dev mode (IsDev() == false), OnReload is a cheap registration with zero
// timers, goroutines, or background I/O. Returns an idempotent unregister func.
func OnReload(key string, save func() ([]byte, error), restore func([]byte) error) func() {
	if key == "" {
		return func() {}
	}
	var (
		initialRaw []byte
		claimed    bool
	)
	if IsDev() {
		initialRaw, claimed = claimStatePayload(key)
	}

	mu.Lock()
	nextHookID++
	id := nextHookID
	hooks = append(hooks, reloadHookEntry{
		id:       id,
		key:      key,
		save:     save,
		restore:  restore,
		hydrated: claimed,
	})
	mu.Unlock()

	if claimed && len(initialRaw) > 0 && restore != nil {
		_ = restore(initialRaw)
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			mu.Lock()
			for i := range hooks {
				if hooks[i].id == id {
					hooks = slices.Delete(hooks, i, i+1)
					break
				}
			}
			mu.Unlock()
		})
	}
}

func expirePendingLocked(now time.Time) {
	if pendingAt.IsZero() || now.Sub(pendingAt) <= devRestoreTTL {
		return
	}
	pendingState = nil
	pendingWindows = nil
	pendingAt = time.Time{}
}

// EnsureStateLoaded reads and deletes the one-shot ETCH_DEV_STATE snapshot file once.
func EnsureStateLoaded() {
	statePath := strings.TrimSpace(os.Getenv("ETCH_DEV_STATE"))
	if statePath == "" {
		return
	}
	mu.Lock()
	if statePath == loadedPath {
		mu.Unlock()
		return
	}
	loadedPath = statePath
	data, err := os.ReadFile(statePath)
	_ = os.Remove(statePath)
	if err == nil && len(data) > 0 {
		var snap reloadSnapshot
		if json.Unmarshal(data, &snap) == nil {
			if len(snap.State) > 0 {
				if pendingState == nil {
					pendingState = make(map[string][]byte, len(snap.State))
				}
				for k, raw := range snap.State {
					if _, already := claimedKeys[k]; already {
						continue
					}
					pendingState[k] = append([]byte(nil), raw...)
				}
			}
			if len(snap.Windows) > 0 {
				if pendingWindows == nil {
					pendingWindows = make(map[string]json.RawMessage, len(snap.Windows))
				}
				for k, raw := range snap.Windows {
					if _, already := claimedWindows[k]; already {
						continue
					}
					pendingWindows[k] = append(json.RawMessage(nil), raw...)
				}
			}
			if len(snap.State) > 0 || len(snap.Windows) > 0 {
				pendingAt = nowFn()
			}
		}
	}
	mu.Unlock()
}

// HydrateFromVault loads pending state and window snapshots from the live Host State Vault
// and invokes any matching registered OnReload hooks once.
func HydrateFromVault() {
	b := devclient.ActiveBackend()
	if b == nil {
		return
	}
	mu.Lock()
	if vaultHydrated {
		mu.Unlock()
		return
	}
	mu.Unlock()

	all, err := b.StateGetAll()
	if err != nil {
		return
	}

	type pendingInvoke struct {
		restore func([]byte) error
		raw     []byte
	}
	var toInvoke []pendingInvoke

	mu.Lock()
	vaultHydrated = true
	loadedAny := false
	for k, raw := range all {
		if len(raw) == 0 {
			continue
		}
		if restKey, ok := strings.CutPrefix(k, VaultStatePrefix); ok && restKey != "" {
			if _, claimed := claimedKeys[restKey]; claimed {
				continue
			}
			if _, exists := pendingState[restKey]; !exists {
				if pendingState == nil {
					pendingState = make(map[string][]byte, len(all))
				}
				pendingState[restKey] = append([]byte(nil), raw...)
				loadedAny = true
			}
			continue
		}
		if winKey, ok := strings.CutPrefix(k, VaultWindowPrefix); ok && winKey != "" {
			if _, claimed := claimedWindows[winKey]; claimed {
				continue
			}
			if _, exists := pendingWindows[winKey]; !exists {
				if pendingWindows == nil {
					pendingWindows = make(map[string]json.RawMessage, 4)
				}
				pendingWindows[winKey] = append(json.RawMessage(nil), raw...)
				loadedAny = true
			}
		}
	}
	if loadedAny {
		pendingAt = nowFn()
	}

	expirePendingLocked(nowFn())
	for i := range hooks {
		h := &hooks[i]
		if h.hydrated || h.restore == nil {
			continue
		}
		if _, claimed := claimedKeys[h.key]; claimed {
			continue
		}
		if raw, ok := pendingState[h.key]; ok {
			delete(pendingState, h.key)
			if claimedKeys == nil {
				claimedKeys = make(map[string]struct{}, 8)
			}
			claimedKeys[h.key] = struct{}{}
			h.hydrated = true
			toInvoke = append(toInvoke, pendingInvoke{restore: h.restore, raw: raw})
		}
	}
	mu.Unlock()

	for _, item := range toInvoke {
		_ = item.restore(item.raw)
	}
}

func claimStatePayload(key string) ([]byte, bool) {
	EnsureStateLoaded()

	mu.Lock()
	expirePendingLocked(nowFn())
	if _, claimed := claimedKeys[key]; claimed {
		mu.Unlock()
		return nil, false
	}
	if raw, ok := pendingState[key]; ok {
		delete(pendingState, key)
		if claimedKeys == nil {
			claimedKeys = make(map[string]struct{}, 8)
		}
		claimedKeys[key] = struct{}{}
		mu.Unlock()
		return raw, true
	}
	needDirectVault := !vaultHydrated
	mu.Unlock()

	if needDirectVault {
		if b := devclient.ActiveBackend(); b != nil {
			if raw, found, err := b.StateGet(VaultStatePrefix + key); err == nil && found && len(raw) > 0 {
				mu.Lock()
				if _, claimed := claimedKeys[key]; claimed {
					mu.Unlock()
					return nil, false
				}
				if claimedKeys == nil {
					claimedKeys = make(map[string]struct{}, 8)
				}
				claimedKeys[key] = struct{}{}
				mu.Unlock()
				return append([]byte(nil), raw...), true
			}
		}
	}
	return nil, false
}

// ClaimWindowState returns the raw JSON window state for key at most once within the restore TTL.
func ClaimWindowState(key string) ([]byte, bool) {
	if key == "" || !IsDev() {
		return nil, false
	}
	EnsureStateLoaded()

	mu.Lock()
	expirePendingLocked(nowFn())
	if _, claimed := claimedWindows[key]; claimed {
		mu.Unlock()
		return nil, false
	}
	raw, ok := pendingWindows[key]
	if ok {
		delete(pendingWindows, key)
		if claimedWindows == nil {
			claimedWindows = make(map[string]struct{}, 4)
		}
		claimedWindows[key] = struct{}{}
	}
	needDirectVault := !ok && !vaultHydrated
	mu.Unlock()

	if !ok && needDirectVault {
		if b := devclient.ActiveBackend(); b != nil {
			if vraw, found, err := b.StateGet(VaultWindowPrefix + key); err == nil && found && len(vraw) > 0 {
				mu.Lock()
				if _, claimed := claimedWindows[key]; !claimed {
					if claimedWindows == nil {
						claimedWindows = make(map[string]struct{}, 4)
					}
					claimedWindows[key] = struct{}{}
					raw = append(json.RawMessage(nil), vraw...)
					ok = true
				}
				mu.Unlock()
			}
		}
	}
	if !ok || len(raw) == 0 {
		return nil, false
	}
	return raw, true
}

// CaptureState runs all registered OnReload save hooks, persists them to the
// active Host State Vault if connected, and returns the captured JSON map.
func CaptureState() map[string]json.RawMessage {
	vaultBackend := devclient.ActiveBackend()
	mu.Lock()
	snapHooks := append([]reloadHookEntry(nil), hooks...)
	mu.Unlock()

	if len(snapHooks) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(snapHooks))
	for _, h := range snapHooks {
		if h.save == nil {
			continue
		}
		b, err := h.save()
		if err != nil || len(b) == 0 {
			continue
		}
		if vaultBackend != nil {
			_ = vaultBackend.StatePut(VaultStatePrefix+h.key, b)
		}
		if json.Valid(b) {
			out[h.key] = json.RawMessage(append([]byte(nil), b...))
		} else if encoded, merr := json.Marshal(string(b)); merr == nil {
			out[h.key] = encoded
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ClearReloadState discards any pending/claimed dev reload handover state in this
// process and clears the live Host State Vault if connected.
func ClearReloadState() {
	mu.Lock()
	loadedPath = ""
	pendingAt = time.Time{}
	pendingState = nil
	pendingWindows = nil
	vaultHydrated = false
	claimedKeys = nil
	claimedWindows = nil
	for i := range hooks {
		hooks[i].hydrated = false
	}
	mu.Unlock()

	lowdevparam.Reset()
	if b := devclient.ActiveBackend(); b != nil {
		_ = b.StateClear()
	}
}

// ResetForTest clears all hooks and pending reload state and restores the clock.
func ResetForTest() {
	mu.Lock()
	hooks = nil
	loadedPath = ""
	pendingAt = time.Time{}
	pendingState = nil
	pendingWindows = nil
	vaultHydrated = false
	claimedKeys = nil
	claimedWindows = nil
	nowFn = time.Now
	mu.Unlock()
}

// SetNowFnForTest overrides the clock used for dev reload TTL checks and returns
// a restore function.
func SetNowFnForTest(fn func() time.Time) func() {
	mu.Lock()
	prev := nowFn
	nowFn = fn
	mu.Unlock()
	return func() {
		mu.Lock()
		nowFn = prev
		mu.Unlock()
	}
}
