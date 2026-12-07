package ui_test

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"testing"
	"time"
)

func hasNonBlackPixelInRect(tv *uitest.TestView, x0, y0, w, h int) bool {
	imgW, imgH, rgba := tv.Readback()
	x1 := min(x0+w, imgW)
	y1 := min(y0+h, imgH)
	for y := max(y0, 0); y < y1; y++ {
		for x := max(x0, 0); x < x1; x++ {
			i := (y*imgW + x) * 4
			if rgba[i] > 10 || rgba[i+1] > 10 || rgba[i+2] > 10 {
				return true
			}
		}
	}
	return false
}

func TestLayoutJustifyWrapAlignSelfAndVisibilityRender(t *testing.T) {
	t.Parallel()
	red := ui.RGBA(1, 0, 0, 1)
	green := ui.RGBA(0, 1, 0, 1)
	blue := ui.RGBA(0, 0, 1, 1)

	tv := mustTestView(t, 200, 160, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(200), ui.Px(160)).Bg(ui.RGBA(0, 0, 0, 1)).Body(func() {
			// Justify SpaceBetween: 20px box at x=0, 20px box at x=180.
			ui.Row(c).Size(ui.Px(200), ui.Px(20)).Justify(ui.AlignSpaceBetween).Body(func() {
				ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(red)
				ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(green)
			})
			// Visibility Hidden vs Collapsed: Hidden keeps 20px slot at [0..20] without painting;
			// Collapsed takes 0x0 and 0 gap so third item sits at x=40.
			ui.Row(c).Size(ui.Px(200), ui.Px(20)).Gap(10).Body(func() {
				ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(red).Hidden()
				ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(green).Collapsed()
				ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(blue)
			})
			// Wrap with AlignContent Center inside 80px tall container and RowColGap(10, 10):
			// Two 20px rows + 10px rowGap = 50px total -> centered Y starts at 40 + (80-50)/2 = 55.
			ui.Wrap(c).Size(ui.Px(100), ui.Px(80)).RowColGap(10, 10).AlignContent(ui.AlignCenter).Body(func() {
				ui.Box(c).Size(ui.Px(45), ui.Px(20)).Bg(red)
				ui.Box(c).Size(ui.Px(45), ui.Px(20)).Bg(green)
				ui.Box(c).Size(ui.Px(45), ui.Px(20)).Bg(blue)
			})
			// ZStack AlignSelf corner badge at bottom-right.
			ui.ZStack(c).Size(ui.Px(60), ui.Px(40)).Body(func() {
				ui.Box(c).Size(ui.Px(10), ui.Px(10)).AlignSelf(ui.AlignEnd).Bg(green)
			})
		})
	})
	tv.StepFrame(0)

	// SpaceBetween checks
	if got := pxAt(tv, 5, 5); got[0] < 240 || got[1] > 15 {
		t.Fatalf("SpaceBetween left item: got %v", got)
	}
	if got := pxAt(tv, 185, 5); got[1] < 240 || got[0] > 15 {
		t.Fatalf("SpaceBetween right item: got %v", got)
	}
	if got := pxAt(tv, 100, 5); got[0] > 10 || got[1] > 10 {
		t.Fatalf("SpaceBetween center gap should be black, got %v", got)
	}

	// Visibility Hidden vs Collapsed checks (Row starts at Y=20)
	if got := pxAt(tv, 5, 25); got[0] > 10 || got[1] > 10 || got[2] > 10 {
		t.Fatalf("Hidden box must not paint, got %v", got)
	}
	// Item 1 (Hidden 20px) + Gap(10) -> Item 3 (Blue) starts at X=30 (because Collapsed item 2 contributed 0px and 0 gap)
	if got := pxAt(tv, 35, 25); got[2] < 240 {
		t.Fatalf("Item after Hidden+Collapsed should start at x=30, got %v at (35,25)", got)
	}

	// Wrap AlignContent Center checks (Wrap starts at Y=40, lines at Y=55..75 and Y=85..105)
	if got := pxAt(tv, 10, 45); got[0] > 10 || got[2] > 10 {
		t.Fatalf("Wrap AlignContent(Center) top margin at Y=45 should be empty, got %v", got)
	}
	if got := pxAt(tv, 10, 60); got[0] < 240 {
		t.Fatalf("Wrap line 1 item 0 missing at (10,60), got %v", got)
	}
	if got := pxAt(tv, 60, 60); got[1] < 240 {
		t.Fatalf("Wrap line 1 item 1 missing at (60,60), got %v", got)
	}
	if got := pxAt(tv, 10, 90); got[2] < 240 {
		t.Fatalf("Wrap line 2 item 2 missing at (10,90), got %v", got)
	}

	// ZStack AlignEnd check (ZStack starts at Y=120, size 60x40 -> green 10x10 at X=50..60, Y=150..160)
	if got := pxAt(tv, 55, 155); got[1] < 240 {
		t.Fatalf("ZStack AlignEnd child missing at (55,155), got %v", got)
	}

	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func TestLayoutBorderedTextAndTextOptsAndLiveRTL(t *testing.T) {
	t.Parallel()
	txt := ui.NewState("Hello brave new wrapping world for truncation test")
	tv := mustTestView(t, 240, 120, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(240), ui.Px(120)).Bg(ui.RGBA(0, 0, 0, 1)).Body(func() {
			// Padded + bordered text: white glyphs must sit strictly inside border+pad [x>=16, y>=16]
			ui.Text(c, "Hi", text.Style{Size: 16}).
				Fg(ui.RGBA(1, 1, 1, 1)).
				Border(ui.Border{Width: 8, Color: ui.RGBA(0, 0, 1, 1)}).
				Pad(ui.PadAll(8))
			// Constrained TextOpts: MaxLines=1 + TruncateMiddle + NoWrap
			ui.TextState(c, txt, text.Style{Size: 14}).
				W(ui.Px(100)).
				MaxLines(1).
				Truncate(ui.TruncateMiddle).
				Fg(ui.RGBA(1, 1, 1, 1))
			// RTL-reactive Row: green box swaps from left to right.
			ui.Row(c).Size(ui.Px(200), ui.Px(20)).Body(func() {
				ui.Box(c).Size(ui.Px(30), ui.Px(20)).Bg(ui.RGBA(0, 1, 0, 1))
			})
		})
	})
	tv.StepFrame(0)

	// Verify inside padded/bordered Text: border pixel at (2, 16) is blue, not white text.
	if got := pxAt(tv, 2, 16); got[2] < 200 || got[0] > 20 {
		t.Fatalf("expected blue border at (2,16), got %v", got)
	}
	if !hasNonBlackPixelInRect(tv, 16, 16, 40, 24) {
		t.Fatalf("expected white glyphs inside padded/bordered Text content area")
	}

	// Toggle RTL live: 240px Col aligns 200px Row to right [40..240], Row puts 30px box at [170..200] -> world x=[210..240].
	if got := pxAt(tv, 10, 75); got[1] < 200 {
		t.Fatalf("expected green LTR box near x=10, got %v", got)
	}
	tv.SetEnv(input.Env{RightToLeft: true}, input.EnvRightToLeft)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 225, 75); got[1] < 200 {
		t.Fatalf("expected green RTL box near x=225, got %v", got)
	}
	if got := pxAt(tv, 10, 75); got[1] > 20 {
		t.Fatalf("expected LTR position x=10 cleared in RTL mode, got %v", got)
	}
}

