package uitest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	osinput "ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

// EnvOverride selectively overrides fields of the surface input.Env in tests.
type EnvOverride struct {
	Dark         *bool
	RightToLeft  *bool
	HighContrast *bool
	ReduceMotion *bool
	Active       *bool
	Focused      *bool
	Occluded     *bool
	TitleBar     *ui.TitleBar
	TextScale    *float64
	Scale        *float64
}

type timedEvent struct {
	delay time.Duration
	ev    Event
}

func (tv *TestRoot) sendTimed(steps ...timedEvent) EventOutcome {
	if tv == nil || tv.harness == nil {
		return 0
	}
	var out EventOutcome
	for _, s := range steps {
		tv.Advance(s.delay)
		out = tv.SendEvent(s.ev)
	}
	tv.StepFrame(16 * time.Millisecond)
	return out
}

func (tv *TestRoot) sendAndStep(evs ...Event) EventOutcome {
	steps := make([]timedEvent, len(evs))
	for i, ev := range evs {
		steps[i] = timedEvent{time.Millisecond, ev}
	}
	return tv.sendTimed(steps...)
}

// MoveTo moves the synthetic pointer to (x, y) in DIPs and steps one frame.
func (tv *TestRoot) MoveTo(x, y float64) { tv.sendAndStep(Event{Kind: PointerMove, X: x, Y: y}) }

func firstBtn(b []int) int {
	if len(b) > 0 {
		return b[0]
	}
	return 0
}

// Down dispatches a PointerDown event at (x, y) in DIPs (default button 0) and steps one frame.
func (tv *TestRoot) Down(x, y float64, button ...int) {
	btn := firstBtn(button)
	tv.sendAndStep(Event{Kind: PointerDown, X: x, Y: y, Button: btn, Buttons: 1 << uint(btn), Clicks: 1})
}

// Up dispatches a PointerUp event at (x, y) in DIPs (default button 0) and steps one frame.
func (tv *TestRoot) Up(x, y float64, button ...int) {
	tv.sendAndStep(Event{Kind: PointerUp, X: x, Y: y, Button: firstBtn(button), Clicks: 1})
}

// Hover moves the synthetic pointer onto the center of n and steps one frame.
func (tv *TestRoot) Hover(n Node) { cx, cy := n.Center(); tv.MoveTo(cx, cy) }

func (tv *TestRoot) clickButtonAt(x, y float64, btn int) {
	tv.sendTimed(
		timedEvent{time.Millisecond, Event{Kind: PointerMove, X: x, Y: y}},
		timedEvent{time.Millisecond, Event{Kind: PointerDown, X: x, Y: y, Button: btn, Clicks: 1}},
		timedEvent{16 * time.Millisecond, Event{Kind: PointerUp, X: x, Y: y, Button: btn, Clicks: 1}},
	)
}

// ClickAt dispatches a primary mouse move, press, release, and frame step at (x, y) in DIPs.
func (tv *TestRoot) ClickAt(x, y float64) { tv.clickButtonAt(x, y, 0) }

// Click dispatches a primary click at the center of n.
func (tv *TestRoot) Click(n Node) { cx, cy := n.Center(); tv.ClickAt(cx, cy) }

// ClickTestID finds testID and clicks its center.
func (tv *TestRoot) ClickTestID(t testing.TB, testID string) {
	t.Helper()
	tv.Click(tv.MustFindByTestID(t, testID))
}

// RightClickAt dispatches a secondary mouse click (ButtonSecondary) at (x, y) in DIPs and steps one frame.
func (tv *TestRoot) RightClickAt(x, y float64) { tv.clickButtonAt(x, y, input.ButtonSecondary) }

// RightClick dispatches a secondary mouse click at the center of n.
func (tv *TestRoot) RightClick(n Node) { cx, cy := n.Center(); tv.RightClickAt(cx, cy) }

// DoubleClickAt dispatches two rapid primary clicks at (x, y) in DIPs.
func (tv *TestRoot) DoubleClickAt(x, y float64) {
	tv.sendTimed(
		timedEvent{time.Millisecond, Event{Kind: PointerMove, X: x, Y: y}},
		timedEvent{0, Event{Kind: PointerDown, X: x, Y: y, Clicks: 1}},
		timedEvent{16 * time.Millisecond, Event{Kind: PointerUp, X: x, Y: y, Clicks: 1}},
		timedEvent{32 * time.Millisecond, Event{Kind: PointerDown, X: x, Y: y, Clicks: 2}},
		timedEvent{16 * time.Millisecond, Event{Kind: PointerUp, X: x, Y: y, Clicks: 2}},
	)
}

// DoubleClick dispatches two rapid primary clicks at the center of n.
func (tv *TestRoot) DoubleClick(n Node) { cx, cy := n.Center(); tv.DoubleClickAt(cx, cy) }

