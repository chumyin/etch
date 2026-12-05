package binding

import (
	"slices"
	"testing"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

func TestTableSnapshotCountsAndNonDestructiveScopes(t *testing.T) {
	t.Parallel()
	var nilTbl *Table
	if got := nilTbl.Snapshot(10); got.Epoch != 0 || got.PendingScopeCount != 0 {
		t.Fatalf("nil Snapshot = %+v, want zero", got)
	}

	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	tok := tbl.AddColorToken([4]float32{0.2, 0.4, 0.6, 1})
	look := tbl.AddLook(DefaultLookSpec)
	tbl.SetLookFlag(mot, look, LookHovered, true)
	tr := mot.AddSpring(motion.SpringSnappy, 0, 1, nil)
	scal := tbl.AddScalarTrack(tr, 0)
	ex := tbl.AddExpr(ExprSpec{Op: ExprScalar, Scalar: scal})
	col := tbl.AddColorBinding(ColorBindingSpec{Target: 1, Base: tok, Look: look})
	brush := tbl.AddBrushBinding(BrushBindingSpec{Target: 1, StartBase: tok, EndBase: tok})
	layer := tbl.AddLayerBinding(LayerBindingSpec{Target: 0})
	link := tbl.AddLink(LinkSpec{Motion: tr, TargetKind: LinkLayerDX, LayerBind: layer, InMin: 0, InMax: 1, OutMin: 0, OutMax: 10})

	// Flush once so active lists (ActiveLooks, ActiveScalars, ActiveLinks) are populated.
	tbl.Flush(sc, mot, 0)

	tbl.Scopes.Mark(3)
	tbl.Scopes.Mark(65)
	tbl.Scopes.Mark(130)

	capped := tbl.Snapshot(2)
	if capped.PendingScopeCount != 3 {
		t.Fatalf("PendingScopeCount=%d, want 3", capped.PendingScopeCount)
	}
	if !slices.Equal(capped.PendingScopeIDs, []uint32{3, 65}) {
		t.Fatalf("capped PendingScopeIDs=%v, want [3 65]", capped.PendingScopeIDs)
	}

	// Non-destructive: calling again with unlimited returns all 3 scopes intact.
	full := tbl.Snapshot(0)
	if full.Tokens != 1 || full.Looks != 1 || full.Scalars != 1 || full.Exprs != 1 ||
		full.Colors != 1 || full.Brushes != 1 || full.Layers != 1 || full.Links != 1 {
		t.Fatalf("unexpected live counts: %+v", full)
	}
	if full.ActiveLooks != 1 || full.ActiveScalars != 1 || full.ActiveLinks != 1 {
		t.Fatalf("unexpected active counts: %+v", full)
	}
	if full.PendingScopeCount != 3 || !slices.Equal(full.PendingScopeIDs, []uint32{3, 65, 130}) {
		t.Fatalf("Snapshot mutated or lost ScopeSet bits: %+v", full)
	}
	if !tbl.Scopes.HasDirty() || tbl.Scopes.Count() != 3 {
		t.Fatalf("ScopeSet dirty state altered after Snapshot")
	}

	// Free one of each and verify counts decrement.
	tbl.FreeLink(link)
	tbl.FreeLayerBinding(layer)
	tbl.FreeBrushBinding(brush)
	tbl.FreeColorBinding(col)
	tbl.RemoveExpr(ex)
	tbl.FreeScalar(mot, scal)
	tbl.FreeLook(mot, look)
	tbl.FreeToken(tok)

	after := tbl.Snapshot(0)
	if after.Tokens != 0 || after.Looks != 0 || after.Scalars != 0 || after.Exprs != 0 ||
		after.Colors != 0 || after.Brushes != 0 || after.Layers != 0 || after.Links != 0 {
		t.Fatalf("expected all 0 after frees, got %+v", after)
	}
}
