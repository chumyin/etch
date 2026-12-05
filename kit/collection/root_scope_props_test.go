package collection_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestCollectionRootPropsPreservedAcrossInternalRebuilds(t *testing.T) {
	// 1. Combobox: caller Size/Pad must survive opening popup and query filtering.
	comboVal := ui.NewState("")
	comboQ := ui.NewState("")
	var comboBounds geom.RectF
	comboItems := []string{"Alpha", "Beta", "Gamma"}
	parentBuilds := 0

	tvCombo, err := uitest.NewTestView(func(c *ui.Ctx) {
		parentBuilds++
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			collection.Combobox(c.KeyStr("cb"), comboVal, comboQ, comboItems,
				func(c *ui.Ctx, h ui.Handle, item string, _, _, _ bool) {
					h.Size(ui.Px(180), ui.Px(24)).Body(func() {
						ui.Text(c, item, text.Style{Size: 12})
					})
				},
				collection.ComboboxOpts[string]{Label: "Combo", OpenOnFocus: true},
			).Size(ui.Px(210), ui.Px(34)).Pad(ui.Edge{Left: 8, Right: 8}).
				OnLayout(func(b, _ geom.RectF) { comboBounds = b })
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("Combobox NewTestView: %v", err)
	}
	defer tvCombo.Close()
	tvCombo.StepFrame(0)
	if comboBounds.W != 210 || comboBounds.H != 34 {
		t.Fatalf("initial Combobox bounds = %+v, want 210x34", comboBounds)
	}
	buildsBefore := parentBuilds
	comboQ.Set("Be")
	tvCombo.StepFrame(16 * time.Millisecond)
	if parentBuilds != buildsBefore {
		t.Fatalf("Combobox query update rebuilt parent (%d -> %d)", buildsBefore, parentBuilds)
	}
	if comboBounds.W != 210 || comboBounds.H != 34 {
		t.Fatalf("after query update Combobox bounds = %+v, want 210x34 (caller Size lost)", comboBounds)
	}

	// 2. TreeView: caller Size/Pad must survive node expand/collapse without parent rebuild.
	treeSt := collection.NewTreeState[string](focus.SelectionSingle)
	treeRoots := []string{"root"}
	var treeBounds geom.RectF
	treeBuilds := 0
	tvTree, err := uitest.NewTestView(func(c *ui.Ctx) {
		treeBuilds++
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			collection.TreeView(c.KeyStr("tree"), treeRoots, treeSt,
				func(c *ui.Ctx, h ui.Handle, item string, _ collection.TreeNodeState[string]) {
					h.Size(ui.Fill, ui.Px(24)).Body(func() {
						ui.Text(c, item, text.Style{Size: 12})
					})
				},
				collection.TreeOpts[string]{
					Label: "Files",
					GetChildren: func(item string) []string {
						if item == "root" {
							return []string{"child1", "child2"}
						}
						return nil
					},
				},
			).Size(ui.Px(220), ui.Px(140)).Pad(ui.PadAll(8)).
				OnLayout(func(b, _ geom.RectF) { treeBounds = b })
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("TreeView NewTestView: %v", err)
	}
	defer tvTree.Close()
	tvTree.StepFrame(0)
	if treeBounds.W != 220 || treeBounds.H != 140 {
		t.Fatalf("initial TreeView bounds = %+v, want 220x140", treeBounds)
	}
	treeBefore := treeBuilds
	treeSt.Expand("root")
	tvTree.StepFrame(16 * time.Millisecond)
	if treeBuilds != treeBefore {
		t.Fatalf("TreeView expand rebuilt parent (%d -> %d)", treeBefore, treeBuilds)
	}
	if treeBounds.W != 220 || treeBounds.H != 140 {
		t.Fatalf("after expand TreeView bounds = %+v, want 220x140 (caller Size lost)", treeBounds)
	}

	// 3. Table: caller Size must survive sort and selection updates without parent rebuild.
	cols := []collection.TableColumn[string]{
		{ID: "name", Label: "Name", Width: 120, Sortable: true},
	}
	tableSt := collection.NewTableState(cols, focus.SelectionSingle)
	var tableBounds geom.RectF
	tableBuilds := 0
	tvTable, err := uitest.NewTestView(func(c *ui.Ctx) {
		tableBuilds++
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			collection.Table(c.KeyStr("tbl"), []string{"A", "B"}, cols, tableSt,
				func(c *ui.Ctx, p collection.TableHeaderCellParts[string]) {
					p.Handle.Size(ui.Fill, ui.Px(28)).Body(func() {
						ui.Text(c, p.Column.Label, text.Style{Size: 12})
					})
				},
				func(c *ui.Ctx, h ui.Handle, row string, _ int, _ collection.TableColumn[string], _ int) {
					h.Size(ui.Px(120), ui.Px(24)).Body(func() {
						ui.Text(c, row, text.Style{Size: 12})
					})
				},
				collection.TableOpts[string]{Label: "Data"},
			).Size(ui.Px(240), ui.Px(150)).
				OnLayout(func(b, _ geom.RectF) { tableBounds = b })
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("Table NewTestView: %v", err)
	}
	defer tvTable.Close()
	tvTable.StepFrame(0)
	if tableBounds.W != 240 || tableBounds.H != 150 {
		t.Fatalf("initial Table bounds = %+v, want 240x150", tableBounds)
	}
	tableBefore := tableBuilds
	tableSt.SetSort("name", collection.SortAsc)
	tvTable.StepFrame(16 * time.Millisecond)
	if tableBuilds != tableBefore {
		t.Fatalf("Table sort rebuilt parent (%d -> %d)", tableBefore, tableBuilds)
	}
	if tableBounds.W != 240 || tableBounds.H != 150 {
		t.Fatalf("after sort Table bounds = %+v, want 240x150 (caller Size lost)", tableBounds)
	}

	// 4. VirtualList: caller Size must survive selection update without parent rebuild.
	vlSel := focus.NewSelectionModel[int](focus.SelectionSingle)
	var vlBounds geom.RectF
	vlBuilds := 0
	tvVL, err := uitest.NewTestView(func(c *ui.Ctx) {
		vlBuilds++
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			collection.VirtualList(c.KeyStr("vl"), collection.VirtualListOpts{
				ItemCount:      50,
				RowHeight:      24,
				ViewportHeight: 120,
				Selection:      vlSel,
				RenderRow: func(c *ui.Ctx, h ui.Handle, idx int) {
					h.Body(func() { ui.Box(c).Size(ui.Fill, ui.Px(24)) })
				},
			}).Size(ui.Px(215), ui.Px(125)).
				OnLayout(func(b, _ geom.RectF) { vlBounds = b })
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("VirtualList NewTestView: %v", err)
	}
	defer tvVL.Close()
	tvVL.StepFrame(0)
	if vlBounds.W != 215 || vlBounds.H != 125 {
		t.Fatalf("initial VirtualList bounds = %+v, want 215x125", vlBounds)
	}
	vlBefore := vlBuilds
	vlSel.Select(3)
	tvVL.StepFrame(16 * time.Millisecond)
	if vlBuilds != vlBefore {
		t.Fatalf("VirtualList select rebuilt parent (%d -> %d)", vlBefore, vlBuilds)
	}
	if vlBounds.W != 215 || vlBounds.H != 125 {
		t.Fatalf("after select VirtualList bounds = %+v, want 215x125 (caller Size lost)", vlBounds)
	}

	// 5. VirtualGrid: caller Size must survive layout viewport growth rebuild.
	var vgBounds geom.RectF
	tvVG, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			collection.VirtualGrid(c.KeyStr("vg"), collection.VirtualGridOpts{
				RowCount:  20,
				ColCount:  10,
				RowHeight: 24,
				ColWidth:  60,
				RenderCell: func(c *ui.Ctx, _, _ int, _ geom.RectF) {
					ui.Box(c).Size(ui.Px(60), ui.Px(24))
				},
			}).Size(ui.Px(230), ui.Px(135)).
				OnLayout(func(b, _ geom.RectF) { vgBounds = b })
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("VirtualGrid NewTestView: %v", err)
	}
	defer tvVG.Close()
	tvVG.StepFrame(0)
	tvVG.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 40})
	tvVG.StepFrame(16 * time.Millisecond)
	if vgBounds.W != 230 || vgBounds.H != 135 {
		t.Fatalf("VirtualGrid bounds = %+v, want 230x135 (caller Size lost)", vgBounds)
	}
}
