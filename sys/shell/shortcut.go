package shell

import (
	"errors"
	"runtime"
	"sync"

	"github.com/ekesti/etch/internal/os/accel"
	"github.com/ekesti/etch/internal/os/host"
)

// GlobalShortcutModule registers system-wide keyboard shortcuts.
type GlobalShortcutModule struct {
	mu      sync.Mutex
	next    int
	byKey   map[string]int
	byID    map[int]func()
	keyByID map[int]string
	onKeys  map[int]func(string)
	keys    map[int]string
}

// GlobalShortcutOptions describes a shortcut to GlobalShortcut.RegisterWith.
type GlobalShortcutOptions struct {
	Description string
	OnKeys      func(keys string)
}

// GlobalShortcut registers global keyboard shortcuts.
var GlobalShortcut = &GlobalShortcutModule{}

// Register calls fn on the main thread whenever acc is pressed globally.
func (g *GlobalShortcutModule) Register(acc string, fn func()) error {
	return g.RegisterWith(acc, GlobalShortcutOptions{}, fn)
}

// RegisterWith registers a global shortcut with portal description and binding feedback.
func (g *GlobalShortcutModule) RegisterWith(acc string, opts GlobalShortcutOptions, fn func()) error {
	if host.NeedsApp != nil {
		host.NeedsApp("GlobalShortcut.Register")
	}
	if host.Initialized == nil || !host.Initialized() || host.Backend == nil || host.OnMain == nil {
		return errors.New("etch: GlobalShortcut.Register called before App.Run")
	}
	a, err := accel.Parse(acc, runtime.GOOS)
	if err != nil {
		return err
	}
	key := a.String()
	g.mu.Lock()
	if g.byKey == nil {
		g.byKey, g.byID, g.keyByID = map[string]int{}, map[int]func(){}, map[int]string{}
		g.onKeys, g.keys = map[int]func(string){}, map[int]string{}
	}
	if _, ok := g.byKey[key]; ok {
		g.mu.Unlock()
		return errors.New("etch: shortcut " + key + " is already registered")
	}
	g.next++
	id := g.next
	g.byKey[key] = id
	if opts.OnKeys != nil {
		g.onKeys[id] = opts.OnKeys
	}
	g.mu.Unlock()
	if err := host.OnMainValue(func() error { return host.Backend().RegisterHotkey(id, acc, opts.Description) }); err != nil {
		g.mu.Lock()
		if g.byKey[key] == id {
			delete(g.byKey, key)
		}
		g.forgetKeys(id)
		g.mu.Unlock()
		return err
	}
	g.mu.Lock()
	if g.byKey[key] != id {
		g.forgetKeys(id)
		g.mu.Unlock()
		host.OnMain(func() { host.Backend().UnregisterHotkey(id) })
		return errors.New("etch: shortcut " + key + " was unregistered while it was being registered")
	}
	g.byID[id], g.keyByID[id] = fn, key
	g.mu.Unlock()
	return nil
}

// IsRegistered reports whether acc is currently registered by this app.
func (g *GlobalShortcutModule) IsRegistered(acc string) bool {
	a, err := accel.Parse(acc, runtime.GOOS)
	if err != nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.byKey[a.String()]
	return ok
}

// Unregister removes a registered shortcut.
func (g *GlobalShortcutModule) Unregister(acc string) {
	a, err := accel.Parse(acc, runtime.GOOS)
	if err != nil {
		return
	}
	g.mu.Lock()
	id, ok := g.byKey[a.String()]
	if ok {
		delete(g.byKey, a.String())
		delete(g.byID, id)
		delete(g.keyByID, id)
		g.forgetKeys(id)
	}
	g.mu.Unlock()
	if ok && host.Initialized != nil && host.Initialized() && host.OnMain != nil && host.Backend != nil {
		host.OnMain(func() { host.Backend().UnregisterHotkey(id) })
	}
}

// UnregisterAll removes all shortcuts registered by this app.
func (g *GlobalShortcutModule) UnregisterAll() {
	g.mu.Lock()
	var ids []int
	for id := range g.byID {
		ids = append(ids, id)
	}
	g.byKey, g.byID, g.keyByID = map[string]int{}, map[int]func(){}, map[int]string{}
	g.onKeys, g.keys = map[int]func(string){}, map[int]string{}
	g.mu.Unlock()
	if len(ids) == 0 || host.Initialized == nil || !host.Initialized() || host.OnMain == nil || host.Backend == nil {
		return
	}
	host.OnMain(func() {
		for _, id := range ids {
			host.Backend().UnregisterHotkey(id)
		}
	})
}

func (g *GlobalShortcutModule) pressed(id int) {
	g.mu.Lock()
	fn := g.byID[id]
	g.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (g *GlobalShortcutModule) forgetKeys(id int) {
	delete(g.onKeys, id)
	delete(g.keys, id)
}

func (g *GlobalShortcutModule) bound(id int, keys string) {
	g.mu.Lock()
	fn := g.onKeys[id]
	last, heard := g.keys[id]
	if fn != nil {
		g.keys[id] = keys
	}
	g.mu.Unlock()
	if fn != nil && (!heard || last != keys) {
		fn(keys)
	}
}
