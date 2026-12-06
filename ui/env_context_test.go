package ui_test

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type themeTokenBag struct {
	Accent uint32
	Tags   []string
}

var (
	ctxUnrelated = ui.NewContext(0)
	ctxThemeBag  = ui.NewContextWithEqual(themeTokenBag{}, func(a, b themeTokenBag) bool {
		return a.Accent == b.Accent && slices.Equal(a.Tags, b.Tags)
	})
	ctxGrandKey = ui.NewContext("init")
	ctxReactive = ui.NewContext("rx-init")
)

func TestContextDependencyTrackedMemoizationAndProvideState(t *testing.T) {
	t.Parallel()
	rootTick := ui.NewState(0)
	unrelatedVal := ui.NewState(1)
	bagVer := ui.NewState(0)
	grandVal := ui.NewState("a")
	rxState := ui.NewState("alpha")

	var (
		cleanChildBuilds  atomic.Int32
		bagChildBuilds    atomic.Int32
		grandParentBuilds atomic.Int32
		grandChildBuilds  atomic.Int32
		rxMidBuilds       atomic.Int32
		rxLeafBuilds      atomic.Int32
		forBuilds         atomic.Int32
		seenRx            string
		seenDensity       float32
	)
	forItems := []string{"row-1", "row-2"}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = rootTick.Get(c)
		bag := themeTokenBag{Accent: 0x112233, Tags: []string{"v"}}
		if bagVer.Get(c) > 0 {
			bag = themeTokenBag{Accent: 0x445566, Tags: []string{"v2"}}
		}
		ui.ProvideEnv(c, func() {
			ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Body(func() {
				// 1. Clean scope reading NO context must stay skipped when unrelated/bag/grand change.
				ui.Scope(c.KeyStr("clean"), func(c *ui.Ctx) {
					cleanChildBuilds.Add(1)
					ui.Box(c).Size(ui.Px(20), ui.Px(10))
				})

				// 2. Scope reading NewContextWithEqual struct must rebuild only when equal() says changed.
				ui.Scope(c.KeyStr("bag"), func(c *ui.Ctx) {
					bagChildBuilds.Add(1)
					_ = ui.UseEnv(c, ctxThemeBag)
					ui.Box(c).Size(ui.Px(20), ui.Px(10))
				})

				// 3. Intermediate clean parent wrapping a grandchild that reads ctxGrandKey.
				ui.Scope(c.KeyStr("grand-parent"), func(c *ui.Ctx) {
					grandParentBuilds.Add(1)
					ui.Scope(c.KeyStr("grand-child"), func(c *ui.Ctx) {
						grandChildBuilds.Add(1)
						_ = ui.Read(c, ctxGrandKey)
						ui.Box(c).Size(ui.Px(20), ui.Px(10))
					})
				})

				// 4. ProvideState keeps intermediate scope clean while updating leaf reader.
				ui.Scope(c.KeyStr("rx-mid"), func(c *ui.Ctx) {
					rxMidBuilds.Add(1)
					ui.Scope(c.KeyStr("rx-leaf"), func(c *ui.Ctx) {
						rxLeafBuilds.Add(1)
						seenRx = ui.Read(c, ctxReactive)
						ui.Box(c).Size(ui.Px(20), ui.Px(10))
					})
				})

				// 5. For reading Density keeps rows memoized when unrelated context changes.
				ui.For(c, forItems, func(s string) string { return s }, func(c *ui.Ctx, s string) {
					forBuilds.Add(1)
					seenDensity = ui.Density(c)
					ui.Box(c).Size(ui.Px(20), ui.Px(10))
				})
			})
		},
			ui.BindContext(ctxUnrelated, unrelatedVal.Get(c)),
			ui.BindContext(ctxThemeBag, bag),
			ui.BindContext(ctxGrandKey, grandVal.Get(c)),
			ui.BindContextState(ctxReactive, rxState),
			ui.BindContext(ui.EnvDensity, float32(1.25)),
		)
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if cleanChildBuilds.Load() != 1 || bagChildBuilds.Load() != 1 || grandParentBuilds.Load() != 1 ||
		grandChildBuilds.Load() != 1 || rxMidBuilds.Load() != 1 || rxLeafBuilds.Load() != 1 || forBuilds.Load() != 2 {
		t.Fatalf("unexpected initial build counts: clean=%d bag=%d gp=%d gc=%d rxMid=%d rxLeaf=%d for=%d",
			cleanChildBuilds.Load(), bagChildBuilds.Load(), grandParentBuilds.Load(),
			grandChildBuilds.Load(), rxMidBuilds.Load(), rxLeafBuilds.Load(), forBuilds.Load())
	}
	if seenRx != "alpha" || seenDensity != 1.25 {
		t.Fatalf("seenRx=%q seenDensity=%v, want (alpha, 1.25)", seenRx, seenDensity)
	}

	// Change ONLY unrelatedVal + rootTick -> ZERO child scopes rebuild!
	unrelatedVal.Set(2)
	rootTick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if cleanChildBuilds.Load() != 1 || bagChildBuilds.Load() != 1 || grandParentBuilds.Load() != 1 ||
		grandChildBuilds.Load() != 1 || rxMidBuilds.Load() != 1 || rxLeafBuilds.Load() != 1 || forBuilds.Load() != 2 {
		t.Fatalf("unrelated context invalidated memoized scopes: clean=%d bag=%d gp=%d gc=%d rxMid=%d rxLeaf=%d for=%d",
			cleanChildBuilds.Load(), bagChildBuilds.Load(), grandParentBuilds.Load(),
			grandChildBuilds.Load(), rxMidBuilds.Load(), rxLeafBuilds.Load(), forBuilds.Load())
	}

	// Update ctxGrandKey -> rebuilds grand-parent & grand-child, leaves clean/bag/rxMid/for untouched.
	grandVal.Set("b")
	tv.StepFrame(16 * time.Millisecond)
	if grandParentBuilds.Load() != 2 || grandChildBuilds.Load() != 2 || cleanChildBuilds.Load() != 1 || bagChildBuilds.Load() != 1 {
		t.Fatalf("grandKey rebuild mismatch: gp=%d gc=%d clean=%d bag=%d",
			grandParentBuilds.Load(), grandChildBuilds.Load(), cleanChildBuilds.Load(), bagChildBuilds.Load())
	}

	// Update ProvideState rxState -> rebuilds ONLY rx-leaf, NOT root or rx-mid!
	rxState.Set("beta")
	tv.StepFrame(16 * time.Millisecond)
	if seenRx != "beta" || rxLeafBuilds.Load() != 2 || rxMidBuilds.Load() != 1 {
		t.Fatalf("ProvideState mismatch: seenRx=%q rxLeaf=%d rxMid=%d", seenRx, rxLeafBuilds.Load(), rxMidBuilds.Load())
	}

	// Update bag -> rebuilds bag scope cleanly.
	bagVer.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if bagChildBuilds.Load() != 2 || cleanChildBuilds.Load() != 1 {
		t.Fatalf("bag update mismatch: bag=%d clean=%d", bagChildBuilds.Load(), cleanChildBuilds.Load())
	}
}

