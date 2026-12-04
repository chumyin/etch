package etch

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/testutil"
)

// TestAppSetters checks what the app says of itself: the name and version
// it is given, the ones the packaged app would give otherwise, and the
// activation policy it was left with.
func TestAppSetters(t *testing.T) {
	defer func(name, version string) { App.SetName(name); App.SetVersion(version) }(App.Name(), App.Version())
	defer func(p ActivationPolicy) { App.SetActivationPolicy(p) }(App.ActivationPolicy())

	if App.IsPackaged() {
		t.Fatal("the test binary is not packaged")
	}
	App.SetName("")
	if got := App.Name(); got == "" || got == "Probe" {
		t.Errorf("Name without one set = %q, want the executable's", got)
	}
	App.SetName("Probe")
	if got := App.Name(); got != "Probe" {
		t.Errorf("Name = %q, want %q", got, "Probe")
	}

	// A version the app was not given is the packaged app's, which the
	// test binary has none of.
	if got := App.Version(); got != "" {
		t.Errorf("Version without one set = %q, want %q", got, "")
	}
	App.SetVersion("4.2.0")
	if got := App.Version(); got != "4.2.0" {
		t.Errorf("Version = %q, want %q", got, "4.2.0")
	}

	if got := App.ActivationPolicy(); got != ActivationPolicyRegular {
		t.Errorf("the policy left alone is %q, want %q", got, ActivationPolicyRegular)
	}
	App.SetActivationPolicy(ActivationPolicyAccessory)
	if got := App.ActivationPolicy(); got != ActivationPolicyAccessory {
		t.Errorf("ActivationPolicy = %q, want %q", got, ActivationPolicyAccessory)
	}
}

// TestAppMenuSetWhileRunning checks that a menu set while the app runs is
// the app's and reaches the backend, as one set before Run does.
func TestAppMenuSetWhileRunning(t *testing.T) {
	defer App.SetMenu(App.Menu())
	m := NewMenu([]*MenuItem{{Label: "Probe", ID: "probe"}})
	App.SetMenu(m)
	if App.Menu() != m {
		t.Error("App.Menu is not the menu SetMenu was given")
	}
	got := onMainValue(fb.AppMenu)
	if got == nil || len(got.Items) != 1 || got.Items[0].Label != "Probe" {
		t.Errorf("the backend's menu = %+v, want the one item Probe", got)
	}
	App.SetMenu(nil)
	if App.Menu() != nil {
		t.Error("SetMenu(nil) kept the menu")
	}
	if got := onMainValue(fb.AppMenu); got != nil {
		t.Errorf("the backend kept the menu: %+v", got)
	}
}

// TestAppActive checks that focusing the app makes it the active one, as
// the system taking the activity away makes it not.
func TestAppActive(t *testing.T) {
	onMain(func() { fb.SetActive(false) })
	if App.IsActive() {
		t.Error("the app is active while the system says it is not")
	}
	App.Focus()
	if !onMainValue(func() bool { return fb.Active }) {
		t.Error("Focus did not ask the backend to activate")
	}
	if !App.IsActive() {
		t.Error("the app is not active after Focus")
	}
	onMain(func() { fb.SetActive(false) })
	if App.IsActive() {
		t.Error("the app stays active after the system took the activity away")
	}
}

