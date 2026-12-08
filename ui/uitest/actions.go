package uitest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// EnvOverride selectively overrides fields of the surface input.Env in tests.
type EnvOverride struct {
	Dark         *bool
	RightToLeft  *bool
	HighContrast *bool
	ReduceMotion *bool
	TextScale    *float64
	Scale        *float64
}

// MoveTo moves the synthetic pointer to (x, y) in DIPs and steps one frame.
func (tv *TestView) MoveTo(x, y float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y})
	tv.StepFrame(16 * time.Millisecond)
}

// Move is an alias for MoveTo.
func (tv *TestView) Move(x, y float64) { tv.MoveTo(x, y) }

// Down dispatches a PointerDown event at (x, y) in DIPs (default button 0) and steps one frame.
func (tv *TestView) Down(x, y float64, button ...int) {
	if tv == nil || tv.Harness == nil {
		return
	}
	btn := 0
	if len(button) > 0 {
		btn = button[0]
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: btn, Buttons: 1 << uint(btn), Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
}

// Up dispatches a PointerUp event at (x, y) in DIPs (default button 0) and steps one frame.
func (tv *TestView) Up(x, y float64, button ...int) {
	if tv == nil || tv.Harness == nil {
		return
	}
	btn := 0
	if len(button) > 0 {
		btn = button[0]
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: btn, Clicks: 1})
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

// ClickTestID finds testID and clicks its center.
func (tv *TestView) ClickTestID(t testing.TB, testID string) {
	t.Helper()
	tv.Click(tv.MustFindByTestID(t, testID))
}

// RightClickAt dispatches a secondary mouse click (ButtonSecondary) at (x, y) in DIPs and steps one frame.
func (tv *TestView) RightClickAt(x, y float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y})
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: input.ButtonSecondary, Clicks: 1})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: input.ButtonSecondary, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
}

// RightClick dispatches a secondary mouse click at the center of n.
func (tv *TestView) RightClick(n Node) {
	cx, cy := n.Center()
	tv.RightClickAt(cx, cy)
}

// DoubleClickAt dispatches two rapid primary clicks at (x, y) in DIPs.
func (tv *TestView) DoubleClickAt(x, y float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Clicks: 1})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0, Clicks: 1})
	tv.Advance(32 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Clicks: 2})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0, Clicks: 2})
	tv.StepFrame(16 * time.Millisecond)
}

// DoubleClick dispatches two rapid primary clicks at the center of n.
func (tv *TestView) DoubleClick(n Node) {
	cx, cy := n.Center()
	tv.DoubleClickAt(cx, cy)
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

// Scroll is an alias for Wheel.
func (tv *TestView) Scroll(x, y, dx, dy float64) { tv.Wheel(x, y, dx, dy) }

func combineMods(mods []input.Modifiers) input.Modifiers {
	var m input.Modifiers
	for _, mod := range mods {
		m |= mod
	}
	return m
}

// KeyDown sends KeyPressed with optional modifier bitmasks and steps one frame.
func (tv *TestView) KeyDown(key input.Key, mods ...input.Modifiers) {
	if tv == nil || tv.Harness == nil {
		return
	}
	m := combineMods(mods)
	txt := printableASCIIKeyText(key, m)
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: key, Mods: m, Text: txt})
	tv.StepFrame(16 * time.Millisecond)
}

// KeyUp sends KeyReleased with optional modifier bitmasks and steps one frame.
func (tv *TestView) KeyUp(key input.Key, mods ...input.Modifiers) {
	if tv == nil || tv.Harness == nil {
		return
	}
	m := combineMods(mods)
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyReleased, Key: key, Mods: m})
	tv.StepFrame(16 * time.Millisecond)
}

// PressKey sends KeyPressed followed by KeyReleased with optional modifier bitmasks, then steps one frame.
// For printable ASCII keys without Ctrl/Alt/Super modifiers, Text is populated automatically.
func (tv *TestView) PressKey(key input.Key, mods ...input.Modifiers) {
	if tv == nil || tv.Harness == nil {
		return
	}
	m := combineMods(mods)
	txt := printableASCIIKeyText(key, m)
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: key, Mods: m, Text: txt})
	tv.Advance(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyReleased, Key: key, Mods: m})
	tv.StepFrame(16 * time.Millisecond)
}

