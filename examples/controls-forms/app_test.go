package main

import (
	"testing"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestControlsFormsValidationAndSubmit(t *testing.T) {
	m := NewModel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1040,
		Height:  780,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.Settle(8)
	tv.AssertNoDevWarnings(t)

	// Confirm non-blank framebuffer.
	w, h, pix := tv.Readback()
	if w != 1040 || h != 780 || len(pix) != 1040*780*4 {
		t.Fatalf("unexpected Readback %dx%d len=%d", w, h, len(pix))
	}
	nonZero := false
	for i := 0; i < len(pix); i += 4 {
		if pix[i] != 0 || pix[i+1] != 0 || pix[i+2] != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("rendered blank black framebuffer")
	}

	// Submitting empty form produces validation errors.
	tv.ClickTestID(t, "btn-submit")
	tv.Settle(4)
	if m.Submitted.Peek() {
		t.Fatal("expected submit to fail with empty required fields")
	}
	if m.UsernameError.Peek() == "" || m.PasswordError.Peek() == "" || m.TermsError.Peek() == "" {
		t.Fatalf("expected all 3 required errors, got user=%q pw=%q terms=%q",
			m.UsernameError.Peek(), m.PasswordError.Peek(), m.TermsError.Peek())
	}

	// Fill valid username & password, accept terms, and toggle controls.
	tv.TypeInto(t, "input-username", "caely")
	tv.TypeInto(t, "input-password", "secret123")
	tv.ClickTestID(t, "checkbox-terms")
	tv.ClickTestID(t, "switch-alerts")
	tv.ClickTestID(t, "btn-toggle-pin")
	tv.ClickTestID(t, "disclosure-advanced")
	tv.Settle(6)

	if m.Terms.Peek() != control.CheckChecked {
		t.Fatalf("expected terms checked, got %v", m.Terms.Peek())
	}
	if m.EmailAlerts.Peek() {
		t.Fatal("expected EmailAlerts toggled off")
	}
	if !m.Pinned.Peek() {
		t.Fatal("expected Pinned toggled on")
	}
	if !m.AdvancedOpen.Peek() {
		t.Fatal("expected Advanced disclosure open")
	}

	// Submit via keyboard shortcut (ModPrimary+Enter) while focused on a text field.
	tv.FocusTestID(t, "input-username")
	tv.PressKey(input.KeyEnter, input.ModPrimary)
	tv.Settle(4)
	if !m.Submitted.Peek() || m.SubmitCount.Peek() != 1 {
		t.Fatalf("expected submitted=true count=1, got %v %d (user=%q pw=%q uErr=%q pErr=%q tErr=%q status=%q)",
			m.Submitted.Peek(), m.SubmitCount.Peek(), m.Username.Peek(), m.Password.Peek(),
			m.UsernameError.Peek(), m.PasswordError.Peek(), m.TermsError.Peek(), m.StatusText.Peek())
	}

	// Select a role via dropdown.
	tv.ClickTestID(t, "select-role")
	tv.Settle(4)
	roleOpt := tv.MustFindByText(t, "Maintainer")
	tv.Click(roleOpt)
	tv.Settle(4)
	if m.Role.Peek() != "Maintainer" {
		t.Fatalf("expected Role Maintainer, got %q", m.Role.Peek())
	}

	// Reset via keyboard shortcut (ModPrimary+R).
	tv.PressKey(input.KeyR, input.ModPrimary)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(4)
	if m.Username.Peek() != "" || m.Submitted.Peek() {
		t.Fatalf("expected form reset, got username=%q submitted=%v", m.Username.Peek(), m.Submitted.Peek())
	}
}

func TestControlsFormsTabFocusNavigation(t *testing.T) {
	m := NewModel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1040,
		Height:  780,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Settle(4)

	tv.FocusTestID(t, "input-username")
	tv.Tab(false)
	tv.Settle(2)
	focused, ok := tv.FocusedNode()
	if !ok {
		t.Fatal("expected a focused node after Tab")
	}
	if focused.TestID != "input-password" {
		t.Fatalf("expected Tab to move focus to input-password, got %q", focused.TestID)
	}
}

func TestControlsFormsNilModelPersistsState(t *testing.T) {
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, nil)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1040,
		Height:  780,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Settle(4)

	tv.ClickTestID(t, "btn-toggle-pin")
	tv.Settle(4)
	if _, ok := tv.FindByText("Pinned"); !ok {
		t.Fatal("expected Pinned state to persist across rebuilds when model is nil")
	}
}
