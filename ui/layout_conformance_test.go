package ui_test

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"testing"
	"time"
)

func TestL22LayoutConformanceAndCrossBackendDPIParity(t *testing.T) {
	t.Parallel()
	for _, bk := range []string{"software", "metal", "vulkan"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			folded := ui.NewState(false)
			scrollSt := ui.NewScrollState()
			badgeText := ui.NewState("Live")

			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				tgt := c.KeyStrID("anchorTgt")
				isFold := folded.Get(c)

				ui.ZStack(c).Fill().Bg(ui.Hex(0x10141c)).Body(func() {
					ui.Col(c).Fill().PadAll(8).Gap(6).
						OnLayout(func(bounds, _ geom.RectF) {
							want := bounds.W < 260
							if want != folded.Peek() {
								folded.Set(want)
							}
						}).
						Body(func() {
							// 1. Border-box + Flex freeze + Baseline row + Hidden/Collapsed.
							ui.Row(c).W(ui.Fill).H(ui.Px(34)).Gap(4).
								Align(ui.AlignStart, ui.AlignBaseline).
								Border(ui.Border{Width: 2, Color: ui.Hex(0x334455)}).
								PadAll(4).
								Body(func() {
									ui.Text(c, "Tag", text.Style{Size: 12}).Fg(ui.Hex(0xffffff))
									ui.TextState(c, badgeText, text.Style{Size: 18}).
										Fg(ui.Hex(0x66ccff)).MaxLines(1).Truncate(ui.TruncateMiddle)
									if !isFold {
										ui.Box(c).W(ui.Flex(1)).H(ui.Px(16)).MaxW(ui.Px(60)).Bg(ui.Hex(0x2266aa))
									}
									ui.Box(c).Size(ui.Px(20), ui.Px(16)).Bg(ui.Hex(0xcc4444)).Hidden()
									ui.Box(c).Size(ui.Px(20), ui.Px(16)).Bg(ui.Hex(0x44cc44)).Collapsed()
									c.KeyStr("anchorTgt")
									ui.Box(c).W(ui.Flex(1)).H(ui.Px(16)).Bg(ui.Hex(0xaa6622))
								})

							// 2. Touching fractional Flex(1) grid + RowColGap (tests DPI accumulated edge snap + Dense).
							ui.Grid(c).W(ui.Fill).H(ui.Px(46)).RowColGap(4, 0).
								GridCols(ui.TrackFr(1), ui.TrackFr(1), ui.TrackFr(1)).
								GridRows(ui.TrackFixed(20), ui.TrackFixed(20)).
								GridAutoFlow(ui.GridFlowRowDense).
								Body(func() {
									ui.Box(c).GridPlacement(2, 1, 2, 1).Bg(ui.Hex(0x3377bb))
									ui.Box(c).Bg(ui.Hex(0x33bb77))
									ui.Box(c).Bg(ui.Hex(0xbb7733))
									ui.Box(c).Span(2, 1).Bg(ui.Hex(0x7733bb))
								})

							// 3. Wrap container + Scroll with StickyTop header.
							ui.Wrap(c).W(ui.Fill).H(ui.Hug).Gap(4).Body(func() {
								for range 5 {
									ui.Box(c).Size(ui.Px(48), ui.Px(12)).Bg(ui.Hex(0x556677))
								}
							})
							ui.Col(c).W(ui.Fill).H(ui.Px(80)).ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).Body(func() {
								ui.Box(c).Size(ui.Fill, ui.Px(20)).Bg(ui.Hex(0x224466))
								ui.Col(c).W(ui.Fill).H(ui.Px(160)).Body(func() {
									ui.Box(c).Size(ui.Fill, ui.Px(18)).Bg(ui.Hex(0x4488cc)).Sticky(ui.StickyTop(0))
									ui.Box(c).Size(ui.Fill, ui.Px(140)).Bg(ui.Hex(0x1f2836))
								})
							})
						})

					// 4. Out-of-flow pinned float badge + AnchorTo popover.
					ui.Box(c).Float().InsetRight(6).InsetBottom(6).Size(ui.Px(14), ui.Px(14)).Bg(ui.Hex(0xee55aa))
					ui.AnchorBox(c).Size(ui.Px(60), ui.Px(22)).Bg(ui.Hex(0x2a3344)).
						AnchorTo(tgt, ui.AnchorOpts{Side: ui.AnchorBottom, Align: ui.AnchorEnd, Offset: 4, Margin: 4})
				})
			}, uitest.TestViewOptions{Width: 320, Height: 240, Scale: 1.5, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s frame 0 AuditParity: %v", bk, err)
			}

			// Test GPU scroll + relayout boundary update + Fold resize + RTL flip parity.
			scrollSt.ScrollTo(0, 35)
			badgeText.Set("Updated")
			tv.StepFrame(16 * time.Millisecond)

			tv.Resize(220, 240, 1.5)
			tv.StepFrame(16 * time.Millisecond)

			tv.SetEnv(input.Env{RightToLeft: true}, input.EnvRightToLeft)
			tv.StepFrame(16 * time.Millisecond)
			// Restore scroll offset check cleanly against fresh state after RTL + Fold + resize.
			scrollSt.ScrollTo(0, 0)
			tv.StepFrame(16 * time.Millisecond)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s post-fold RTL AuditParity: %v", bk, err)
			}
		})
	}
}