func printableASCIIKeyText(key input.Key, mods input.Modifiers) string {
	if mods&(input.ModCtrl|input.ModAlt|input.ModSuper) != 0 {
		return ""
	}
	shift := mods&input.ModShift != 0
	if key >= input.KeyA && key <= input.KeyZ {
		base := byte('a')
		if shift {
			base = 'A'
		}
		return string(base + byte(key-input.KeyA))
	}
	if key >= input.Key0 && key <= input.Key9 && !shift {
		return string(byte('0') + byte(key-input.Key0))
	}
	if key == input.KeySpace {
		return " "
	}
	return ""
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

// Text is an alias for TypeText.
func (tv *TestView) Text(s string) { tv.TypeText(s) }

// TypeInto clicks the node matching testID to focus it and types s.
func (tv *TestView) TypeInto(t testing.TB, testID, s string) {
	t.Helper()
	n := tv.MustFindByTestID(t, testID)
	tv.Click(n)
	tv.TypeText(s)
}

// Focus moves keyboard focus onto key and steps one frame.
func (tv *TestView) Focus(key ui.NodeKey) {
	if tv == nil || tv.View == nil {
		return
	}
	tv.View.Focus(key)
	tv.StepFrame(16 * time.Millisecond)
}

// FocusTestID finds testID and focuses its UI node.
func (tv *TestView) FocusTestID(t testing.TB, testID string) {
	t.Helper()
	n := tv.MustFindByTestID(t, testID)
	tv.Focus(n.Key)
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

// Announcements returns non-empty accessibility announcements recorded by the harness.
func (tv *TestView) Announcements() []string {
	if tv == nil || tv.Harness == nil {
		return nil
	}
	return tv.Harness.Announcements()
}

// Alerts returns non-empty accessibility alerts recorded by the harness.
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
func (tv *TestView) OverrideEnv(ov EnvOverride) {
	if tv == nil || tv.Harness == nil || tv.Harness.Surface == nil {
		return
	}
	h := tv.Harness
	if !h.hasBaseEnv {
		h.baseEnv = h.Surface.Env()
		h.hasBaseEnv = true
	}
	env := h.baseEnv
	var mask input.EnvMask
	if ov.Dark != nil {
		h.override.Dark = ov.Dark
	}
	if ov.RightToLeft != nil {
		h.override.RightToLeft = ov.RightToLeft
	}
	if ov.HighContrast != nil {
		h.override.HighContrast = ov.HighContrast
	}
	if ov.ReduceMotion != nil {
		h.override.ReduceMotion = ov.ReduceMotion
	}
	if ov.TextScale != nil {
		h.override.TextScale = ov.TextScale
	}
	if ov.Scale != nil {
		h.override.Scale = ov.Scale
	}
	if h.override.Dark != nil {
		env.Dark = *h.override.Dark
		mask |= input.EnvDark
	}
	if h.override.RightToLeft != nil {
		env.RightToLeft = *h.override.RightToLeft
		mask |= input.EnvRightToLeft
	}
	if h.override.HighContrast != nil {
		env.Preferences.HighContrast = *h.override.HighContrast
		mask |= input.EnvPreferences
	}
	if h.override.ReduceMotion != nil {
		env.Preferences.ReduceMotion = *h.override.ReduceMotion
		mask |= input.EnvPreferences
	}
	if h.override.TextScale != nil {
		env.Preferences.TextScale = *h.override.TextScale
		mask |= input.EnvPreferences
	}
	if h.override.Scale != nil {
		env.Scale = *h.override.Scale
		mask |= input.EnvScale
	}
	h.Surface.SetEnv(env, mask)
	h.pending.Store(true)
	tv.StepFrame(16 * time.Millisecond)
}

// SetDark toggles dark-mode environment override and steps one frame.
func (tv *TestView) SetDark(dark bool) {
	tv.OverrideEnv(EnvOverride{Dark: &dark})
}

// SetRTL toggles right-to-left environment override and steps one frame.
func (tv *TestView) SetRTL(rtl bool) {
	tv.OverrideEnv(EnvOverride{RightToLeft: &rtl})
}

// SetTextScale sets the accessibility text scale override and steps one frame.
func (tv *TestView) SetTextScale(scale float64) {
	tv.OverrideEnv(EnvOverride{TextScale: &scale})
}

// SetHighContrast toggles the high-contrast accessibility preference override and steps one frame.
func (tv *TestView) SetHighContrast(hc bool) {
	tv.OverrideEnv(EnvOverride{HighContrast: &hc})
}

// ResetEnvOverrides clears all surface environment overrides and steps one frame.
func (tv *TestView) ResetEnvOverrides() {
	if tv == nil || tv.Harness == nil || tv.Harness.Surface == nil {
		return
	}
	h := tv.Harness
	h.override = EnvOverride{}
	if h.hasBaseEnv {
		h.Surface.SetEnv(h.baseEnv, input.EnvAll)
	}
	h.pending.Store(true)
	tv.StepFrame(16 * time.Millisecond)
}

// WaitTasksCtx drives frames until all ui.Task goroutines on tv finish and animations settle, or ctx expires.
func (tv *TestView) WaitTasksCtx(ctx context.Context) error {
	if tv == nil || tv.View == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		tv.StepFrame(16 * time.Millisecond)
		if tv.View.ActiveTasks() == 0 {
			tv.Settle(30)
			if tv.View.ActiveTasks() == 0 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("uitest WaitTasksCtx (%d active tasks): %w", tv.View.ActiveTasks(), ctx.Err())
		case <-ticker.C:
		}
	}
}

// WaitFor drives frames until pred returns true or timeout elapses, failing t on timeout.
func (tv *TestView) WaitFor(t testing.TB, timeout time.Duration, pred func() bool) {
	t.Helper()
	if pred == nil {
		return
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		tv.StepFrame(16 * time.Millisecond)
		if pred() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("uitest.WaitFor: condition remained false after %s", timeout)
		}
		<-ticker.C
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

// LookUp dispatches a PointerLookUp event at (x, y) and steps one frame.
func (tv *TestView) LookUp(x, y float64) {
	if tv == nil || tv.Harness == nil {
		return
	}
	tv.Advance(time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerLookUp, X: x, Y: y})
	tv.StepFrame(16 * time.Millisecond)
}
