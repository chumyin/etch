package text

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func assertLayoutBitExact(t *testing.T, name string, got, want *Layout) {
	t.Helper()
	if string(got.Runes) != string(want.Runes) {
		t.Fatalf("%s: Runes mismatch len=%d vs %d", name, len(got.Runes), len(want.Runes))
	}
	if len(got.Lines) != len(want.Lines) {
		t.Fatalf("%s: line count=%d, want=%d", name, len(got.Lines), len(want.Lines))
	}
	if math.Abs(float64(got.Width-want.Width)) > 1e-3 {
		t.Fatalf("%s: layout Width=%.5f, want=%.5f", name, got.Width, want.Width)
	}
	if math.Abs(float64(got.Height-want.Height)) > 1e-2 {
		t.Fatalf("%s: layout Height=%.5f, want=%.5f", name, got.Height, want.Height)
	}
	for i := range want.Lines {
		gl, wl := &got.Lines[i], &want.Lines[i]
		if gl.Start != wl.Start || gl.End != wl.End || gl.RTL != wl.RTL {
			t.Fatalf("%s line %d bounds=(%d..%d, rtl=%v), want=(%d..%d, rtl=%v)",
				name, i, gl.Start, gl.End, gl.RTL, wl.Start, wl.End, wl.RTL)
		}
		if math.Abs(float64(gl.X-wl.X)) > 1e-3 ||
			math.Abs(float64(gl.Y-wl.Y)) > 1e-3 ||
			math.Abs(float64(gl.Width-wl.Width)) > 1e-3 ||
			math.Abs(float64(gl.Height-wl.Height)) > 1e-3 ||
			math.Abs(float64(gl.Baseline-wl.Baseline)) > 1e-3 {
			t.Fatalf("%s line %d geom=(%.4f,%.4f,%.4f,%.4f,base=%.4f), want=(%.4f,%.4f,%.4f,%.4f,base=%.4f)",
				name, i, gl.X, gl.Y, gl.Width, gl.Height, gl.Baseline, wl.X, wl.Y, wl.Width, wl.Height, wl.Baseline)
		}
		if len(gl.Glyphs) != len(wl.Glyphs) {
			t.Fatalf("%s line %d glyphs=%d, want=%d", name, i, len(gl.Glyphs), len(wl.Glyphs))
		}
		for gi := range wl.Glyphs {
			gg, wg := &gl.Glyphs[gi], &wl.Glyphs[gi]
			if gg.ID != wg.ID || gg.Cluster != wg.Cluster || gg.Runes != wg.Runes || gg.RTL != wg.RTL || gg.Object != wg.Object {
				t.Fatalf("%s line %d glyph %d meta=(%d,%d,%d,%v), want=(%d,%d,%d,%v)",
					name, i, gi, gg.ID, gg.Cluster, gg.Runes, gg.RTL, wg.ID, wg.Cluster, wg.Runes, wg.RTL)
			}
			if math.Abs(float64(gg.X-wg.X)) > 1e-3 ||
				math.Abs(float64(gg.Y-wg.Y)) > 1e-3 ||
				math.Abs(float64(gg.Advance-wg.Advance)) > 1e-3 {
				t.Fatalf("%s line %d glyph %d pos=(%.4f,%.4f,adv=%.4f), want=(%.4f,%.4f,adv=%.4f)",
					name, i, gi, gg.X, gg.Y, gg.Advance, wg.X, wg.Y, wg.Advance)
			}
		}
	}
}

func TestLayoutFromMultiParagraphIncrementalParity(t *testing.T) {
	sys := newSystem()

	var doc strings.Builder
	for i := range 16 {
		if i%5 == 3 {
			doc.WriteString("\n") // empty paragraph
			continue
		}
		fmt.Fprintf(&doc, "Paragraph %02d: Mixed ASCII and 中文排版 incremental check line %d.\n", i, i)
	}
	doc.WriteString("Final paragraph without trailing newline")
	baseText := doc.String()

	configs := []struct {
		name  string
		width float32
		align Align
		just  bool
		ind   float32
	}{
		{"start_wrap", 320, Start, false, 0},
		{"center_wrap", 320, Center, false, 0},
		{"end_wrap", 320, End, false, 0},
		{"justify_wrap", 300, Start, true, 0},
		{"indent_wrap", 320, Start, false, 18},
		{"nowrap_left", 0, Left, false, 0},
	}

	for _, cfg := range configs {
		t.Run(cfg.name, func(t *testing.T) {
			p0 := Params{
				Text:    baseText,
				Style:   Style{Size: 14, LineHeight: 1.4},
				Width:   cfg.width,
				Align:   cfg.align,
				Justify: cfg.just,
				Indent:  cfg.ind,
			}
			prev := sys.LayoutFrom(nil, p0)

			edits := []struct {
				name string
				fn   func(string) string
			}{
				{"insert_mid_wrap", func(s string) string {
					return strings.Replace(s, "Paragraph 07:", "Paragraph 07: [INSERTED 汉字 wrapping text here]", 1)
				}},
				{"delete_mid", func(s string) string {
					return strings.Replace(s, " [INSERTED 汉字 wrapping text here]", "", 1)
				}},
				{"split_newline", func(s string) string {
					return strings.Replace(s, "Paragraph 04: ", "Paragraph 04:\nNew split ", 1)
				}},
				{"merge_newline", func(s string) string {
					return strings.Replace(s, "Paragraph 04:\nNew split ", "Paragraph 04: ", 1)
				}},
				{"edit_empty_para", func(s string) string {
					return strings.Replace(s, "\n\n", "\nFilled empty line\n", 1)
				}},
				{"edit_first_para", func(s string) string {
					return "Edited " + s
				}},
				{"edit_last_para", func(s string) string {
					return s + " + tail edit"
				}},
				{"add_trailing_nl", func(s string) string {
					return s + "\n"
				}},
			}

			for _, ed := range edits {
				nextP := p0
				nextP.Text = ed.fn(prev.Params.Text)
				got := sys.LayoutFrom(prev, nextP)
				want := sys.Shape(nextP)
				assertLayoutBitExact(t, ed.name, got, want)
				prev = got
			}
		})
	}

	// Styled Spans + CRLF incremental parity.
	crlfBase := "Alpha paragraph\r\nBeta bold word here\r\nGamma final paragraph"
	spansBase := EncodeSpans([]Span{
		{End: 22},
		{End: 26, Weight: 700},
		{End: len([]rune(crlfBase))},
	})
	spPrev := sys.LayoutFrom(nil, Params{
		Text:  crlfBase,
		Spans: spansBase,
		Style: Style{Size: 15, LineHeight: 1.45},
		Width: 260,
	})
	editedCRLF := "Alpha paragraph\r\nBeta bold 汉字 expanded word here\r\nGamma final paragraph"
	editedSpans := EncodeSpans([]Span{
		{End: 22},
		{End: 26, Weight: 700},
		{End: len([]rune(editedCRLF))},
	})
	spNext := Params{
		Text:  editedCRLF,
		Spans: editedSpans,
		Style: Style{Size: 15, LineHeight: 1.45},
		Width: 260,
	}
	assertLayoutBitExact(t, "spans_crlf", sys.LayoutFrom(spPrev, spNext), sys.Shape(spNext))
}
