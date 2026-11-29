package etch

import "github.com/ekesti/etch/internal/host"

// Preventable is embedded in events whose default action listeners can
// cancel.
type Preventable struct {
	prevented bool
}

// PreventDefault cancels the default action of the event.
func (p *Preventable) PreventDefault() { p.prevented = true }

// DefaultPrevented reports whether PreventDefault was called.
func (p *Preventable) DefaultPrevented() bool { return p.prevented }

// CloseEvent is passed to Window.OnClose listeners. Preventing it keeps the
// window open.
type CloseEvent struct {
	Preventable
	Window *Window
}

// QuitEvent is passed to Application.OnBeforeQuit and OnWillQuit listeners.
// Preventing it cancels the quit, unless SessionEnding is set.
type QuitEvent struct {
	Preventable
	SessionEnding bool
}

// FileDropEvent is passed to Window.OnFileDrop listeners.
type FileDropEvent struct {
	Paths []string `json:"paths"`
	X     int      `json:"x"`
	Y     int      `json:"y"`
}

type listeners[F any] struct{ host.Listeners[F] }

func (l *listeners[F]) add(fn F, once bool) func() { return l.Add(fn, once) }
func (l *listeners[F]) len() int                    { return l.Len() }

func fire(l *listeners[func()])          { host.Fire(&l.Listeners) }
func fire1[A any](l *listeners[func(A)], a A) { host.Fire1(&l.Listeners, a) }