// Drag presses at (fromX, fromY), interpolates pointer motion to (toX, toY), releases, and steps a frame.
func (tv *TestRoot) Drag(fromX, fromY, toX, toY float64) {
	if tv == nil || tv.harness == nil {
		return
	}
	steps := []timedEvent{{time.Millisecond, Event{Kind: PointerMove, X: fromX, Y: fromY}}, {0, Event{Kind: PointerDown, X: fromX, Y: fromY, Clicks: 1}}}
	for i := 1; i <= 4; i++ {
		t := float64(i) / 4
		steps = append(steps, timedEvent{16 * time.Millisecond, Event{Kind: PointerMove, X: fromX + (toX-fromX)*t, Y: fromY + (toY-fromY)*t}})
	}
	tv.sendTimed(append(steps, timedEvent{time.Millisecond, Event{Kind: PointerUp, X: toX, Y: toY, Clicks: 1}})...)
}

// Scroll dispatches a smooth scroll wheel event at (x, y) and steps one frame.
func (tv *TestRoot) Scroll(x, y, dx, dy float64) {
	tv.sendAndStep(Event{Kind: PointerMove, X: x, Y: y}, Event{Kind: PointerScroll, X: x, Y: y, DX: dx, DY: dy, Precise: true})
}

func combineMods(mods []input.Modifiers) (m input.Modifiers) {
	for _, mod := range mods {
		m |= mod
	}
	return m
}

// KeyDown sends KeyPressed with optional modifier bitmasks and steps one frame.
func (tv *TestRoot) KeyDown(key input.Key, mods ...input.Modifiers) {
	m := combineMods(mods)
	tv.sendAndStep(Event{Kind: KeyPressed, Key: key, Mods: m, Text: printableASCIIKeyText(key, m)})
}

// KeyUp sends KeyReleased with optional modifier bitmasks and steps one frame.
func (tv *TestRoot) KeyUp(key input.Key, mods ...input.Modifiers) {
	tv.sendAndStep(Event{Kind: KeyReleased, Key: key, Mods: combineMods(mods)})
}