// TestAppLifecycleEvents checks what the app hears of its own life: being
// activated and losing the activity, the URLs and files it is asked to
// open, and a shortage of memory. Listeners are told until turned off.
func TestAppLifecycleEvents(t *testing.T) {
	var activated []bool
	var became, resigned, warned int
	var urls, files []string
	offActivate := App.OnActivate(func(visible bool) { activated = append(activated, visible) })
	defer offActivate()
	offBecame := App.OnDidBecomeActive(func() { became++ })
	defer offBecame()
	offResigned := App.OnDidResignActive(func() { resigned++ })
	defer offResigned()
	offWarned := App.OnMemoryWarning(func() { warned++ })
	defer offWarned()
	offURL := App.OnOpenURL(func(u string) { urls = append(urls, u) })
	defer offURL()
	offFile := App.OnOpenFile(func(p string) { files = append(files, p) })
	defer offFile()

	onMain(func() { appHandler{}.Activated(true) })
	onMain(func() { appHandler{}.Activated(false) })
	if len(activated) != 2 || !activated[0] || activated[1] {
		t.Errorf("OnActivate heard %v, want [true false]", activated)
	}

	// The system making the app active, and taking the activity away,
	// tells the app of both, as a window's focus does not.
	onMain(func() { fb.SetActive(true) })
	onMain(func() { fb.SetActive(false) })
	if became != 1 || resigned != 1 {
		t.Errorf("the app became active %d times and resigned %d, want 1 and 1", became, resigned)
	}

	onMain(func() { appHandler{}.OpenURLs([]string{"etch://a", "etch://b"}) })
	if len(urls) != 2 || urls[0] != "etch://a" || urls[1] != "etch://b" {
		t.Errorf("OnOpenURL heard %q", urls)
	}
	onMain(func() { appHandler{}.OpenFiles([]string{"/tmp/a.md"}) })
	if len(files) != 1 || files[0] != "/tmp/a.md" {
		t.Errorf("OnOpenFile heard %q", files)
	}
	onMain(func() { appHandler{}.MemoryWarning() })
	if warned != 1 {
		t.Errorf("OnMemoryWarning ran %d times, want 1", warned)
	}

	offBecame()
	onMain(func() { fb.SetActive(true) })
	if became != 1 {
		t.Errorf("the turned off listener was told of the app becoming active again: %d times", became)
	}
}

// TestDockHideShow checks that hiding and showing the Dock icon are the
// app's activation policy changes they say they are.
func TestDockHideShow(t *testing.T) {
	defer func(p ActivationPolicy) { App.SetActivationPolicy(p) }(App.ActivationPolicy())
	App.Dock.Hide()
	if got := App.ActivationPolicy(); got != ActivationPolicyAccessory {
		t.Errorf("hiding the Dock icon left the policy %q", got)
	}
	App.Dock.Show()
	if got := App.ActivationPolicy(); got != ActivationPolicyRegular {
		t.Errorf("showing the Dock icon left the policy %q", got)
	}
}

func TestQuitCanBeCanceled(t *testing.T) {
	w, _ := testWindow(t, WindowOptions{})
	off := App.OnBeforeQuit(func(e *QuitEvent) { e.PreventDefault() })
	if onMainValue(fb.QuitRequested) {
		t.Fatal("quit was not canceled by OnBeforeQuit")
	}
	off()
	offClose := w.OnClose(func(e *CloseEvent) { e.PreventDefault() })
	if onMainValue(fb.QuitRequested) {
		t.Fatal("quit was not canceled by a window")
	}
	offClose()
	offWill := App.OnWillQuit(func(e *QuitEvent) { e.PreventDefault() })
	defer offWill()
	if onMainValue(fb.QuitRequested) {
		t.Fatal("quit was not canceled by OnWillQuit")
	}
	if !w.IsDestroyed() {
		t.Error("windows are closed before OnWillQuit")
	}
}

func TestQuitCanceledEvent(t *testing.T) {
	var canceled int
	off := App.OnQuitCanceled(func() { canceled++ })
	defer off()

	offBefore := App.OnBeforeQuit(func(e *QuitEvent) { e.PreventDefault() })
	if onMainValue(fb.QuitRequested) {
		t.Fatal("quit was not canceled by OnBeforeQuit")
	}
	offBefore()

	w, _ := testWindow(t, WindowOptions{})
	offClose := w.OnClose(func(e *CloseEvent) { e.PreventDefault() })
	if onMainValue(fb.QuitRequested) {
		t.Fatal("quit was not canceled by a window")
	}
	offClose()

	offWill := App.OnWillQuit(func(e *QuitEvent) { e.PreventDefault() })
	if onMainValue(fb.QuitRequested) {
		t.Fatal("quit was not canceled by OnWillQuit")
	}
	offWill()

	if canceled != 3 {
		t.Errorf("OnQuitCanceled ran %d times, want 3", canceled)
	}
}

