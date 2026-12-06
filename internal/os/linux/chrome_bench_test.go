//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bytes"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

func newBenchBackend() *Backend {
	b := New().(*Backend)
	b.themeSource = "dark"
	return b
}

func newBenchPopupMenu(scale float64) *popupMenu {
	items := []*driver.MenuItem{
		{ID: 1, Label: "New File", Accelerator: "CmdOrCtrl+N", Enabled: true, Visible: true},
		{ID: 2, Label: "Open Recent", Type: driver.MenuItemSubmenu, Enabled: true, Visible: true, Submenu: &driver.Menu{
			Items: []*driver.MenuItem{{ID: 20, Label: "project.go", Enabled: true, Visible: true}},
		}},
		{ID: 3, Label: "Save", Accelerator: "CmdOrCtrl+S", Enabled: true, Visible: true},
		{ID: 4, Label: "Save As…", Accelerator: "CmdOrCtrl+Shift+S", Enabled: true, Visible: true},
		{Type: driver.MenuItemSeparator, Visible: true},
		{ID: 5, Label: "Word Wrap", Type: driver.MenuItemCheckbox, Checked: true, Enabled: true, Visible: true},
		{ID: 6, Label: "Dark Theme", Type: driver.MenuItemRadio, Checked: true, Enabled: true, Visible: true},
		{ID: 7, Label: "Light Theme", Type: driver.MenuItemRadio, Enabled: true, Visible: true},
		{Type: driver.MenuItemSeparator, Visible: true},
		{ID: 8, Label: "刷新环境审计 — Wayland", Accelerator: "CmdOrCtrl+R", Enabled: true, Visible: true},
		{ID: 9, Label: "Disabled Action", Enabled: false, Visible: true},
		{ID: 10, Label: "Quit", Accelerator: "CmdOrCtrl+Q", Enabled: true, Visible: true},
	}
	pm := &popupMenu{
		b:          newBenchBackend(),
		scale:      scale,
		hoverIdx:   3,
		pressedIdx: -1,
		openSubIdx: -1,
		dark:       true,
	}
	pm.layoutRows(items)
	pm.layer.surface = fakeSurface(1001)
	return pm
}

func newBenchMessageBox(scale float64) *messageBox {
	b := newBenchBackend()
	opts := &driver.MessageBoxOptions{
		Title:          "Confirm Changes",
		Message:        "Do you want to save the changes you made to internal/os/linux/chrome_canvas.go?",
		Detail:         "Your changes will be lost if you don't save them. 这是一段用于验证多行中英文混排换行与渲染性能的说明文字。",
		Buttons:        []string{"Cancel", "Don't Save", "Save"},
		DefaultID:      2,
		CancelID:       0,
		DestructiveIDs: []int{1},
		CheckboxLabel:  "Apply to all open documents",
	}
	mb := &messageBox{
		b:          b,
		opts:       opts,
		width:      msgBoxMinWidth,
		scale:      scale,
		hoverBtn:   1,
		pressedBtn: -1,
		focusIdx:   -1,
		checked:    true,
		dark:       true,
	}
	mb.layout(opts.Buttons)
	mb.layer.surface = fakeSurface(1002)
	return mb
}

func newBenchCSDTitleBar(scale float64) *csdTitleBar {
	b := newBenchBackend()
	w := &window{
		b:           b,
		width:       960,
		height:      640,
		scale:       scale,
		title:       "Etch — internal/os/linux/chrome_titlebar.go — 刷新环境审计与高性能渲染基准",
		focused:     true,
		closable:    true,
		maximizable: true,
		minimizable: true,
		resizable:   true,
	}
	bar := &csdTitleBar{
		w:         w,
		leading:   nil,
		trailing:  []string{winBtnMinimize, winBtnMaximize, winBtnClose},
		width:     960,
		height:    csdTitleBarHeight,
		visible:   true,
		hoverKind: winBtnClose,
	}
	bar.layer.surface = fakeSurface(1003)
	return bar
}

func newBenchWindowButtons(scale float64) *windowButtonsOverlay {
	b := newBenchBackend()
	w := &window{
		b:           b,
		width:       960,
		height:      640,
		scale:       scale,
		focused:     true,
		closable:    true,
		maximizable: true,
		minimizable: true,
		resizable:   true,
	}
	btns := []string{winBtnMinimize, winBtnMaximize, winBtnClose}
	ov := &windowButtonsOverlay{
		w:          w,
		buttons:    btns,
		width:      stripWidth(len(btns)),
		height:     titleBarDefaultHeight,
		hoverIdx:   2,
		pressedIdx: -1,
	}
	ov.layer.surface = fakeSurface(1004)
	return ov
}

