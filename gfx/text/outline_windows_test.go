//go:build windows && (amd64 || arm64)

package text

import (
	"math"
	"testing"
)

func outlineBounds(segs []PathSeg) (minX, minY, maxX, maxY float32, moves, closes int) {
	minX, minY = float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY = -float32(math.MaxFloat32), -float32(math.MaxFloat32)
	upd := func(pt [2]float32) {
		minX = min(minX, pt[0])
		minY = min(minY, pt[1])
		maxX = max(maxX, pt[0])
		maxY = max(maxY, pt[1])
	}
	for _, s := range segs {
		switch s.Op {
		case PathMove:
			moves++
			upd(s.Pts[0])
		case PathLine:
			upd(s.Pts[0])
		case PathQuad:
			upd(s.Pts[0])
			upd(s.Pts[1])
		case PathCubic:
			upd(s.Pts[0])
			upd(s.Pts[1])
			upd(s.Pts[2])
		case PathClose:
			closes++
		}
	}
	return
}

func TestGlyphPathWindowsASCIIAndCJK(t *testing.T) {
	t.Parallel()
	s := newSystem()
	defer s.CloseEngine()

	// ASCII capitals & descenders, verifying y-up convention matching outline_darwin.go.
	l := s.Layout(Params{Text: "HOg ", Style: Style{Size: 32}})
	if len(l.Lines) != 1 || len(l.Lines[0].Glyphs) < 3 {
		t.Fatalf("unexpected layout: %+v", l.Lines)
	}
	gs := l.Lines[0].Glyphs

	// 'H' — should sit on/above baseline (y-up: maxY > 0, roughly near CapHeight).
	hSegs := GlyphPath(gs[0].Font, gs[0].ID)
	if len(hSegs) == 0 {
		t.Fatal("expected non-empty outline for 'H'")
	}
	hMinX, hMinY, hMaxX, hMaxY, hMoves, hCloses := outlineBounds(hSegs)
	if hMoves == 0 || hCloses == 0 {
		t.Fatalf("'H' outline missing move/close: moves=%d closes=%d", hMoves, hCloses)
	}
	if hMaxY <= 0 || hMaxX <= hMinX {
		t.Fatalf("'H' bbox not y-up or empty: [%v,%v]..[%v,%v]", hMinX, hMinY, hMaxX, hMaxY)
	}
	if hMaxY < gs[0].Font.Size*0.4 || hMaxY > gs[0].Font.Ascent*1.3 {
		t.Fatalf("'H' cap height out of expected DIP range: maxY=%v (size=%v ascent=%v)", hMaxY, gs[0].Font.Size, gs[0].Font.Ascent)
	}

	// 'O' — outer + inner contour -> at least 2 moves & 2 closes.
	oSegs := GlyphPath(gs[1].Font, gs[1].ID)
	if len(oSegs) == 0 {
		t.Fatal("expected non-empty outline for 'O'")
	}
	_, _, _, _, oMoves, oCloses := outlineBounds(oSegs)
	if oMoves < 2 || oCloses < 2 {
		t.Fatalf("'O' expected >=2 contours, got moves=%d closes=%d", oMoves, oCloses)
	}

	// 'g' — descender must reach below baseline (y-up: minY < 0).
	gSegs := GlyphPath(gs[2].Font, gs[2].ID)
	if len(gSegs) == 0 {
		t.Fatal("expected non-empty outline for 'g'")
	}
	_, gMinY, _, gMaxY, _, _ := outlineBounds(gSegs)
	if gMinY >= 0 || gMaxY <= 0 {
		t.Fatalf("'g' expected minY < 0 and maxY > 0 (y-up), got [%v, %v]", gMinY, gMaxY)
	}

	// Space glyph should have no outline segments.
	if len(gs) >= 4 {
		if sp := GlyphPath(gs[3].Font, gs[3].ID); len(sp) != 0 {
			t.Fatalf("expected empty outline for space, got %d segs", len(sp))
		}
	}

	// Scaling proportionality: doubling font size doubles outline height.
	l2 := s.Layout(Params{Text: "H", Style: Style{Size: 64}})
	hSegs2 := GlyphPath(l2.Lines[0].Glyphs[0].Font, l2.Lines[0].Glyphs[0].ID)
	if len(hSegs2) == 0 {
		t.Fatal("expected non-empty outline for 64 DIP 'H'")
	}
	_, h2MinY, _, h2MaxY, _, _ := outlineBounds(hSegs2)
	ratio := (h2MaxY - h2MinY) / (hMaxY - hMinY)
	if ratio < 1.95 || ratio > 2.05 {
		t.Fatalf("outline scaling ratio = %v, want ~2.0", ratio)
	}

	// CJK glyph outline.
	lc := s.Layout(Params{Text: "中汉", Style: Style{Size: 28}})
	if len(lc.Lines) != 1 || len(lc.Lines[0].Glyphs) < 2 {
		t.Fatalf("unexpected CJK layout: %+v", lc.Lines)
	}
	for i, g := range lc.Lines[0].Glyphs {
		segs := GlyphPath(g.Font, g.ID)
		if len(segs) == 0 {
			t.Fatalf("CJK glyph %d returned empty outline", i)
		}
		minX, minY, maxX, maxY, moves, closes := outlineBounds(segs)
		if moves == 0 || closes == 0 || maxX <= minX || maxY <= minY || maxY <= 0 {
			t.Fatalf("CJK glyph %d invalid bbox [%v,%v]..[%v,%v] moves=%d closes=%d", i, minX, minY, maxX, maxY, moves, closes)
		}
	}

	// Color emoji font must return nil so callers use ColorGlyphBitmap / AtlasColor.
	le := s.Layout(Params{Text: "😀", Style: Style{Size: 32}})
	if len(le.Lines) == 1 && len(le.Lines[0].Glyphs) > 0 && le.Lines[0].Glyphs[0].Font.Color() {
		if segs := GlyphPath(le.Lines[0].Glyphs[0].Font, le.Lines[0].Glyphs[0].ID); segs != nil {
			t.Fatalf("expected nil GlyphPath for color emoji font, got %d segs", len(segs))
		}
	}
}
