package etch

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	_ "github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

type devReloadSnapshot struct {
	Windows map[string]WindowState     `json:"windows,omitempty"`
	State   map[string]json.RawMessage `json:"state,omitempty"`
}

type reloadHookEntry struct {
	id      uint64
	key     string
	save    func() ([]byte, error)
	restore func([]byte) error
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

var (
	devMu         sync.Mutex
	devNextHookID uint64
	devHooks      []reloadHookEntry
	devLoaded     bool
	devPending    devReloadSnapshot
	devCtlUnsubs  []func()
)

// IsDev reports whether the process is running under an Etch dev session
// (ETCH_DEV=1, ETCH_DEV_CTL non-empty, or ETCH_DEV_STATE non-empty).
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
	return false
}

// OnReload registers state save/restore callbacks keyed by key for dev-mode
// state-handover restarts. If saved state for key was provided via
// ETCH_DEV_STATE at startup, restore is called once immediately.
// Outside dev mode (IsDev() == false), OnReload is a cheap registration with zero
// timers, goroutines, or background I/O. Returns an idempotent unregister func.
func OnReload(key string, save func() ([]byte, error), restore func([]byte) error) func() {
	if key == "" {
		return func() {}
	}
	var initialRaw json.RawMessage
	if IsDev() {
		ensureDevStateLoaded()
		devMu.Lock()
		if len(devPending.State) > 0 {
			if raw, ok := devPending.State[key]; ok {
				initialRaw = raw
				delete(devPending.State, key)
			}
		}
		devMu.Unlock()
	}

	devMu.Lock()
	devNextHookID++
	id := devNextHookID
	devHooks = append(devHooks, reloadHookEntry{
		id:      id,
		key:     key,
		save:    save,
		restore: restore,
	})
	devMu.Unlock()

	if len(initialRaw) > 0 && restore != nil {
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

func ensureDevStateLoaded() {
	devMu.Lock()
	if devLoaded {
		devMu.Unlock()
		return
	}
	devLoaded = true
	statePath := strings.TrimSpace(os.Getenv("ETCH_DEV_STATE"))
	if statePath == "" {
		devMu.Unlock()
		return
	}
	data, err := os.ReadFile(statePath)
	_ = os.Remove(statePath)
	if err == nil && len(data) > 0 {
		var snap devReloadSnapshot
		if json.Unmarshal(data, &snap) == nil {
			devPending = snap
		}
	}
	devMu.Unlock()
}

func restoreDevWindowState(key string, p *driver.WindowOptions) {
	if key == "" || p == nil || !IsDev() {
		return
	}
	ensureDevStateLoaded()
	devMu.Lock()
	st, ok := devPending.Windows[key]
	if ok {
		delete(devPending.Windows, key)
	}
	devMu.Unlock()
	if !ok || st.Width <= 0 || st.Height <= 0 {
		return
	}
	restoreWindowStateFrom(st, p, backend())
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
	withWindowsSnapshot(func(list []*Window) {
		for _, w := range list {
			if w == nil || w.native == nil || w.flyout != nil {
				continue
			}
			key := devWindowKey(w)
			st := captureWindowState(WindowState{}, w.native)
			if st.Width > 0 && st.Height > 0 {
				snap.Windows[key] = st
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

func startDevControl() {
	if IsDev() {
		ensureDevStateLoaded()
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
		ctl.RegisterCommand("windows", func(_ []string) (any, error) {
			var out []devWindowInfo
			onMain(func() {
				withWindowsSnapshot(func(list []*Window) {
					for _, w := range list {
						if w == nil || w.native == nil {
							continue
						}
						b := w.native.Bounds()
						out = append(out, devWindowInfo{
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
						})
					}
				})
			})
			return out, nil
		}),
		ctl.RegisterCommand("reload_prepare", func(args []string) (any, error) {
			var snap devReloadSnapshot
			onMain(func() {
				snap = captureDevReloadSnapshot()
			})
			noQuit := len(args) > 0 && strings.EqualFold(args[0], "noquit")
			if !noQuit {
				// Let the control server encode and flush the response line before quitting.
				time.AfterFunc(15*time.Millisecond, func() {
					App.Quit()
				})
			}
			return snap, nil
		}),
		ctl.RegisterCommand("app_quit", func(_ []string) (any, error) {
			time.AfterFunc(10*time.Millisecond, func() {
				App.Quit()
			})
			return map[string]bool{"quitting": true}, nil
		}),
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