func TestNodeScopePropagatesFloatLayoutTransparently(t *testing.T) {
	t.Parallel()
	var rightBoxBounds, doubleScopeBounds, flowSiblingBounds geom.RectF
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c.KeyStr("root")).Size(ui.Px(400), ui.Px(200)).Gap(20).Body(func() {
			ui.Box(c.KeyStr("left")).Size(ui.Px(50), ui.Px(20))
			ui.ScopeWhen(c.KeyStr("outer"), true, func(c *ui.Ctx) {
				ui.Box(c.KeyStr("right-box")).Float().InsetRight(0).InsetBottom(10).
					Size(ui.Px(80), ui.Px(30)).
					OnLayout(func(b, _ geom.RectF) { rightBoxBounds = b })
			})
			ui.ScopeWhen(c.KeyStr("nested-outer"), true, func(c *ui.Ctx) {
				ui.ScopeWhen(c.KeyStr("nested-inner"), true, func(c *ui.Ctx) {
					ui.Box(c.KeyStr("double-box")).Float().InsetRight(12).InsetTop(10).
						Size(ui.Px(60), ui.Px(24)).
						OnLayout(func(b, _ geom.RectF) { doubleScopeBounds = b })
				})
			})
			ui.Box(c.KeyStr("after")).Size(ui.Px(40), ui.Px(20)).
				OnLayout(func(b, _ geom.RectF) { flowSiblingBounds = b })
		})
	}, uitest.TestViewOptions{Width: 400, Height: 200, Scale: 1, Backend: "noop"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if rightBoxBounds != (geom.RectF{X: 320, Y: 160, W: 80, H: 30}) {
		t.Fatalf("single ScopeWhen float bounds = %+v, want {320 160 80 30}", rightBoxBounds)
	}
	if doubleScopeBounds != (geom.RectF{X: 328, Y: 10, W: 60, H: 24}) {
		t.Fatalf("nested ScopeWhen float bounds = %+v, want {328 10 60 24}", doubleScopeBounds)
	}
	if flowSiblingBounds != (geom.RectF{X: 70, Y: 0, W: 40, H: 20}) {
		t.Fatalf("flow sibling bounds = %+v, want {70 0 40 20} (float scopes must not consume gap or flow)", flowSiblingBounds)
	}
}

func TestEmptyScopeSkipsGapAndAddOnHoverChains(t *testing.T) {
	t.Parallel()
	var afterSiblingBounds geom.RectF
	var hoverA, hoverB []bool
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c.KeyStr("root")).Size(ui.Px(300), ui.Px(80)).Gap(12).Body(func() {
			ui.Box(c.KeyStr("first")).Size(ui.Px(40), ui.Px(20)).
				OnHover(func(e bool) { hoverA = append(hoverA, e) }).
				AddOnHover(func(e bool) { hoverB = append(hoverB, e) })
			ui.ScopeWhen(c.KeyStr("empty-scope"), true, func(*ui.Ctx) {})
			ui.After(c.KeyStr("inactive-after"), false, time.Second, func() {})
			ui.Presence(c.KeyStr("hidden-pres"), false, ui.TransitionSpec{Instant: true}, func(*ui.Ctx, ui.PresenceState) {})
			ui.Box(c.KeyStr("second")).Size(ui.Px(40), ui.Px(20)).
				OnLayout(func(b, _ geom.RectF) { afterSiblingBounds = b })
		})
	}, uitest.TestViewOptions{Width: 300, Height: 80, Scale: 1, Backend: "noop"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if afterSiblingBounds != (geom.RectF{X: 52, Y: 0, W: 40, H: 20}) {
		t.Fatalf("second box bounds = %+v, want {52 0 40 20} (empty scopes must not insert phantom gaps)", afterSiblingBounds)
	}
	tv.MoveTo(20, 10)
	tv.MoveTo(200, 10)
	if len(hoverA) != 2 || len(hoverB) != 2 || !hoverA[0] || hoverA[1] || !hoverB[0] || hoverB[1] {
		t.Fatalf("AddOnHover did not chain cleanly: hoverA=%v hoverB=%v", hoverA, hoverB)
	}
}
