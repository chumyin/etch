package windows

import (
	"reflect"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

func TestJumpListSetTasks(t *testing.T) {
	list := func() (driver.JumpList, int) {
		return host.OnMainValue(func() driver.JumpList { return fb.JumpList }),
			host.OnMainValue(func() int { return fb.JumpListCommits })
	}
	_, commits := list()
	tasks := []JumpListTask{
		{Title: "New note", Description: "Write a note", Args: []string{"myapp://new", "two words"}},
		{Title: "Open", Path: `C:\Windows\notepad.exe`, WorkingDir: `C:\`, IconPath: "/icon.ico", IconIndex: 3},
	}
	if err := JumpList.SetTasks(tasks); err != nil {
		t.Fatal(err)
	}
	tasks[0].Args[0] = "changed" // the jump list keeps its own
	got, n := list()
	want := []driver.JumpListTask{
		{Title: "New note", Description: "Write a note", Args: []string{"myapp://new", "two words"}},
		{Title: "Open", Path: `C:\Windows\notepad.exe`, WorkingDir: `C:\`, IconPath: "/icon.ico", IconIndex: 3},
	}
	if n != commits+1 || !reflect.DeepEqual(got.Tasks, want) {
		t.Fatalf("JumpList = %+v after %d commits, want %+v", got, n-commits, want)
	}
	if kept := JumpList.Tasks(); len(kept) != 2 || kept[0].Args[0] != "myapp://new" {
		t.Errorf("Tasks = %+v", kept)
	}
	// No tasks removes them.
	if err := JumpList.SetTasks(nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := list(); len(got.Tasks) != 0 {
		t.Errorf("JumpList after SetTasks(nil) = %+v, want no tasks", got)
	}
	// A task without a title sets nothing.
	if err := JumpList.SetTasks([]JumpListTask{{Title: "A"}, {Args: []string{"--x"}}}); err == nil {
		t.Error("SetTasks with an untitled task succeeded")
	}
	if got, n := list(); len(got.Tasks) != 0 || n != commits+2 {
		t.Errorf("JumpList after an untitled task = %+v, %d commits", got, n-commits)
	}
}

func TestJumpListSupported(t *testing.T) {
	t.Cleanup(func() {
		host.OnMain(func() { fb.UnsupportedCaps = 0 })
	})
	if !JumpList.Supported() {
		t.Fatal("JumpList.Supported() = false with CapAll, want true")
	}
	host.OnMain(func() { fb.UnsupportedCaps = driver.CapJumpList })
	if JumpList.Supported() {
		t.Fatal("JumpList.Supported() = true with CapJumpList masked, want false")
	}
}

func TestBackdrop(t *testing.T) {
	if VibrancyMica != "mica" || VibrancyAcrylic != "acrylic" || VibrancyTabbed != "tabbed" || VibrancyNone != "" {
		t.Fatalf("unexpected backdrop constants: mica=%q acrylic=%q tabbed=%q none=%q",
			VibrancyMica, VibrancyAcrylic, VibrancyTabbed, VibrancyNone)
	}

	w, _ := testWindow(t, etch.WindowOptions{Transparent: true, Vibrancy: VibrancyMica})
	w.SetVibrancy(VibrancyAcrylic)
	w.SetVibrancy(VibrancyTabbed)
	w.SetVibrancy(VibrancyNone)
}
