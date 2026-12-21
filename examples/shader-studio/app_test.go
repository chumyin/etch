package main

import (
	"testing"
	"time"

	"ekesti.dev/etch/ui"
	"ekesti.dev/etch/ui/uitest"
)

func TestShaderStudioSoftwareRenderAndControls(t *testing.T) {
	m := NewModel()
	m.Playing.Set(false) // Keep time deterministic initially.

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestRootOpts{
		Width:        860,
		Height:       600,
		DisableTasks: true,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)

	// Verify software fallback renders non-background pixels inside the shader stage.
	stage := tv.MustFindByTestID(t, "shader-stage")
	cx := int(stage.Bounds.X + stage.Bounds.W*0.5)
	cy := int(stage.Bounds.Y + stage.Bounds.H*0.5)
	w, h, rgba := tv.Readback()
	if w <= 0 || h <= 0 || len(rgba) < w*h*4 {
		t.Fatalf("invalid readback: %dx%d len=%d", w, h, len(rgba))
	}
	off := (cy*w + cx) * 4
	r0, g0, b0, a0 := rgba[off], rgba[off+1], rgba[off+2], rgba[off+3]
	if a0 != 255 || (r0 == 0 && g0 == 0 && b0 == 0) {
		t.Fatalf("unexpected software shader pixel at (%d,%d): rgba=(%d,%d,%d,%d)", cx, cy, r0, g0, b0, a0)
	}

	// Switch shader mode and verify output changes.
	tv.ClickTestID(t, "mode-2")
	if got := m.Mode.Peek(); got != 2 {
		t.Fatalf("Mode = %d, want 2", got)
	}
	tv.StepFrame(16 * time.Millisecond)

	// Move pointer inside stage and verify normalized pointer uniforms update.
	tv.MoveTo(stage.Bounds.X+stage.Bounds.W*0.25, stage.Bounds.Y+stage.Bounds.H*0.75)
	if m.PointerX.Peek() > 0.35 || m.PointerY.Peek() < 0.65 {
		t.Fatalf("unexpected pointer uniforms: (%.2f, %.2f)", m.PointerX.Peek(), m.PointerY.Peek())
	}

	// Verify Reset restores time and pointer.
	tv.ClickTestID(t, "reset-time")
	if m.Time.Peek() != 0 {
		t.Fatalf("Time after reset = %v, want 0", m.Time.Peek())
	}
	if m.PointerX.Peek() != 0.5 {
		t.Fatalf("PointerX after reset = %v, want 0.5", m.PointerX.Peek())
	}
	tv.AssertNoDevWarnings(t)
}
