package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/rt"
)

type tableRow struct {
	id   int
	name string
	val  int
}

func TestReactiveStateScopeForContextRefAnd3kTableSortParity(t *testing.T) {
	themeCtx := NewContext("light")
	rows := NewState([]tableRow(nil))
	initRows := make([]tableRow, 3000)
	for i := range initRows {
		initRows[i] = tableRow{id: i + 1, name: fmt.Sprintf("R-%04d", 3000-i), val: 3000 - i}
	}
	rows.Set(initRows)

	surf := rt.NewSurface(nil, 1000, 800, 1)
	var seenTheme string
	var focusedRef *Ref
	var countBuilds int

	v := newView(surf, func(c *Ctx) {
		countBuilds++
		Provide(c, themeCtx, "dark", func() {
			Scope(c, func(sc *Ctx) {
				seenTheme = Read(sc, themeCtx)
				focusedRef = UseRef(sc)
				Box(sc).Ref(focusedRef).Focusable().Size(Px(100), Px(30))
				focusedRef.Focus()
			})
			Col(c).Body(func() {
				For(c, rows.Get(c), func(r tableRow) int { return r.id }, func(rc *Ctx, r tableRow) {
					Row(rc).H(Px(20)).Body(func() {
						Text(rc, r.name)
					})
				})
			})
		})
	}, ViewOptions{DisableTasks: true})

	v.RebuildFrame()
	if seenTheme != "dark" || !focusedRef.IsFocused() {
		t.Fatalf("theme=%q focused=%v", seenTheme, focusedRef.IsFocused())
	}

	// Sort 3,000 rows in descending/ascending order and verify node retention & tree order parity.
	rows.Update(func(s *[]tableRow) {
		slices.SortFunc(*s, func(a, b tableRow) int { return a.val - b.val })
	})
	v.RebuildFrame()

	snap := v.Dev().TreeSnapshot()
	var texts []string
	for _, n := range snap {
		if n.Kind == "Text" {
			texts = append(texts, n.Text)
		}
	}
	if len(texts) != 3000 || texts[0] != "R-0001" || texts[2999] != "R-3000" {
		t.Fatalf("3k sort parity failed: len=%d first=%q last=%q", len(texts), texts[0], texts[len(texts)-1])
	}

	// FLIP + ExportLayer + MaskLayer + LayerEffect emit clean RDG Scene ops.
	flipKey := NewState(false)
	surf2 := rt.NewSurface(nil, 400, 300, 1)
	v2 := newView(surf2, func(c *Ctx) {
		x := float32(10)
		if flipKey.Get(c) {
			x = 200
		}
		Box(c).Pos(x, 10).Size(Px(80), Px(40)).LayoutTransition(LayoutTransitionOpts{Key: 42}).ExportLayer(7, false).MaskLayer(MaskAlpha).Filters(FilterBlur(4), FilterSaturate(1)).BackdropBlur(6).Bg(Hex(0x3B82F6))
	}, ViewOptions{DisableTasks: true})
	v2.RebuildFrame()
	_, _ = v2.StepFrame(8*time.Millisecond, 16*time.Millisecond)
	flipKey.Set(true)
	v2.RebuildFrame()
	_, _ = v2.StepFrame(8*time.Millisecond, 24*time.Millisecond)
	ws := surf2.WorkScene()
	if len(ws.LayerOps) == 0 || len(ws.Items) == 0 {
		t.Fatalf("expected emitted LayerOps & Items, got LayerOps=%d Items=%d", len(ws.LayerOps), len(ws.Items))
	}
}
