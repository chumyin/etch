package macos

import (
	"testing"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/enginetest"
)

func TestShowDefinitionHelpers(t *testing.T) {
	if CanShowDefinition(nil) {
		t.Fatal("CanShowDefinition(nil) = true, want false")
	}
	if ShowDefinition(nil, "word", 0, 0, text.Style{}) {
		t.Fatal("ShowDefinition(nil, ...) = true, want false")
	}

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 200, Height: 120, Backend: "noop"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	if !CanShowDefinition(h.Surface) {
		t.Fatal("CanShowDefinition(h.Surface) = false, want true")
	}
	if !ShowDefinition(h.Surface, "incipit", 12, 34, text.Style{Family: "Charter", Size: 16, Weight: 400}) {
		t.Fatal("ShowDefinition returned false")
	}
	defs := h.Definitions()
	if len(defs) != 1 || defs[0].Text != "incipit" || defs[0].X != 12 || defs[0].Y != 34 {
		t.Fatalf("unexpected Definitions = %+v", defs)
	}
}
