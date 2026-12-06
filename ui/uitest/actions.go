package uitest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// MoveTo moves the synthetic pointer to (x, y) in DIPs and steps one frame.
func (tv *TestView) MoveTo(x, y float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y})
	tv.StepFrame(16 * time.Millisecond)
}

// Hover moves the synthetic pointer onto the center of n and steps one frame.
func (tv *TestView) Hover(n Node) {
	cx, cy := n.Center()
	tv.MoveTo(cx, cy)
}

// ClickAt dispatches a primary mouse move, press, release, and frame step at (x, y) in DIPs.
func (tv *TestView) ClickAt(x, y float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y})
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Clicks: 1})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
}

// Click dispatches a primary click at the center of n.
func (tv *TestView) Click(n Node) {
	cx, cy := n.Center()
	tv.ClickAt(cx, cy)
}

// DoubleClick dispatches two rapid primary clicks at the center of n.
func (tv *TestView) DoubleClick(n Node) {
	if tv == nil || tv.Harness == nil {
		return
	}
	cx, cy := n.Center()
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: cx, Y: cy})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: cx, Y: cy, Button: 0, Clicks: 1})
	tv.Advance(32 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 2})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: cx, Y: cy, Button: 0, Clicks: 2})
	tv.StepFrame(16 * time.Millisecond)
}

// Drag presses at (fromX, fromY), interpolates pointer motion to (toX, toY), releases, and steps a frame.
func (tv *TestView) Drag(fromX, fromY, toX, toY float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: fromX, Y: fromY})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: fromX, Y: fromY, Button: 0, Clicks: 1})
	const steps = 4
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		tv.Advance(16 * time.Millisecond)
		tv.SendEvent(input.SurfaceEvent{
			Kind: input.PointerMove,
			X:    fromX + (toX-fromX)*t,
			Y:    fromY + (toY-fromY)*t,
		})
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: toX, Y: toY, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
}

// Wheel dispatches a smooth scroll wheel event at (x, y) and steps one frame.
func (tv *TestView) Wheel(x, y, dx, dy float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y})
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{
		Kind:    input.PointerScroll,
		X:       x,
		Y:       y,
		DX:      dx,
		DY:      dy,
		Precise: true,
	})
	tv.StepFrame(16 * time.Millisecond)
}

// PressKey sends KeyPressed followed by KeyReleased with optional modifier bitmasks, then steps one frame.
func (tv *TestView) PressKey(key input.Key, mods ...input.Modifiers) {
	if tv == nil || tv.Harness == nil {
		return
	}
	var m input.Modifiers
	for _, mod := range mods {
		m |= mod
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: key, Mods: m})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyReleased, Key: key, Mods: m})
	tv.StepFrame(16 * time.Millisecond)
}

// TypeText delivers a committed text input string and steps one frame.
func (tv *TestView) TypeText(s string) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: s})
	tv.StepFrame(16 * time.Millisecond)
}

// Focus moves keyboard focus onto key and steps one frame.
func (tv *TestView) Focus(key ui.NodeKey) {
	if tv == nil || tv.View == nil {
		return
	}
	tv.View.Focus(key)
	tv.StepFrame(16 * time.Millisecond)
}

// Tab dispatches a Tab (or Shift+Tab when shift is true) key press and steps one frame.
func (tv *TestView) Tab(shift bool) {
	if shift {
		tv.PressKey(input.KeyTab, input.ModShift)
		return
	}
	tv.PressKey(input.KeyTab)
}

// SetAccessibility enables or disables accessibility tree emission on the surface and steps a frame.
func (tv *TestView) SetAccessibility(on bool) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Harness.SetAccessibility(on)
	tv.StepFrame(16 * time.Millisecond)
}

// AccessTree returns the latest synchronized accessibility tree, enabling AT if inactive.
func (tv *TestView) AccessTree() *input.AccessTree {
	return tv.ensureAccessSynced()
}

// Announcements returns non-empty accessibility announcements recorded by the mock surface.
func (tv *TestView) Announcements() []string {
	if tv == nil || tv.Harness == nil {
		return nil
	}
	return tv.Harness.Announcements()
}

// Alerts returns non-empty accessibility alerts recorded by the mock surface.
func (tv *TestView) Alerts() []string {
	if tv == nil || tv.Harness == nil {
		return nil
	}
	return tv.Harness.Alerts()
}

// ClearAnnouncements discards previously recorded announcements and alerts.
func (tv *TestView) ClearAnnouncements() {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Harness.ClearAnnouncements()
}

// DispatchAccessAction sends an accessibility action for node id and steps one frame.
func (tv *TestView) DispatchAccessAction(id uint64, action input.AccessActionKind) input.EventOutcome {
	if tv == nil || tv.Harness == nil {
		return 0
	}
	tv.Advance(time.Millisecond)
	out := tv.SendEvent(input.SurfaceEvent{
		Kind:   input.AccessAction,
		ID:     id,
		Action: action,
	})
	tv.StepFrame(16 * time.Millisecond)
	return out
}

// OverrideEnv applies dev environment overrides to the surface and steps one frame.
func (tv *TestView) OverrideEnv(ov engine.EnvOverride) {
	if tv == nil || tv.Harness == nil || tv.Harness.Surface == nil {
		return
	}
	tv.Harness.Surface.SetEnvOverride(ov)
	tv.StepFrame(16 * time.Millisecond)
}

// SetDark toggles dark-mode environment override and steps one frame.
func (tv *TestView) SetDark(dark bool) {
	tv.OverrideEnv(engine.EnvOverride{Dark: &dark})
}

// SetRTL toggles right-to-left environment override and steps one frame.
func (tv *TestView) SetRTL(rtl bool) {
	tv.OverrideEnv(engine.EnvOverride{RightToLeft: &rtl})
}

// SetTextScale sets the accessibility text scale override and steps one frame.
func (tv *TestView) SetTextScale(scale float64) {
	tv.OverrideEnv(engine.EnvOverride{TextScale: &scale})
}

// SetHighContrast toggles the high-contrast accessibility preference override and steps one frame.
func (tv *TestView) SetHighContrast(hc bool) {
	tv.OverrideEnv(engine.EnvOverride{HighContrast: &hc})
}

// WaitTasksCtx drives frames until all ui.Task goroutines on tv finish and animations settle, or ctx expires.
func (tv *TestView) WaitTasksCtx(ctx context.Context) error {
	if tv == nil || tv.View == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		tv.StepFrame(16 * time.Millisecond)
		if tv.View.ActiveTasks() == 0 {
			tv.Settle(30)
			if tv.View.ActiveTasks() == 0 {
				return nil
			}
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("uitest WaitTasksCtx (%d active tasks): %w", tv.View.ActiveTasks(), err)
		}
		time.Sleep(time.Millisecond)
	}
}

// WaitTasks blocks until all ui.Task goroutines complete and UI state settles, failing t on timeout.
func (tv *TestView) WaitTasks(t testing.TB, timeout time.Duration) {
	t.Helper()
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := tv.WaitTasksCtx(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
