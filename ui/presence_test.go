package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/rt/motion"
)

func TestPresenceRebuildsOnParentClosureUpdate(t *testing.T) {
	show := NewState(true)
	label := NewState("first")
	seen := ""
	exitingBuilds := 0

	spec := motion.TransitionSpec{Duration: 80 * time.Millisecond}
	tv, err := NewTestView(func(c *Ctx) {
		cur := label.Get(c)
		isShown := show.Get(c)
		Box(c).Size(Px(160), Px(80)).Body(func() {
			PresenceWhen(c, isShown, true, spec, func(c *Ctx, st PresenceState) {
				if st.Exiting {
					exitingBuilds++
				} else {
					seen = cur
				}
				Box(c.KeyStr("panel")).Size(Px(100), Px(40)).Opacity(st.Progress)
			})
		})
	}, TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.Settle(30)
	if seen != "first" {
		t.Fatalf("initial seen = %q, want first", seen)
	}

	// Updating parent state while Presence is already PresencePresent must propagate into body.
	label.Set("second")
	tv.StepFrame(16 * time.Millisecond)
	if seen != "second" {
		t.Fatalf("after parent update seen = %q, want second", seen)
	}

	// While exiting, unrelated parent updates must not spuriously rebuild the exiting subtree.
	show.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if exitingBuilds != 1 {
		t.Fatalf("exitingBuilds after transition = %d, want 1", exitingBuilds)
	}
	label.Set("third")
	tv.StepFrame(16 * time.Millisecond)
	if exitingBuilds != 1 {
		t.Fatalf("unrelated parent update rebuilt exiting subtree: exitingBuilds=%d, want 1", exitingBuilds)
	}
}
