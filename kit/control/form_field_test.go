package control_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestFormFieldFocusForwardDescribedByErrorAndLiveAlert(t *testing.T) {
	t.Parallel()
	email := ui.NewState("")
	errMsg := ui.NewState("")

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).PadAll(12).Body(func() {
			control.FormField(c.KeyStr("ff"), func(c *ui.Ctx, p control.FormFieldParts) {
				p.Label.TestID("ff-label").Size(ui.Hug, ui.Px(20)).Body(func() {
					ui.Text(c, "Email address", text.Style{Size: 13})
				})
				p.BindControl(edit.TextInput(c.KeyStr("email"), email, edit.TextInputOpts{
					Label:  "Email address",
					TestID: "ff-input",
				})).Size(ui.Px(220), ui.Px(28))
				if p.Description.Key() != 0 {
					p.Description.TestID("ff-desc").Body(func() {
						ui.Text(c, "We never share your email.", text.Style{Size: 11})
					})
				}
				if p.Error.Key() != 0 {
					p.Error.TestID("ff-err").Body(func() {
						ui.Text(c, errMsg.Get(c), text.Style{Size: 11})
					})
				}
			}, control.FormFieldOpts{
				Label:       "Email address",
				Description: "We never share your email.",
				Error:       errMsg.Get(c),
				TestID:      "ff-root",
			})
		})
	}, uitest.TestViewOptions{Width: 320, Height: 180, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Clicking label forwards keyboard focus to the bound input!
	lbl := tv.MustFindByTestID(t, "ff-label")
	inp := tv.MustFindByTestID(t, "ff-input")
	desc := tv.MustFindByTestID(t, "ff-desc")
	tv.Click(lbl)
	tv.StepFrame(16 * time.Millisecond)
	if fk, _ := tv.View.FocusedKey(); fk != inp.Key {
		t.Fatalf("clicking FormField label focused %v, want input %v", fk, inp.Key)
	}

	tree := tv.AccessTree()
	var inpAX *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].ID == inp.ID {
			inpAX = &tree.Nodes[i]
			break
		}
	}
	if inpAX == nil || len(inpAX.DescribedBy) != 1 || inpAX.DescribedBy[0] != desc.ID {
		t.Fatalf("expected Input DescribedBy=[%d], got %+v", desc.ID, inpAX)
	}
	if inpAX.States&input.AccessInvalid != 0 {
		t.Fatal("did not expect AccessInvalid before error")
	}

	// Setting error sets AccessInvalid, ErrorMessage, and announces alert cleanly.
	tv.ClearAnnouncements()
	errMsg.Set("Invalid email")
	tv.StepFrame(16 * time.Millisecond)

	errNode := tv.MustFindByTestID(t, "ff-err")
	tree = tv.AccessTree()
	inpAX = nil
	for i := range tree.Nodes {
		if tree.Nodes[i].ID == inp.ID {
			inpAX = &tree.Nodes[i]
			break
		}
	}
	if inpAX == nil || inpAX.States&input.AccessInvalid == 0 || len(inpAX.ErrorMessage) != 1 || inpAX.ErrorMessage[0] != errNode.ID {
		t.Fatalf("expected AccessInvalid + ErrorMessage=[%d], got %+v", errNode.ID, inpAX)
	}
	alerts := tv.Alerts()
	if len(alerts) != 1 || alerts[0] != "Invalid email" {
		t.Fatalf("expected live alert [Invalid email], got %v", alerts)
	}
}