func TestAlignStretchInHugCrossFlexUsesMaxCross(t *testing.T) {
	t.Parallel()
	red := ui.RGBA(1, 0, 0, 1)
	green := ui.RGBA(0, 1, 0, 1)

	tv := mustTestView(t, 240, 200, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(240), ui.Px(200)).Bg(ui.RGBA(0, 0, 0, 1)).Body(func() {
			ui.Row(c).W(ui.Pct(1)).Align(ui.AlignStart, ui.AlignStretch).Body(func() {
				short := ui.Col(c.KeyStr("short")).W(ui.Flex(1)).Bg(red).Access(ui.Access{TestID: "short"})
				short.Body(func() {
					ui.Box(c).Size(ui.Px(20), ui.Px(24))
				})
				tall := ui.Col(c.KeyStr("tall")).W(ui.Flex(1)).Bg(green).Access(ui.Access{TestID: "tall"})
				tall.Body(func() {
					ui.Box(c).Size(ui.Px(20), ui.Px(50))
				})
			})
		})
	})
	tv.StepFrame(0)

	nShort := tv.MustFindByTestID(t, "short")
	nTall := tv.MustFindByTestID(t, "tall")
	if nTall.Bounds.H != 50 {
		t.Fatalf("expected tall height 50, got %v", nTall.Bounds.H)
	}
	if nShort.Bounds.H != 50 {
		t.Fatalf("expected AlignStretch child in hug-height Row to stretch to maxCross (50), got %v", nShort.Bounds.H)
	}
}
