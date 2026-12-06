package ui_test

import (
	"testing"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestHandleNonDestructiveChains(t *testing.T) {
	t.Parallel()
	var clicks []string
	var keys []string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			c.KeyStr("desc")
			desc := ui.Text(c, "Helpful hint", ui.TextStyle{})
			c.KeyStr("err")
			errNode := ui.Text(c, "Required field", ui.TextStyle{})
			c.KeyStr("btn")
			ui.Box(c).Size(ui.Px(120), ui.Px(36)).
				Focusable().
				Access(ui.Access{Role: input.RoleButton, Label: "Submit"}).
				OnClick(func(*ui.InputEvent) { clicks = append(clicks, "widget") }).
				OnKeyDown(func(ev *ui.InputEvent) {
					if ev.Key == input.KeyEnter {
						keys = append(keys, "widget")
					}
				}).
				TestID("submit").
				AddDescribedBy(desc.Key()).
				AddErrorMessage(errNode.Key()).
				SetInvalid(true).
				AddOnClick(func(*ui.InputEvent) { clicks = append(clicks, "user") }).
				AddOnKeyDown(func(ev *ui.InputEvent) {
					if ev.Key == input.KeyEnter {
						keys = append(keys, "user")
					}
				})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	btn := tv.MustFindByTestID(t, "submit")
	if btn.Role != input.RoleButton || btn.Label != "Submit" || btn.States&input.AccessInvalid == 0 {
		t.Fatalf("expected non-destructive RoleButton + Label + AccessInvalid, got role=%v label=%q states=%v", btn.Role, btn.Label, btn.States)
	}
	tree := tv.AccessTree()
	var an input.AccessNode
	ok := false
	for i := range tree.Nodes {
		if tree.Nodes[i].ID == btn.ID {
			an = tree.Nodes[i]
			ok = true
			break
		}
	}
	if !ok {
		t.Fatalf("missing access node for btn %d", btn.ID)
	}
	if len(an.DescribedBy) != 1 || len(an.ErrorMessage) != 1 {
		t.Fatalf("expected DescribedBy(1) & ErrorMessage(1), got desc=%v err=%v", an.DescribedBy, an.ErrorMessage)
	}

	tv.Click(btn)
	if len(clicks) != 2 || clicks[0] != "widget" || clicks[1] != "user" {
		t.Fatalf("AddOnClick chain mismatch: %v", clicks)
	}
	tv.FocusTestID(t, "submit")
	tv.PressKey(input.KeyEnter)
	if len(keys) != 2 || keys[0] != "widget" || keys[1] != "user" {
		t.Fatalf("AddOnKeyDown chain mismatch: %v", keys)
	}
}
