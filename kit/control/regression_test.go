package control_test

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

// SliderOpts{Min: 0, Max: 1} with unset Step must step fractionally (not snap to 0 or 1),
// and SliderOpts{Min: 0, Max: 0, HasMax: true} must keep Max=0 instead of defaulting to 100.
func TestSliderUnitRangeDefaultStepAndExplicitZeroMax(t *testing.T) {
	t.Parallel()
	val := ui.NewState(0.0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Slider(c, val, func(c *ui.Ctx, parts control.SliderParts) {
			parts.Root.Size(ui.Px(200), ui.Px(24)).Pos(10, 10)
			parts.Track().Size(ui.Px(200), ui.Px(6)).Pos(0, 9)
			parts.Thumb().Size(ui.Px(16), ui.Px(16))
		}, control.SliderOpts{Min: 0, Max: 1, Label: "Opacity"})
	}, uitest.TestViewOptions{Width: 240, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Click at 35% of track (X = 10 + 70 = 80) -> must land near 0.35, NOT snapped to 0.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 80, Y: 22, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 80, Y: 22, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if math.Abs(val.Peek()-0.35) > 0.02 {
		t.Fatalf("0..1 slider without explicit Step snapped to %v, want ~0.35", val.Peek())
	}

	// Explicit [0, 0] range with HasMax: true must stay clamped to 0.
	zVal := ui.NewState(50.0)
	var gotVal float64
	tv2, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Slider(c, zVal, func(c *ui.Ctx, parts control.SliderParts) {
			gotVal = parts.Value
			parts.Root.Size(ui.Px(100), ui.Px(24))
		}, control.SliderOpts{Min: 0, Max: 0, HasMax: true})
	}, uitest.TestViewOptions{Width: 140, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv2.Close()
	tv2.StepFrame(0)
	if gotVal != 0 {
		t.Fatalf("explicit Max=0 with HasMax=true defaulted away from 0: got %v", gotVal)
	}
}

func TestColorPickerUsesGPUGradientsLowItemCount(t *testing.T) {
	t.Parallel()
	col := ui.NewState(ui.RGBA(0.9, 0.2, 0.1, 1))
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.ColorPicker(c, col, func(c *ui.Ctx, parts control.ColorPickerParts) {
			ui.Col(c).Size(ui.Px(220), ui.Px(220)).Gap(8).Body(func() {
				parts.SVPlane().Size(ui.Px(200), ui.Px(160))
				parts.HueBar().Size(ui.Px(200), ui.Px(18))
			})
		}, control.ColorPickerOpts{ShowAlpha: false})
	}, uitest.TestViewOptions{Width: 240, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	ws := uibridge.Surface(tv.View()).WorkScene()
	var gradCount, activeCount int
	for _, it := range ws.Items {
		if it.Geom[2] <= 0 || it.Geom[3] <= 0 {
			continue
		}
		activeCount++
		if k, _, _ := scene.UnpackItemKind(it.Kind); k == scene.KindGradient {
			gradCount++
		}
	}
	if gradCount != 3 {
		t.Fatalf("expected 3 KindGradient primitives (2 SV + 1 Hue), got %d", gradCount)
	}
	if activeCount > 12 {
		t.Fatalf("expected low active primitive count <= 12, got %d", activeCount)
	}
}

func TestControlsIgnoreModifiedActivateKeysAndAllowWindowShortcuts(t *testing.T) {
	t.Parallel()
	shortcutMods := []struct {
		name string
		mod  input.Modifiers
	}{
		{name: "ModPrimary", mod: input.ModPrimary},
		{name: "ModCtrl", mod: input.ModCtrl},
		{name: "ModSuper", mod: input.ModSuper},
		{name: "ModAlt", mod: input.ModAlt},
	}

	type testCase struct {
		name      string
		build     func(c *ui.Ctx, ref *ui.Ref, activated *int)
		allowKeys []input.Key
	}

	cases := []testCase{
		{
			name: "Button",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				control.Button(c, func() { *activated++ }, control.ButtonOpts{Label: "Run"}).
					Ref(ref).Size(ui.Px(80), ui.Px(28))
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
		},
		{
			name: "ToggleButton",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				st := ui.Use(c, func() *ui.State[bool] { return ui.NewState(false) })
				control.ToggleButton(c, st, func(_ *ui.Ctx, h ui.Handle, _ bool) {
					h.Ref(ref).Size(ui.Px(80), ui.Px(28))
				}, control.ToggleButtonOpts{
					Label:    "Bold",
					OnChange: func(bool) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
		},
		{
			name: "Link",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				control.Link(c, func() { *activated++ }, control.LinkOpts{Label: "Docs"}).
					Ref(ref).Size(ui.Px(80), ui.Px(28))
			},
			allowKeys: []input.Key{input.KeyEnter},
		},
		{
			name: "Disclosure",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				st := ui.Use(c, func() *ui.State[bool] { return ui.NewState(false) })
				control.Disclosure(c, st, func(_ *ui.Ctx, h ui.Handle, _ bool) {
					h.Ref(ref).Size(ui.Px(80), ui.Px(28))
				}, nil, control.DisclosureOpts{
					Label:        "Details",
					OnOpenChange: func(bool) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
		},
		{
			name: "Accordion",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				st := ui.Use(c, func() *ui.State[[]string] { return ui.NewState[[]string](nil) })
				control.Accordion(c, st, []string{"One"}, func(_ *ui.Ctx, _ string, parts control.AccordionItemParts) {
					parts.Header.Ref(ref).Size(ui.Px(80), ui.Px(28))
				}, control.AccordionOpts[string]{
					Collapsible:  true,
					OnOpenChange: func([]string) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
		},
		{
			name: "RadioGroup",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				st := ui.Use(c, func() *ui.State[string] { return ui.NewState("") })
				control.RadioGroup(c, st, []string{"A"}, func(_ *ui.Ctx, h ui.Handle, _ string, _ control.RadioItemState) {
					h.Ref(ref).Size(ui.Px(80), ui.Px(28))
				}, control.RadioGroupOpts[string]{
					OnChange: func(string) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
		},
		{
			name: "Checkbox",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				st := ui.Use(c, func() *ui.State[control.CheckState] { return ui.NewState(control.CheckUnchecked) })
				control.Checkbox(c, st, func(_ *ui.Ctx, h ui.Handle, _ control.CheckState) {
					h.Ref(ref).Size(ui.Px(80), ui.Px(28))
				}, control.CheckboxOpts{
					Label:    "Accept",
					OnChange: func(control.CheckState) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeySpace},
		},
		{
			name: "Toggle",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				st := ui.Use(c, func() *ui.State[bool] { return ui.NewState(false) })
				control.Toggle(c, st, func(_ *ui.Ctx, h ui.Handle, _ bool) {
					h.Ref(ref).Size(ui.Px(80), ui.Px(28))
				}, control.ToggleOpts{
					Label:    "Notify",
					OnChange: func(bool) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
		},
		{
			name: "CheckboxGroup",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				sel := ui.Use(c, func() *focus.SelectionModel[string] {
					return focus.NewSelectionModel[string](focus.SelectionMultiple)
				})
				control.CheckboxGroup(c, sel, []string{"X"}, func(_ *ui.Ctx, h ui.Handle, _ string, _ bool) {
					h.Ref(ref).Size(ui.Px(80), ui.Px(28))
				}, control.CheckboxGroupOpts[string]{
					OnChange: func([]string) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeySpace},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, sm := range shortcutMods {
				for _, key := range []input.Key{input.KeyEnter, input.KeySpace} {
					activated := 0
					shortcutHits := 0
					ref := ui.NewRef()
					tv, err := uitest.NewTestView(func(c *ui.Ctx) {
						ui.OnWindowShortcut(c, key, sm.mod, func() { shortcutHits++ })
						tc.build(c, ref, &activated)
					}, uitest.TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
					if err != nil {
						t.Fatalf("NewTestView: %v", err)
					}
					tv.StepFrame(0)
					ref.Focus()
					tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: key, Mods: sm.mod})
					tv.StepFrame(0)
					tv.Close()

					if activated != 0 {
						t.Fatalf("%s+%v activated %s (%d times), want 0", sm.name, key, tc.name, activated)
					}
					if shortcutHits != 1 {
						t.Fatalf("%s+%v shortcutHits = %d, want 1", sm.name, key, shortcutHits)
					}
				}
			}

			// Plain and Shift presses for the control's activation keys still activate.
			for _, mod := range []input.Modifiers{0, input.ModShift} {
				for _, key := range tc.allowKeys {
					activated := 0
					ref := ui.NewRef()
					tv, err := uitest.NewTestView(func(c *ui.Ctx) {
						tc.build(c, ref, &activated)
					}, uitest.TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
					if err != nil {
						t.Fatalf("NewTestView: %v", err)
					}
					tv.StepFrame(0)
					ref.Focus()
					tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: key, Mods: mod})
					tv.StepFrame(0)
					tv.Close()

					if activated != 1 {
						t.Fatalf("mods=%v key=%v activated %s = %d, want 1", mod, key, tc.name, activated)
					}
				}
			}
		})
	}
}