func TestCascadingEnvDisabledTextStyleAndPlainBoxDisabledFalseFix(t *testing.T) {
	t.Parallel()
	dis := ui.NewState(true)
	clicks := 0
	var btnKey, plainKey ui.NodeKey
	var labelBounds geom.RectF

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Body(func() {
			// Regression guard: Box(...).Disabled(false) without .Focusable() must NOT become Tab-focusable.
			plainKey = ui.Box(c.KeyStr("plain")).Size(ui.Px(40), ui.Px(20)).Disabled(false).Key()

			ui.WithDisabled(c, dis.Get(c), func() {
				ui.Scope(c.KeyStr("dis-scope"), func(c *ui.Ctx) {
					btnKey = ui.Box(c.KeyStr("btn")).Size(ui.Px(100), ui.Px(30)).
						Focusable().
						Access(ui.Access{Role: input.RoleButton, Label: "Save"}).
						OnClick(func(*ui.InputEvent) { clicks++ }).
						Key()
				})
			})

			ui.WithTextStyle(c, ui.TextStyle{Size: 22}, func() {
				ui.WithFg(c, ui.Hex(0x22AA44), func() {
					ui.Label(c, "Inherited").OnLayout(func(b, _ geom.RectF) { labelBounds = b })
				})
			})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Plain Box(...).Disabled(false) cannot take Tab focus.
	tv.Focus(plainKey)
	if fk, ok := tv.View.FocusedKey(); ok && fk == plainKey {
		t.Fatal("Box(...).Disabled(false) without Focusable() must not be focusable")
	}

	// Cascading WithDisabled(true) disables OnClick, Focusable, and AccessDisabled.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 35})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 35, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 35, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if clicks != 0 {
		t.Fatalf("disabled button received OnClick (%d clicks)", clicks)
	}
	tv.Focus(btnKey)
	if fk, ok := tv.View.FocusedKey(); ok && fk == btnKey {
		t.Fatal("button inside WithDisabled(true) should not accept focus")
	}
	tree, _ := tv.Harness.AccessTree()
	for _, n := range tree.Nodes {
		if n.Label == "Save" && n.States&input.AccessDisabled == 0 {
			t.Fatalf("expected AccessDisabled on Save button, got states=%v", n.States)
		}
	}

	// Cascading WithTextStyle Size=22 produces larger height than default 14px.
	if labelBounds.H < 20 {
		t.Fatalf("expected WithTextStyle Size=22 Label height >= 20, got %.1f", labelBounds.H)
	}

	// Turning WithDisabled(false) re-enables button inside memoized Scope.
	dis.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tv.Focus(btnKey)
	if fk, ok := tv.View.FocusedKey(); !ok || fk != btnKey {
		t.Fatal("button should accept focus after WithDisabled(false)")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 35, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 35, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if clicks != 1 {
		t.Fatalf("expected click after WithDisabled(false), got %d", clicks)
	}
	_ = text.Style{}
}