func BenchmarkChromeCanvasFillRoundRect2x(b *testing.B) {
	pal := paletteFor(true)
	c := newBGRACanvasScaled(280, 360, 2.0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		c.fillRoundRect(0, 0, 280, 360, popupCornerRadius, pal.bg)
	}
}

func BenchmarkChromeCanvasStrokeRoundRect2x(b *testing.B) {
	pal := paletteFor(true)
	c := newBGRACanvasScaled(280, 360, 2.0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		c.strokeRoundRect(0, 0, 280, 360, popupCornerRadius, pal.border)
	}
}

func BenchmarkChromeCanvasFillRect2x(b *testing.B) {
	pal := paletteFor(true)
	c := newBGRACanvasScaled(480, 220, 2.0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		c.fillRect(0, 0, 480, 220, pal.bg)
	}
}

func BenchmarkChromePopupRender2x(b *testing.B) {
	pm := newBenchPopupMenu(2.0)
	pm.render() // warm glyph cache
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		pm.hoverIdx = (pm.hoverIdx + 1) % len(pm.rows)
		pm.render()
	}
}

func BenchmarkChromeDialogRender2x(b *testing.B) {
	mb := newBenchMessageBox(2.0)
	mb.render() // warm glyph cache
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		mb.render()
	}
}

func BenchmarkChromeCSDTitleBarRender2x(b *testing.B) {
	bar := newBenchCSDTitleBar(2.0)
	bar.render() // warm glyph cache
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		bar.render()
	}
}

func BenchmarkChromeWindowButtonsRender2x(b *testing.B) {
	ov := newBenchWindowButtons(2.0)
	ov.render()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ov.render()
	}
}

func BenchmarkChromeMeasureTextWrapped(b *testing.B) {
	const msg = "Your changes will be lost if you don't save them. 这是一段用于验证多行中英文混排换行与渲染性能的说明文字。"
	measureChromeText(msg, 392, true) // warm font stack
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		measureChromeText(msg, 392, true)
	}
}

func BenchmarkChromeTruncateText(b *testing.B) {
	const title = "Etch — internal/os/linux/chrome_titlebar.go — 刷新环境审计与高性能渲染基准"
	truncateChromeText(title, 420, false) // warm font stack
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		truncateChromeText(title, 420, false)
	}
}

func BenchmarkChromeDrawText2x(b *testing.B) {
	pal := paletteFor(true)
	c := newBGRACanvasScaled(440, 40, 2.0)
	const line = "Save Changes — 刷新环境审计 (Ctrl+Shift+S)"
	c.drawChromeTextCentered(14, 20, line, false, pal.text) // warm glyph cache
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		c.drawChromeTextCentered(14, 20, line, false, pal.text)
	}
}

func referenceFillRoundRect(c *bgraCanvas, x, y, w, h, r int, col color.NRGBA) {
	if r <= 0 {
		c.fillRect(x, y, w, h, col)
		return
	}
	s := c.scale
	fx, fy, fw, fh := float64(x)*s, float64(y)*s, float64(w)*s, float64(h)*s
	fr := min(float64(r)*s, min(fw/2, fh/2))
	x0, y0 := max(int(math.Floor(fx)), 0), max(int(math.Floor(fy)), 0)
	x1, y1 := min(int(math.Ceil(fx+fw)), c.pw), min(int(math.Ceil(fy+fh)), c.ph)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dist := roundRectSDF(float64(px)+0.5, float64(py)+0.5, fx, fy, fw, fh, fr)
			if dist >= 0.5 {
				continue
			}
			c.blendCoverage(px, py, col, clamp01(0.5-dist))
		}
	}
}

func referenceStrokeRoundRect(c *bgraCanvas, x, y, w, h, r int, col color.NRGBA) {
	s := c.scale
	fx, fy, fw, fh := float64(x)*s, float64(y)*s, float64(w)*s, float64(h)*s
	fr := min(float64(r)*s, min(fw/2, fh/2))
	strokeW := 1.0
	if s >= chromeHiDPIStrokeThreshold {
		strokeW = math.Round(s)
	}
	x0, y0 := max(int(math.Floor(fx)), 0), max(int(math.Floor(fy)), 0)
	x1, y1 := min(int(math.Ceil(fx+fw)), c.pw), min(int(math.Ceil(fy+fh)), c.ph)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dist := roundRectSDF(float64(px)+0.5, float64(py)+0.5, fx, fy, fw, fh, fr)
			if dist >= 0.5 || dist <= -(strokeW+0.5) {
				continue
			}
			c.blendCoverage(px, py, col, min(clamp01(0.5-dist), clamp01(dist+strokeW+0.5)))
		}
	}
}

