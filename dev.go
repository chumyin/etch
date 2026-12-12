package etch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	devclient "github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/devparam"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

const (
	vaultStatePrefix  = "etch.state."
	vaultWindowPrefix = "etch.win."
	devRestoreTTL     = 3 * time.Second
)

type devReloadSnapshot struct {
	Windows map[string]WindowState     `json:"windows,omitempty"`
	State   map[string]json.RawMessage `json:"state,omitempty"`
}

type reloadHookEntry struct {
	id       uint64
	key      string
	save     func() ([]byte, error)
	restore  func([]byte) error
	hydrated bool
}

type devWindowInfo struct {
	ID         int    `json:"id"`
	Title      string `json:"title"`
	StateKey   string `json:"state_key,omitempty"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Maximized  bool   `json:"maximized,omitempty"`
	FullScreen bool   `json:"fullscreen,omitempty"`
	Focused    bool   `json:"focused,omitempty"`
}

type devI18nInfo struct {
	Locale             string   `json:"locale"`
	ChosenLocale       string   `json:"chosen_locale,omitempty"`
	DevOverride        string   `json:"dev_override,omitempty"`
	PreferredLanguages []string `json:"preferred_languages,omitempty"`
	SupportedLanguages []string `json:"supported_languages,omitempty"`
	RightToLeft        bool     `json:"right_to_left"`
	Pseudo             bool     `json:"pseudo,omitempty"`
	Catalogs           any      `json:"catalogs,omitempty"`
}

var (
	devNowFn = time.Now

	devMu              sync.Mutex
	devNextHookID      uint64
	devHooks           []reloadHookEntry
	devLoadedStatePath string
	devPendingAt       time.Time
	devPendingState    map[string][]byte
	devPendingWindows  map[string]WindowState
	devVaultHydrated   bool
	devClaimedKeys     map[string]struct{}
	devClaimedWindows  map[string]struct{}
	devCtlUnsubs       []func()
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
		initialRaw, claimed = claimDevStatePayload(key)
	}

	devMu.Lock()
	devNextHookID++
	id := devNextHookID
	devHooks = append(devHooks, reloadHookEntry{
		id:       id,
		key:      key,
		save:     save,
		restore:  restore,
		hydrated: claimed,
	})
	devMu.Unlock()

	if claimed && len(initialRaw) > 0 && restore != nil {
		_ = restore(initialRaw)
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			devMu.Lock()
			for i := range devHooks {
				if devHooks[i].id == id {
					devHooks = slices.Delete(devHooks, i, i+1)
					break
				}
			}
			devMu.Unlock()
		})
	}
}

func expireDevPendingLocked(now time.Time) {
	if devPendingAt.IsZero() || now.Sub(devPendingAt) <= devRestoreTTL {
		return
	}
	devPendingState = nil
	devPendingWindows = nil
	devPendingAt = time.Time{}
}

func ensureDevStateLoaded() {
	statePath := strings.TrimSpace(os.Getenv("ETCH_DEV_STATE"))
	if statePath == "" {
		return
	}
	devMu.Lock()
	if statePath == devLoadedStatePath {
		devMu.Unlock()
		return
	}
	devLoadedStatePath = statePath
	data, err := os.ReadFile(statePath)
	_ = os.Remove(statePath)
	if err == nil && len(data) > 0 {
		var snap devReloadSnapshot
		if json.Unmarshal(data, &snap) == nil {
			if len(snap.State) > 0 {
				if devPendingState == nil {
					devPendingState = make(map[string][]byte, len(snap.State))
				}
				for k, raw := range snap.State {
					if _, already := devClaimedKeys[k]; already {
						continue
					}
					devPendingState[k] = append([]byte(nil), raw...)
				}
			}
			if len(snap.Windows) > 0 {
				if devPendingWindows == nil {
					devPendingWindows = make(map[string]WindowState, len(snap.Windows))
				}
				for k, ws := range snap.Windows {
					if _, already := devClaimedWindows[k]; already {
						continue
					}
					devPendingWindows[k] = ws
				}
			}
			if len(snap.State) > 0 || len(snap.Windows) > 0 {
				devPendingAt = devNowFn()
			}
		}
	}
	devMu.Unlock()
}

func hydrateDevHooksFromVault() {
	b := devclient.ActiveBackend()
	if b == nil {
		return
	}
	devMu.Lock()
	if devVaultHydrated {
		devMu.Unlock()
		return
	}
	devMu.Unlock()

	all, err := b.StateGetAll()
	if err != nil {
		return
	}

	type pendingInvoke struct {
		restore func([]byte) error
		raw     []byte
	}
	var toInvoke []pendingInvoke

	devMu.Lock()
	devVaultHydrated = true
	loadedAny := false
	for k, raw := range all {
		if len(raw) == 0 {
			continue
		}
		if restKey, ok := strings.CutPrefix(k, vaultStatePrefix); ok && restKey != "" {
			if _, claimed := devClaimedKeys[restKey]; claimed {
				continue
			}
			if _, exists := devPendingState[restKey]; !exists {
				if devPendingState == nil {
					devPendingState = make(map[string][]byte, len(all))
				}
				devPendingState[restKey] = append([]byte(nil), raw...)
				loadedAny = true
			}
			continue
		}
		if winKey, ok := strings.CutPrefix(k, vaultWindowPrefix); ok && winKey != "" {
			if _, claimed := devClaimedWindows[winKey]; claimed {
				continue
			}
			if _, exists := devPendingWindows[winKey]; !exists {
				var ws WindowState
				if json.Unmarshal(raw, &ws) == nil && ws.Width > 0 && ws.Height > 0 {
					if devPendingWindows == nil {
						devPendingWindows = make(map[string]WindowState, 4)
					}
					devPendingWindows[winKey] = ws
					loadedAny = true
				}
			}
		}
	}
	if loadedAny {
		devPendingAt = devNowFn()
	}

	expireDevPendingLocked(devNowFn())
	for i := range devHooks {
		h := &devHooks[i]
		if h.hydrated || h.restore == nil {
			continue
		}
		if _, claimed := devClaimedKeys[h.key]; claimed {
			continue
		}
		if raw, ok := devPendingState[h.key]; ok {
			delete(devPendingState, h.key)
			if devClaimedKeys == nil {
				devClaimedKeys = make(map[string]struct{}, 8)
			}
			devClaimedKeys[h.key] = struct{}{}
			h.hydrated = true
			toInvoke = append(toInvoke, pendingInvoke{restore: h.restore, raw: raw})
		}
	}
	devMu.Unlock()

	for _, item := range toInvoke {
		_ = item.restore(item.raw)
	}
}

func claimDevStatePayload(key string) ([]byte, bool) {
	ensureDevStateLoaded()

	devMu.Lock()
	expireDevPendingLocked(devNowFn())
	if _, claimed := devClaimedKeys[key]; claimed {
		devMu.Unlock()
		return nil, false
	}
	if raw, ok := devPendingState[key]; ok {
		delete(devPendingState, key)
		if devClaimedKeys == nil {
			devClaimedKeys = make(map[string]struct{}, 8)
		}
		devClaimedKeys[key] = struct{}{}
		devMu.Unlock()
		return raw, true
	}
	needDirectVault := !devVaultHydrated
	devMu.Unlock()

	if needDirectVault {
		if b := devclient.ActiveBackend(); b != nil {
			if raw, found, err := b.StateGet(vaultStatePrefix + key); err == nil && found && len(raw) > 0 {
				devMu.Lock()
				if _, claimed := devClaimedKeys[key]; claimed {
					devMu.Unlock()
					return nil, false
				}
				if devClaimedKeys == nil {
					devClaimedKeys = make(map[string]struct{}, 8)
				}
				devClaimedKeys[key] = struct{}{}
				devMu.Unlock()
				return append([]byte(nil), raw...), true
			}
		}
	}
	return nil, false
}

func restoreDevWindowState(key string, p *driver.WindowOptions) {
	if key == "" || p == nil || !IsDev() {
		return
	}
	ensureDevStateLoaded()

	devMu.Lock()
	expireDevPendingLocked(devNowFn())
	if _, claimed := devClaimedWindows[key]; claimed {
		devMu.Unlock()
		return
	}
	st, ok := devPendingWindows[key]
	if ok {
		delete(devPendingWindows, key)
		if devClaimedWindows == nil {
			devClaimedWindows = make(map[string]struct{}, 4)
		}
		devClaimedWindows[key] = struct{}{}
	}
	needDirectVault := !ok && !devVaultHydrated
	devMu.Unlock()

	if !ok && needDirectVault {
		if b := devclient.ActiveBackend(); b != nil {
			if raw, found, err := b.StateGet(vaultWindowPrefix + key); err == nil && found && len(raw) > 0 {
				var ws WindowState
				if json.Unmarshal(raw, &ws) == nil && ws.Width > 0 && ws.Height > 0 {
					devMu.Lock()
					if _, claimed := devClaimedWindows[key]; !claimed {
						if devClaimedWindows == nil {
							devClaimedWindows = make(map[string]struct{}, 4)
						}
						devClaimedWindows[key] = struct{}{}
						st = ws
						ok = true
					}
					devMu.Unlock()
				}
			}
		}
	}
	if !ok || st.Width <= 0 || st.Height <= 0 {
		return
	}
	restoreWindowStateFrom(st, p, backend())
}

// ClearReloadState discards any pending/claimed dev reload handover state in this
// process and clears the live Host State Vault if connected.
func ClearReloadState() {
	devMu.Lock()
	devLoadedStatePath = ""
	devPendingAt = time.Time{}
	devPendingState = nil
	devPendingWindows = nil
	devVaultHydrated = false
	devClaimedKeys = nil
	devClaimedWindows = nil
	for i := range devHooks {
		devHooks[i].hydrated = false
	}
	devMu.Unlock()

	devparam.Reset()
	if b := devclient.ActiveBackend(); b != nil {
		_ = b.StateClear()
	}
}

func devWindowKey(w *Window) string {
	if w.stateKey != "" {
		return w.stateKey
	}
	return fmt.Sprintf("__dev_win_%d", w.id)
}

func captureDevReloadSnapshot() devReloadSnapshot {
	snap := devReloadSnapshot{
		Windows: make(map[string]WindowState),
		State:   make(map[string]json.RawMessage),
	}
	vaultBackend := devclient.ActiveBackend()

	withWindowsSnapshot(func(list []*Window) {
		for _, w := range list {
			if w == nil || w.native == nil || w.flyout != nil {
				continue
			}
			key := devWindowKey(w)
			st := captureWindowState(WindowState{}, w.native)
			if st.Width > 0 && st.Height > 0 {
				snap.Windows[key] = st
				if vaultBackend != nil {
					if winJSON, merr := json.Marshal(st); merr == nil {
						_ = vaultBackend.StatePut(vaultWindowPrefix+key, winJSON)
					}
				}
			}
		}
	})

	devMu.Lock()
	hooks := append([]reloadHookEntry(nil), devHooks...)
	devMu.Unlock()
	for _, h := range hooks {
		if h.save == nil {
			continue
		}
		b, err := h.save()
		if err != nil || len(b) == 0 {
			continue
		}
		if vaultBackend != nil {
			_ = vaultBackend.StatePut(vaultStatePrefix+h.key, b)
		}
		if json.Valid(b) {
			snap.State[h.key] = json.RawMessage(append([]byte(nil), b...))
		} else if encoded, merr := json.Marshal(string(b)); merr == nil {
			snap.State[h.key] = encoded
		}
	}
	if len(snap.Windows) == 0 {
		snap.Windows = nil
	}
	if len(snap.State) == 0 {
		snap.State = nil
	}
	return snap
}

func devWindowSnapshot(w *Window) devWindowInfo {
	b := w.native.Bounds()
	return devWindowInfo{
		ID:         w.id,
		Title:      w.Title(),
		StateKey:   w.stateKey,
		X:          b.X,
		Y:          b.Y,
		Width:      b.Width,
		Height:     b.Height,
		Maximized:  w.native.IsMaximized(),
		FullScreen: w.native.IsFullScreen(),
		Focused:    w.native.IsFocused(),
	}
}

func handleDevWindowsCommand(args []string) (any, error) {
	if len(args) == 0 {
		var out []devWindowInfo
		onMain(func() {
			withWindowsSnapshot(func(list []*Window) {
				for _, w := range list {
					if w != nil && w.native != nil {
						out = append(out, devWindowSnapshot(w))
					}
				}
			})
		})
		return out, nil
	}
	if !strings.EqualFold(args[0], "resize") {
		return nil, fmt.Errorf("unknown windows subcommand %q (usage: windows [resize <width> <height> [id]])", args[0])
	}
	if len(args) != 3 && len(args) != 4 {
		return nil, errors.New("usage: windows resize <width> <height> [id]")
	}
	width, err := strconv.Atoi(args[1])
	if err != nil || width <= 0 {
		return nil, fmt.Errorf("invalid resize width %q", args[1])
	}
	height, err := strconv.Atoi(args[2])
	if err != nil || height <= 0 {
		return nil, fmt.Errorf("invalid resize height %q", args[2])
	}
	var targetID int
	if len(args) == 4 {
		targetID, err = strconv.Atoi(args[3])
		if err != nil || targetID <= 0 {
			return nil, fmt.Errorf("invalid window id %q", args[3])
		}
	}

	var out []devWindowInfo
	onMain(func() {
		withWindowsSnapshot(func(list []*Window) {
			var target *Window
			for _, w := range list {
				if w == nil || w.native == nil {
					continue
				}
				if targetID > 0 {
					if w.id == targetID {
						target = w
						break
					}
					continue
				}
				if w.flyout == nil {
					target = w
					break
				}
			}
			if target == nil {
				return
			}
			b := target.native.Bounds()
			b.Width = width
			b.Height = height
			target.native.SetBounds(b)
			out = []devWindowInfo{devWindowSnapshot(target)}
		})
	})
	if len(out) == 0 {
		if targetID > 0 {
			return nil, fmt.Errorf("window #%d not found", targetID)
		}
		return nil, errors.New("no open window available to resize")
	}
	return out, nil
}

func devI18nSnapshot() devI18nInfo {
	var info devI18nInfo
	if host.LocaleCurrent != nil {
		info.Locale = host.LocaleCurrent()
	}
	if host.LocaleChosen != nil {
		info.ChosenLocale = host.LocaleChosen()
	}
	if host.LocaleDevOverride != nil {
		info.DevOverride = host.LocaleDevOverride()
	}
	if host.LocalePreferred != nil {
		info.PreferredLanguages = host.LocalePreferred()
	}
	if host.LocaleLanguages != nil {
		info.SupportedLanguages = host.LocaleLanguages()
	}
	if host.LocaleRTL != nil {
		info.RightToLeft = host.LocaleRTL()
	}
	if strings.EqualFold(info.Locale, "en-XA") || strings.EqualFold(info.Locale, "ar-XB") {
		info.Pseudo = true
	}
	if host.I18nStats != nil {
		info.Catalogs = host.I18nStats()
	}
	return info
}

func handleDevI18nCommand(args []string) (any, error) {
	if len(args) == 0 || strings.EqualFold(args[0], "status") || strings.EqualFold(args[0], "get") {
		var out devI18nInfo
		onMain(func() {
			out = devI18nSnapshot()
		})
		if out.Locale == "" && !isMainThread() {
			out = devI18nSnapshot()
		}
		return out, nil
	}
	if strings.EqualFold(args[0], "locale") {
		if len(args) != 2 {
			return nil, errors.New("usage: i18n locale <tag|reset>")
		}
		tag := strings.TrimSpace(args[1])
		if strings.EqualFold(tag, "reset") || strings.EqualFold(tag, "clear") || strings.EqualFold(tag, "system") {
			tag = ""
		}
		if host.LocaleSetDevOverride == nil {
			return nil, errors.New("locale subsystem not initialized")
		}
		if err := host.LocaleSetDevOverride(tag); err != nil {
			return nil, err
		}
		var out devI18nInfo
		onMain(func() {
			out = devI18nSnapshot()
		})
		if out.Locale == "" && !isMainThread() {
			out = devI18nSnapshot()
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown i18n subcommand %q (usage: i18n [locale <tag|reset>])", args[0])
}

func startDevControl() {
	if IsDev() {
		ensureDevStateLoaded()
		hydrateDevHooksFromVault()
	}
	if ctl.EnvAddr() == "" {
		return
	}
	srv, err := ctl.StartEnv(probe.Default())
	if err != nil || srv == nil {
		return
	}

	devMu.Lock()
	already := len(devCtlUnsubs) > 0
	devMu.Unlock()
	if already {
		return
	}

	unsubs := []func(){
		ctl.RegisterCommand("windows", handleDevWindowsCommand),
		ctl.RegisterCommand("i18n", handleDevI18nCommand),
		ctl.RegisterCommand(ctl.CmdSession, func(args []string) (any, error) {
			if len(args) == 0 {
				return nil, errors.New("usage: session <reload-prepare [noquit]|reload-clear|quit [reloading]>")
			}
			sub := strings.ToLower(args[0])
			switch sub {
			case "reload-prepare":
				var snap devReloadSnapshot
				onMain(func() {
					snap = captureDevReloadSnapshot()
				})
				noQuit := len(args) > 1 && strings.EqualFold(args[1], "noquit")
				if !noQuit {
					// Let the control server encode and flush the response line before quitting.
					time.AfterFunc(15*time.Millisecond, func() {
						App.quitForReload()
					})
				}
				return snap, nil
			case "reload-clear":
				ClearReloadState()
				return map[string]bool{"cleared": true}, nil
			case "quit":
				reloading := len(args) > 1 && strings.EqualFold(args[1], "reloading")
				time.AfterFunc(10*time.Millisecond, func() {
					App.quitWith(reloading)
				})
				return map[string]bool{"quitting": true}, nil
			default:
				return nil, fmt.Errorf("unknown session subcommand %q (expected reload-prepare|reload-clear|quit)", sub)
			}
		}),
		ctl.RegisterRawCommand("devparam", devparam.HandleCtlCommand),
	}

	devMu.Lock()
	devCtlUnsubs = append(devCtlUnsubs, unsubs...)
	devMu.Unlock()
}

func stopDevControl() {
	devMu.Lock()
	unsubs := append([]func(){}, devCtlUnsubs...)
	devCtlUnsubs = nil
	devMu.Unlock()
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
	_ = ctl.CloseActive()
}
