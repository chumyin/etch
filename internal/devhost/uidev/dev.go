package uidev

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ekesti/etch/internal/devhost/devparam"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func init() {
	ctl.RegisterRawCommand("token", handleCtlToken)
}

var noopFn = func() {}

type devStateSlot[T any] struct {
	state *ui.State[T]
	unsub func()
}

func (s *devStateSlot[T]) Dispose() {
	if s.unsub != nil {
		s.unsub()
		s.unsub = nil
	}
}

// Persist binds s to devparam.OnReload under "ui.state."+key so its JSON-encoded
// value survives dev reloads. Unmarshaling errors during reload (for example after
// schema edits) are safely ignored so s keeps its initial value.
// Outside dev mode (devparam.IsDev() == false), Persist is a zero-cost no-op.
func Persist[T any](key string, s *ui.State[T]) func() {
	if !devparam.IsDev() || s == nil || strings.TrimSpace(key) == "" {
		return noopFn
	}
	return devparam.OnReload("ui.state."+key,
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

// UseState creates a scope-pinned ui.State[T] via ui.Use(c, ...) whose JSON value is
// preserved across dev reloads under key and automatically unregistered when the
// scope unmounts. Outside dev mode (devparam.IsDev() == false), it lowers directly to
// ui.Use(c, func() *ui.State[T] { return ui.NewState(initial) }) with zero wrapper overhead.
func UseState[T any](c *ui.Ctx, key string, initial T) *ui.State[T] {
	if !devparam.IsDev() || strings.TrimSpace(key) == "" {
		return ui.Use(c, func() *ui.State[T] { return ui.NewState(initial) })
	}
	slot := ui.Use(c, func() *devStateSlot[T] {
		st := ui.NewState(initial)
		return &devStateSlot[T]{
			state: st,
			unsub: Persist(key, st),
		}
	})
	return slot.state
}

type tokenEntry struct {
	id         uint64
	colorState *ui.State[ui.Color]
	floatState *ui.State[float32]
}

var (
	tokenMu     sync.RWMutex
	tokenNextID uint64
	colorTokens map[string][]tokenEntry
	floatTokens map[string][]tokenEntry
)

// Color registers a named ui.Color state token for zero-rebuild dev hot-patching
// via `etch ctl token` or `--watch-tokens`. Outside dev mode (devparam.IsDev() == false),
// it is a no-op returning an empty func.
func Color(name string, s *ui.State[ui.Color]) func() {
	if !devparam.IsDev() || s == nil || strings.TrimSpace(name) == "" {
		return func() {}
	}
	tokenMu.Lock()
	tokenNextID++
	id := tokenNextID
	if colorTokens == nil {
		colorTokens = make(map[string][]tokenEntry, 16)
	}
	colorTokens[name] = append(colorTokens[name], tokenEntry{id: id, colorState: s})
	tokenMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			tokenMu.Lock()
			list := colorTokens[name]
			for i := range list {
				if list[i].id == id {
					list = slices.Delete(list, i, i+1)
					break
				}
			}
			if len(list) == 0 {
				delete(colorTokens, name)
			} else {
				colorTokens[name] = list
			}
			tokenMu.Unlock()
		})
	}
}

// Float registers a named float32 state token for zero-rebuild dev hot-patching
// via `etch ctl token` or `--watch-tokens`. Outside dev mode (devparam.IsDev() == false),
// it is a no-op returning an empty func.
func Float(name string, s *ui.State[float32]) func() {
	if !devparam.IsDev() || s == nil || strings.TrimSpace(name) == "" {
		return func() {}
	}
	tokenMu.Lock()
	tokenNextID++
	id := tokenNextID
	if floatTokens == nil {
		floatTokens = make(map[string][]tokenEntry, 16)
	}
	floatTokens[name] = append(floatTokens[name], tokenEntry{id: id, floatState: s})
	tokenMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			tokenMu.Lock()
			list := floatTokens[name]
			for i := range list {
				if list[i].id == id {
					list = slices.Delete(list, i, i+1)
					break
				}
			}
			if len(list) == 0 {
				delete(floatTokens, name)
			} else {
				floatTokens[name] = list
			}
			tokenMu.Unlock()
		})
	}
}

func handleCtlToken(args []string, rawArgs string) (any, error) {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "list", "get":
		tokenMu.RLock()
		colors := make([]string, 0, len(colorTokens))
		for k := range colorTokens {
			colors = append(colors, k)
		}
		floats := make([]string, 0, len(floatTokens))
		for k := range floatTokens {
			floats = append(floats, k)
		}
		tokenMu.RUnlock()
		slices.Sort(colors)
		slices.Sort(floats)
		return map[string]any{"colors": colors, "floats": floats}, nil

	case "set":
		if len(args) < 3 {
			return nil, errors.New("usage: token set <name> <hex-color|float>")
		}
		applied, err := applySingleToken(args[1], args[2])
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
				n, err := applySingleToken(k, tv)
				if err == nil {
					total += n
				}
			case float64:
				if !math.IsNaN(tv) && !math.IsInf(tv, 0) {
					total += applyFloatToken(k, float32(tv))
				}
			}
		}
		return map[string]any{"applied": total}, nil

	default:
		return nil, fmt.Errorf("unknown token subcommand %q", sub)
	}
}

func applySingleToken(name, val string) (int, error) {
	tokenMu.RLock()
	hasColor := len(colorTokens[name]) > 0
	hasFloat := len(floatTokens[name]) > 0
	tokenMu.RUnlock()

	if c, ok := ui.ParseHexColor(val); ok && hasColor {
		tokenMu.RLock()
		list := append([]tokenEntry(nil), colorTokens[name]...)
		tokenMu.RUnlock()
		for _, e := range list {
			e.colorState.Set(c)
		}
		return len(list), nil
	}
	if f, err := strconv.ParseFloat(val, 32); err == nil && hasFloat {
		return applyFloatToken(name, float32(f)), nil
	}
	if !hasColor && !hasFloat {
		return 0, fmt.Errorf("unknown dev token %q", name)
	}
	return 0, fmt.Errorf("invalid value %q for token %q", val, name)
}

func applyFloatToken(name string, val float32) int {
	tokenMu.RLock()
	list := append([]tokenEntry(nil), floatTokens[name]...)
	tokenMu.RUnlock()
	for _, e := range list {
		e.floatState.Set(val)
	}
	return len(list)
}
