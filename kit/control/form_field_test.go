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

	var inpRef *ui.Ref

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).PadAll(12).Body(func() {
			control.FormField(c, func(c *ui.Ctx, p control.FormFieldParts) {
				p.Label().TestID("ff-label").Size(ui.Hug, ui.Px(20)).Body(func() {
					ui.Text(c, "Email address", text.Style{Size: 13})
				})
				inpRef = ui.UseRef(c)
				p.BindControl(edit.TextInput(c, email, edit.TextInputOpts{
					Label:  "Email address",
					TestID: "ff-input",
				})).Ref(inpRef).Size(ui.Px(220), ui.Px(28))
				if p.HasDescription {
					p.Description().TestID("ff-desc").Body(func() {
						ui.Text(c, "We never share your email.", text.Style{Size: 11})
					})
				}
				if p.HasError {
					p.Error().TestID("ff-err").Body(func() {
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

	// Verify caller-defined vertical layout order: Label -> Control -> Description.
	lbl := tv.MustFindByTestID(t, "ff-label")
	inp := tv.MustFindByTestID(t, "ff-input")
	desc := tv.MustFindByTestID(t, "ff-desc")
	if !(lbl.Bounds.Y < inp.Bounds.Y && inp.Bounds.Y < desc.Bounds.Y) {
		t.Fatalf("expected vertical order Label(%.1f) < Input(%.1f) < Description(%.1f)",
			lbl.Bounds.Y, inp.Bounds.Y, desc.Bounds.Y)
	}
	tv.Click(lbl)
	tv.StepFrame(16 * time.Millisecond)
	if !inpRef.IsFocused() {
		t.Fatalf("clicking FormField label did not focus bound input")
	}

	tree := tv.AccessTree()
	var inpAX *uitest.AccessNode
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
	if !(desc.Bounds.Y < errNode.Bounds.Y) {
		t.Fatalf("expected Description(%.1f) < Error(%.1f)", desc.Bounds.Y, errNode.Bounds.Y)
	}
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