// TestQuitWhileLoopRuns: once the quit sequence has run, a loop that goes
// on running does not keep the app: a later quit asks it to stop again,
// and the app finishes and exits after stopGrace.
func TestQuitWhileLoopRuns(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), "ETCH_TEST_STUCK_QUIT=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := string(out); !strings.Contains(got, "asked again: 2\n") || !strings.Contains(got, "quit\n") {
		t.Errorf("output:\n%s", got)
	}
}

// TestEndSession: when the OS ends the session, the quit listeners and the
// windows' OnClose run before OnQuit, synchronously and in a quit's
// order, and what they prevent is ignored; after a quit that ran them,
// they do not run again.
func TestEndSession(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string]string{
		"fresh": "before true\nclose\nwill true\nquit\nended\n",
		"quit":  "before false\nclose\nwill false\nquit\nended\n",
	} {
		cmd := exec.Command(exe, "-test.run=^$")
		cmd.Env = append(os.Environ(), "ETCH_TEST_END_SESSION="+mode)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", mode, err, out)
		}
		if string(out) != want {
			t.Errorf("%s: output:\n%s\nwant:\n%s", mode, out, want)
		}
	}
}

func endSession(mode string) {
	fb.IgnoresQuit = true
	stopGrace = 0
	App.OnWindowAllClosed(func() { fmt.Println("all closed") })
	App.OnBeforeQuit(func(e *QuitEvent) {
		fmt.Println("before", e.SessionEnding)
		if mode == "fresh" {
			e.PreventDefault()
		}
	})
	App.OnWillQuit(func(e *QuitEvent) {
		fmt.Println("will", e.SessionEnding)
		if mode == "fresh" {
			e.PreventDefault()
		}
	})
	App.OnQuit(func() { fmt.Println("quit") })
	App.WhenReady(func() {
		w := NewWindow(WindowOptions{})
		w.OnClose(func(e *CloseEvent) {
			fmt.Println("close")
			if mode == "fresh" {
				e.PreventDefault()
			}
		})
		if mode == "quit" {
			App.Quit() // its loop does not stop (IgnoresQuit)
		}
		postMain(func() {
			fb.EndSession()
			if !w.IsDestroyed() {
				fmt.Println("the window is open")
			}
			fmt.Println("ended")
			os.Exit(0)
		})
	})
	App.Run()
	fmt.Println("the loop stopped")
	os.Exit(1)
}

func stuckQuit() {
	fb.IgnoresQuit = true
	stopGrace = 100 * time.Millisecond
	App.OnWindowAllClosed(func() {})
	App.OnQuit(func() { fmt.Println("quit") })
	App.WhenReady(func() {
		App.Quit()
		App.Quit()
		postMain(func() { fmt.Println("asked again:", fb.Quits) })
	})
	App.Run()
	fmt.Println("the loop stopped")
	os.Exit(1)
}

func TestDockMenuAndRelaunch(t *testing.T) {
	m := NewMenu([]*MenuItem{{Label: "New Window", ID: "new"}})
	App.Dock.SetMenu(m)
	if App.Dock.Menu() != m {
		t.Error("Dock.Menu")
	}
	dm := onMainValue(func() any { return fb.DockMenu })
	if dm == nil || len(fb.DockMenu.Items) != 1 || fb.DockMenu.Items[0].Label != "New Window" {
		t.Errorf("dock menu = %+v", dm)
	}
	App.Dock.SetMenu(nil)
	if onMainValue(func() bool { return fb.DockMenu != nil }) {
		t.Error("SetMenu(nil) kept the menu")
	}

	// A relaunch whose quit is canceled clears pending state while passing
	// foreground activation through before windows close.
	canceled := make(chan struct{}, 1)
	allowed := onMainValue(func() int { return fb.ForegroundAllowed })
	off := App.OnBeforeQuit(func(e *QuitEvent) {
		if fb.ForegroundAllowed != allowed+1 {
			t.Errorf("the foreground was passed on %d times before the quit", fb.ForegroundAllowed-allowed)
		}
		e.PreventDefault()
		canceled <- struct{}{}
	})
	defer off()
	App.Relaunch("--after-restart")
	testutil.For(t, "Relaunch quit sequence", canceled)
	if onMainValue(func() bool { return App.relaunch || App.relaunchArgs != nil }) {
		t.Error("a canceled relaunch is still pending, or its arguments")
	}
}
