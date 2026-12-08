package ui_test

import (
	"bytes"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"testing"
	"time"
)


func TestTextModeSwitchingDetachesSources(t *testing.T) {
	t.Parallel()
	st := ui.NewState("from state")
	mode := ui.NewState(0)

		m := mode.Get(c)
		ui.Key(c, "leaf", func() {
			if m == 0 {
				ui.TextState(c, st, text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC))
			} else {
				ui.Text(c, "literal text", text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC))
			}
		})
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	_, _, b0 := tv.Readback()

	mode.Set(1)
	tv.StepFrame(8 * time.Millisecond)
	_, _, b1 := tv.Readback()
	if bytes.Equal(b0, b1) {
		t.Fatal("expected switching TextState -> Text literal to change pixels")
	}

	// Mutating detached state must not panic or overwrite literal leaf.
	st.Set("mutated detached")
	tv.StepFrame(8 * time.Millisecond)
	_, _, b1After := tv.Readback()
	if !bytes.Equal(b1, b1After) {
		t.Fatal("detached State modified literal Text leaf")
	}
}