func TestChromeCanvasAndFontFastPathParity(t *testing.T) {
	pal := paletteFor(true)
	cases := []struct {
		w, h, x, y, rw, rh, r int
		scale                 float64
		col                   color.NRGBA
	}{
		{280, 120, 0, 0, 280, 120, 8, 1.0, pal.bg},
		{280, 120, 0, 0, 280, 120, 8, 1.25, pal.bg},
		{280, 120, 0, 0, 280, 120, 8, 1.5, pal.bg},
		{280, 120, 0, 0, 280, 120, 8, 2.0, pal.bg},
		{280, 120, 0, 0, 280, 120, 8, 3.0, pal.accent},
		{100, 40, 4, 3, 92, 34, 5, 1.5, pal.hover},
		{32, 32, 5, 5, 16, 16, 4, 2.0, pal.accent},
		{32, 32, 5, 5, 9, 9, 1, 2.0, pal.text},
		{32, 32, 3, 3, 18, 18, 9, 1.25, color.NRGBA{R: 120, G: 200, B: 80, A: 180}},
	}
	for i, tc := range cases {
		// Compare fillRoundRect over non-empty background so blending parity is verified too.
		fast := newBGRACanvasScaled(tc.w, tc.h, tc.scale)
		ref := newBGRACanvasScaled(tc.w, tc.h, tc.scale)
		fast.fillRect(0, 0, tc.w, tc.h, pal.surface)
		ref.fillRect(0, 0, tc.w, tc.h, pal.surface)

		fast.fillRoundRect(tc.x, tc.y, tc.rw, tc.rh, tc.r, tc.col)
		referenceFillRoundRect(ref, tc.x, tc.y, tc.rw, tc.rh, tc.r, tc.col)
		if !bytes.Equal(fast.pix, ref.pix) {
			t.Fatalf("case %d (scale=%.2f r=%d): fillRoundRect diverged from reference SDF", i, tc.scale, tc.r)
		}

		fast.strokeRoundRect(tc.x, tc.y, tc.rw, tc.rh, tc.r, pal.border)
		referenceStrokeRoundRect(ref, tc.x, tc.y, tc.rw, tc.rh, tc.r, pal.border)
		if !bytes.Equal(fast.pix, ref.pix) {
			t.Fatalf("case %d (scale=%.2f r=%d): strokeRoundRect diverged from reference SDF", i, tc.scale, tc.r)
		}
	}

	// Verify linear chrome text wrapping matches reference wrapLines across mixed Latin+CJK.
	samples := []string{
		"First line\n\nSecond line with several words that should wrap cleanly",
		"Your changes will be lost if you don't save them. 这是一段用于验证多行中英文混排换行与渲染性能的说明文字。",
		"这是一个没有空格的中文长句子用于测试自动换行是否正常工作",
		"word1   word2   word3   supercalifragilisticexpialidocious",
	}
	for _, s := range samples {
		for _, maxW := range []int{0, 60, 140, 392} {
			for _, small := range []bool{false, true} {
				gotLines, gotW, _ := wrapAndMeasureChromeText(s, maxW, small)
				wantLines := wrapLines(s, maxW, func(line string) int { return measureChromeLine(line, small) })
				if !slices.Equal(gotLines, wantLines) {
					t.Fatalf("wrap mismatch (maxW=%d small=%v):\n got: %q\nwant: %q", maxW, small, gotLines, wantLines)
				}
				wantW := 0
				for _, l := range wantLines {
					wantW = max(wantW, measureChromeLine(l, small))
				}
				if gotW != wantW {
					t.Fatalf("wrap maxW mismatch (maxW=%d small=%v): got %d, want %d", maxW, small, gotW, wantW)
				}
			}
		}
	}

	// Verify linear truncateChromeText matches binary-search semantics.
	title := "Etch — internal/os/linux/chrome_titlebar.go — 刷新环境审计与高性能渲染基准"
	for _, maxW := range []int{10, 40, 80, 200, 420, 1200} {
		got := truncateChromeText(title, maxW, false)
		if measureChromeLine(title, false) <= maxW {
			if got != title {
				t.Fatalf("truncateChromeText(%d) = %q, want unchanged", maxW, got)
			}
			continue
		}
		if !strings.HasSuffix(got, "…") {
			t.Fatalf("truncateChromeText(%d) = %q, want trailing ellipsis", maxW, got)
		}
		if got != "…" && measureChromeLine(got, false) > maxW {
			t.Fatalf("truncateChromeText(%d) = %q exceeds maxW (%d)", maxW, got, measureChromeLine(got, false))
		}
	}
}
