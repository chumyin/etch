package windows

import (
	"bytes"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

func TestThumbBar(t *testing.T) {
	w, fw := testWindow(t, etch.WindowOptions{})
	icon, other, third := []byte("png"), []byte("png2"), []byte("png3")
	clicks := make(chan int, 8)
	button := func(id int, wantIcon []byte) ThumbButton {
		return ThumbButton{Icon: icon, Click: func(b *ThumbButton, win *etch.Window) {
			if win != w {
				t.Error("Click ran with another window")
			}
			if b == nil || !bytes.Equal(b.Icon, wantIcon) {
				t.Errorf("Click ran with unexpected button %+v", b)
				return
			}
			clicks <- id
		}}
	}

	// A first call missing an icon fails and leaves the toolbar undefined.
	if err := SetThumbBar(w, []ThumbButton{{ToolTip: "Missing"}}); err == nil {
		t.Fatal("SetThumbBar accepted a button without an icon")
	}

	if err := SetThumbBar(w, []ThumbButton{button(0, icon), {Icon: other, ToolTip: "Stop", Disabled: true, Click: button(1, other).Click}}); err != nil {
		t.Fatalf("SetThumbBar: %v", err)
	}
	if got := host.OnMainValue(func() []driver.ThumbButton { return fw.ThumbBar }); len(got) != 2 ||
		!bytes.Equal(got[0].Icon, icon) || !bytes.Equal(got[1].Icon, other) || got[1].ToolTip != "Stop" || !got[1].Disabled {
		t.Errorf("fake toolbar = %+v", got)
	}

	// A click runs the Click of the button at the position the shell
	// reports.
	host.OnMain(func() { fw.H.(driver.ThumbBarHandler).ThumbButtonClicked(1) })
	if i := <-clicks; i != 1 {
		t.Errorf("Click reported button %d", i)
	}
	host.OnMain(func() { fw.H.(driver.ThumbBarHandler).ThumbButtonClicked(0) })
	if i := <-clicks; i != 0 {
		t.Errorf("Click reported button %d", i)
	}

	// Later calls fill a nil icon with the saved PNG; a new icon is cloned.
	changed := append([]byte(nil), third...)
	if err := SetThumbBar(w, []ThumbButton{
		{ToolTip: "KeepNil"},
		{Icon: changed, ToolTip: "Go", Click: button(1, third).Click},
	}); err != nil {
		t.Fatalf("SetThumbBar again: %v", err)
	}
	changed[0] = 'X'
	if got := host.OnMainValue(func() []driver.ThumbButton { return fw.ThumbBar }); !bytes.Equal(got[0].Icon, icon) ||
		!bytes.Equal(got[1].Icon, third) || got[1].ToolTip != "Go" || got[1].Disabled {
		t.Errorf("updated toolbar = %+v", got)
	}
	if saved := host.OnMainValue(func() []driver.ThumbButton { return host.WindowThumbButtons(w) }); !bytes.Equal(saved[0].Icon, icon) || !bytes.Equal(saved[1].Icon, third) {
		t.Errorf("core saved icons = %q, %q", saved[0].Icon, saved[1].Icon)
	}

	// With no Click set or an out-of-range id, no click should run.
	host.OnMain(func() { fw.H.(driver.ThumbBarHandler).ThumbButtonClicked(0) })
	select {
	case i := <-clicks:
		t.Errorf("Click ran for button %d", i)
	default:
	}
	host.OnMain(func() { fw.H.(driver.ThumbBarHandler).ThumbButtonClicked(1) })
	if i := <-clicks; i != 1 {
		t.Errorf("Click reported button %d", i)
	}
	for _, bad := range []int{-1, 2} {
		host.OnMain(func() { fw.H.(driver.ThumbBarHandler).ThumbButtonClicked(bad) })
		select {
		case i := <-clicks:
			t.Errorf("Click ran for out-of-range id %d -> %d", bad, i)
		default:
		}
	}
}

// The button count is checked by the core, so these errors do not need a
// real backend.
func TestThumbBarCount(t *testing.T) {
	w, _ := testWindow(t, etch.WindowOptions{})
	if err := SetThumbBar(w, nil); err == nil {
		t.Error("SetThumbBar(nil) succeeded")
	}
	many := make([]ThumbButton, 8)
	for i := range many {
		many[i].Icon = []byte("png")
	}
	if err := SetThumbBar(w, many); err == nil {
		t.Error("SetThumbBar accepted 8 buttons")
	}
	buttons := []ThumbButton{{Icon: []byte("png")}, {Icon: []byte("png2")}}
	if err := SetThumbBar(w, buttons); err != nil {
		t.Fatalf("SetThumbBar: %v", err)
	}
	if err := SetThumbBar(w, buttons[:1]); err == nil {
		t.Error("SetThumbBar changed the number of buttons")
	}
	w.Destroy()
	if err := SetThumbBar(w, buttons); err != etch.ErrWindowClosed {
		t.Errorf("SetThumbBar on destroyed window = %v, want ErrWindowClosed", err)
	}
	if err := SetThumbBar(nil, buttons); err != etch.ErrWindowClosed {
		t.Errorf("SetThumbBar on nil window = %v, want ErrWindowClosed", err)
	}
}
