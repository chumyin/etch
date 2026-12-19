package nav_test

import (
	"testing"

	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestNavIgnoresModifiedActivateKeysAndAllowsWindowShortcuts(t *testing.T) {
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
			name: "Segmented",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				active := ui.Use(c, func() *ui.State[string] { return ui.NewState("Day") })
				nav.Segmented(c, active, []string{"Day", "Week"}, func(_ *ui.Ctx, parts nav.SegmentedParts[string]) {
					parts.Root.Size(ui.Px(200), ui.Px(32))
					parts.RenderItems(func(_ *ui.Ctx, h ui.Handle, item string, _ nav.SegmentedItemState) {
						h = h.Size(ui.Px(90), ui.Px(32))
						if item == "Week" {
							h.Ref(ref)
						}
					})
				}, nav.SegmentedOpts[string]{
					Label:    "Range",
					OnChange: func(string) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
		},
		{
			name: "Breadcrumb",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				nav.Breadcrumb(c, []string{"Home", "Docs"}, func(_ *ui.Ctx, h ui.Handle, item string, _ nav.BreadcrumbItemState) {
					h = h.Size(ui.Px(80), ui.Px(28))
					if item == "Home" {
						h.Ref(ref)
					}
				}, nav.BreadcrumbOpts[string]{
					OnNavigate: func(string, int) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter},
		},
		{
			name: "TabsManual",
			build: func(c *ui.Ctx, ref *ui.Ref, activated *int) {
				active := ui.Use(c, func() *ui.State[string] { return ui.NewState("One") })
				nav.Tabs(c, active, []string{"One", "Two"}, func(c *ui.Ctx, api nav.TabsAPI[string]) {
					api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
						renderTabs(func(_ *ui.Ctx, h ui.Handle, item string, _ nav.TabState) {
							h = h.Size(ui.Px(80), ui.Px(28))
							if item == "Two" {
								h.Ref(ref)
							}
						})
					})
				}, nav.TabsOpts[string]{
					Activation: nav.TabManual,
					OnChange:   func(string) { *activated++ },
				})
			},
			allowKeys: []input.Key{input.KeyEnter, input.KeySpace},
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
					}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
					if err != nil {
						t.Fatalf("NewTestView: %v", err)
					}
					tv.StepFrame(0)
					ref.Focus()
					tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: key, Mods: sm.mod})
					tv.StepFrame(0)
					tv.AssertNoDevWarnings(t)
					tv.Close()

					if activated != 0 {
						t.Fatalf("%s+%v activated %s (%d times), want 0", sm.name, key, tc.name, activated)
					}
					if shortcutHits != 1 {
						t.Fatalf("%s+%v shortcutHits = %d, want 1", sm.name, key, shortcutHits)
					}
				}
			}

			for _, mod := range []input.Modifiers{0, input.ModShift} {
				for _, key := range tc.allowKeys {
					activated := 0
					ref := ui.NewRef()
					tv, err := uitest.NewTestView(func(c *ui.Ctx) {
						tc.build(c, ref, &activated)
					}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
					if err != nil {
						t.Fatalf("NewTestView: %v", err)
					}
					tv.StepFrame(0)
					ref.Focus()
					tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: key, Mods: mod})
					tv.StepFrame(0)
					tv.AssertNoDevWarnings(t)
					tv.Close()

					if activated != 1 {
						t.Fatalf("mods=%v key=%v activated %s = %d, want 1", mod, key, tc.name, activated)
					}
				}
			}
		})
	}
}