// PressKey sends KeyPressed followed by KeyReleased with optional modifier bitmasks, then steps one frame.
// For printable ASCII keys without Ctrl/Alt/Super modifiers, Text is populated automatically.
func (tv *TestRoot) PressKey(key input.Key, mods ...input.Modifiers) {
	m := combineMods(mods)
	tv.sendTimed(
		timedEvent{time.Millisecond, Event{Kind: KeyPressed, Key: key, Mods: m, Text: printableASCIIKeyText(key, m)}},
		timedEvent{16 * time.Millisecond, Event{Kind: KeyReleased, Key: key, Mods: m}},
	)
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
func (tv *TestRoot) TypeText(s string) {
	tv.sendAndStep(Event{Kind: TextInput, Text: s})
}

// TypeInto clicks the node matching testID to focus it and types s.
func (tv *TestRoot) TypeInto(t testing.TB, testID, s string) {
	t.Helper()
	n := tv.MustFindByTestID(t, testID)
	tv.Click(n)
	tv.TypeText(s)
}

func (tv *TestRoot) Focus(key ui.NodeKey) {
	if tv != nil && tv.view != nil {
		tv.view.Dev().FocusKey(key)
		tv.StepFrame(16 * time.Millisecond)
	}
}
func (tv *TestRoot) FocusTestID(t testing.TB, testID string) {
	t.Helper()
	tv.Focus(tv.MustFindByTestID(t, testID).Key)
}
func (tv *TestRoot) Tab(shift bool) {
	if shift {
		tv.PressKey(input.KeyTab, input.ModShift)
		return
	}
	tv.PressKey(input.KeyTab)
}
func (tv *TestRoot) SetAccessibility(on bool) {
	if tv != nil && tv.harness != nil {
		tv.harness.SetAccessibility(on)
		tv.StepFrame(16 * time.Millisecond)
	}
}
func (tv *TestRoot) AccessTree() *AccessTree { return tv.ensureAccessSynced() }
func (tv *TestRoot) Announcements() []string {
	if tv == nil {
		return nil
	}
	return tv.harness.Announcements()
}
func (tv *TestRoot) Alerts() []string {
	if tv == nil {
		return nil
	}
	return tv.harness.Alerts()
}
func (tv *TestRoot) ClearAnnouncements() {
	if tv != nil && tv.harness != nil {
		tv.harness.ClearAnnouncements()
	}
}
func (tv *TestRoot) DispatchAccessAction(id uint64, action input.AccessActionKind) EventOutcome {
	return tv.sendAndStep(Event{Kind: AccessAction, ID: id, Action: action})
}

func applyEnvField[T any](ovVal *T, saved **T, dst *T, mask *osinput.EnvMask, bit osinput.EnvMask) {
	if ovVal != nil {
		*saved = ovVal
	}
	if *saved != nil {
		*dst = **saved
		*mask |= bit
	}
}

// OverrideEnv applies dev environment overrides to the surface and steps one frame.
func (tv *TestRoot) OverrideEnv(ov EnvOverride) {
	if tv == nil || tv.harness == nil || tv.harness.surface == nil {
		return
	}
	h := tv.harness
	if !h.hasBaseEnv {
		h.baseEnv = h.surface.Env()
		h.hasBaseEnv = true
	}
	env := h.baseEnv
	var mask osinput.EnvMask
	applyEnvField(ov.Dark, &h.override.Dark, &env.Dark, &mask, osinput.EnvDark)
	applyEnvField(ov.RightToLeft, &h.override.RightToLeft, &env.RightToLeft, &mask, osinput.EnvRightToLeft)
	applyEnvField(ov.HighContrast, &h.override.HighContrast, &env.Preferences.HighContrast, &mask, osinput.EnvPreferences)
	applyEnvField(ov.ReduceMotion, &h.override.ReduceMotion, &env.Preferences.ReduceMotion, &mask, osinput.EnvPreferences)
	applyEnvField(ov.Active, &h.override.Active, &env.Active, &mask, osinput.EnvActive)
	applyEnvField(ov.Focused, &h.override.Focused, &env.Focused, &mask, osinput.EnvFocused)
	applyEnvField(ov.Occluded, &h.override.Occluded, &env.Occluded, &mask, osinput.EnvOccluded)
	if ov.TitleBar != nil {
		tb := *ov.TitleBar
		h.override.TitleBar = &tb
	}
	if h.override.TitleBar != nil {
		tb := *h.override.TitleBar
		env.TitleBar = osinput.TitleBar{Height: tb.Height, Left: tb.Left, Right: tb.Right, Bottom: tb.Bottom}
		mask |= osinput.EnvTitleBar
	}
	applyEnvField(ov.TextScale, &h.override.TextScale, &env.Preferences.TextScale, &mask, osinput.EnvPreferences)
	applyEnvField(ov.Scale, &h.override.Scale, &env.Scale, &mask, osinput.EnvScale)
	h.surface.SetEnv(env, mask)
	h.pending.Store(true)
	tv.StepFrame(16 * time.Millisecond)
}

// SetDark toggles dark-mode environment override and steps one frame.
func (tv *TestRoot) SetDark(dark bool) { tv.OverrideEnv(EnvOverride{Dark: &dark}) }

// SetRTL toggles right-to-left environment override and steps one frame.
func (tv *TestRoot) SetRTL(rtl bool) { tv.OverrideEnv(EnvOverride{RightToLeft: &rtl}) }

// SetTextScale sets the accessibility text scale override and steps one frame.
func (tv *TestRoot) SetTextScale(scale float64) { tv.OverrideEnv(EnvOverride{TextScale: &scale}) }

// SetHighContrast toggles the high-contrast accessibility preference override and steps one frame.
func (tv *TestRoot) SetHighContrast(hc bool) { tv.OverrideEnv(EnvOverride{HighContrast: &hc}) }

// ResetEnvOverrides clears all surface environment overrides and steps one frame.
func (tv *TestRoot) ResetEnvOverrides() {
	if tv == nil || tv.harness == nil || tv.harness.surface == nil {
		return
	}
	h := tv.harness
	h.override = EnvOverride{}
	if h.hasBaseEnv {
		h.surface.SetEnv(h.baseEnv, osinput.EnvAll)
	}
	h.pending.Store(true)
	tv.StepFrame(16 * time.Millisecond)
}

// WaitTasksCtx drives frames until all ui.Task goroutines on tv finish and animations settle, or ctx expires.
func (tv *TestRoot) WaitTasksCtx(ctx context.Context) error {
	if tv == nil || tv.view == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		tv.StepFrame(16 * time.Millisecond)
		if tv.view.ActiveTasks() == 0 {
			tv.Settle(30)
			if tv.view.ActiveTasks() == 0 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("uitest WaitTasksCtx (%d active tasks): %w", tv.view.ActiveTasks(), ctx.Err())
		case <-ticker.C:
		}
	}
}

func (tv *TestRoot) WaitFor(t testing.TB, timeout time.Duration, pred func() bool) {
	t.Helper()
	if pred == nil {
		return
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline, ticker := time.Now().Add(timeout), time.NewTicker(time.Millisecond)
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
func (tv *TestRoot) WaitTasks(t testing.TB, timeout time.Duration) {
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
func (tv *TestRoot) LookUp(x, y float64) { tv.sendAndStep(Event{Kind: PointerLookUp, X: x, Y: y}) }

// Zoom dispatches a PointerZoom event with multiplicative scale factor at (x, y)
// (with optional modifier bitmasks) and steps one frame.
func (tv *TestRoot) Zoom(x, y, scale float64, mods ...input.Modifiers) EventOutcome {
	return tv.sendAndStep(Event{Kind: PointerZoom, X: x, Y: y, Scale: scale, Mods: combineMods(mods)})
}
