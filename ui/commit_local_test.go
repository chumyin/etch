package ui_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestCommitLocalScopeAndLeafTextParity(t *testing.T) {
	query := ui.NewState("")
	filter := ui.NewState("all")

	buildView := func(qSt, fSt *ui.State[string], trackSibs *int) (*uitest.TestView, error) {
		return uitest.NewTestView(func(c *ui.Ctx) {
			ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).PadAll(12).Gap(8).Body(func() {
				ui.Row(c.KeyStr("topbar")).Size(ui.Fill, ui.Px(36)).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Box(c).Size(ui.Flex(1), ui.Hug).Body(func() {
						ui.TextState(c, qSt, text.Style{Size: 14}).Fg(ui.Hex(0x0F172A)).NoWrap(true)
					})
				})
				ui.Scope(c, "sibStatic", func(c *ui.Ctx) {
					if trackSibs != nil {
						*trackSibs++
					}
					ui.Text(c, "Static Header", text.Style{Size: 13}).Fg(ui.Hex(0x64748B)).NoWrap(true)
				})
				ui.Scope(c, "results", func(c *ui.Ctx) {
					q := fSt.Get(c)
					ui.Col(c).Size(ui.Fill, ui.Hug).Gap(4).Body(func() {
						for i := range 5 {
							ui.Row(c.KeyInt(i)).Size(ui.Fill, ui.Px(24)).Bg(ui.Hex(0xF1F5F9)).Body(func() {
								ui.Text(c, fmt.Sprintf("%s-%d", q, i), text.Style{Size: 12}).Fg(ui.Hex(0x0F172A)).NoWrap(true)
							})
						}
					})
				})
			})
		}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	}

	sibBuilds := 0
	tvDyn, err := buildView(query, filter, &sibBuilds)
	if err != nil {
		t.Fatalf("NewTestView dyn: %v", err)
	}
	defer tvDyn.Close()
	tvDyn.StepFrame(0)

	// Mutate both TextState leaf AND sibling Scope on the same frame.
	query.Set("alpha-search")
	filter.Set("alpha")
	tvDyn.StepFrame(8 * time.Millisecond)

	if sibBuilds != 1 {
		t.Fatalf("expected sibling scope not to rebuild, got sibBuilds=%d", sibBuilds)
	}

	tvRef, err := buildView(ui.NewState("alpha-search"), ui.NewState("alpha"), nil)
	if err != nil {
		t.Fatalf("NewTestView ref: %v", err)
	}
	defer tvRef.Close()
	tvRef.StepFrame(0)

	_, _, got := tvDyn.Readback()
	_, _, want := tvRef.Readback()
	if !bytes.Equal(got, want) {
		t.Fatalf("composed local commit pixel mismatch vs fresh reference")
	}
}
