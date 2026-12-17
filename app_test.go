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
// it is given and the ones the packaged app would give otherwise.
func TestAppSetters(t *testing.T) {
	defer func(name, version string) { App.SetName(name); App.SetVersion(version) }(App.Name(), App.Version())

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
	App.OnQuitCanceled(func() { fmt.Println("canceled") })
	App.OnBeforeQuit(func(e *QuitEvent) {
		fmt.Println("before", e.SessionEnding)
		if mode == "preempt" && !e.SessionEnding {
			// Simulate OS logout/shutdown arriving while an interactive unsaved-changes dialog is open.
			fb.EndSession()
			e.PreventDefault()
			return
		}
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
		w, err := NewWindow(WindowOptions{})
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		w.OnClose(func(e *CloseEvent) {
			fmt.Println("close")
			if mode == "fresh" {
				e.PreventDefault()
			}
		})
		if mode == "quit" {
			App.Quit() // its loop does not stop (IgnoresQuit)
		}
		if mode == "preempt" {
			PostOnMain(func() {
				_ = App.prepareQuitWith(false)
				if !w.IsDestroyed() {
					fmt.Println("the window is open")
				}
				fmt.Println("ended")
				os.Exit(0)
			})
			return
		}
		PostOnMain(func() {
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
		PostOnMain(func() { fmt.Println("asked again:", fb.Quits) })
	})
	App.Run()
	fmt.Println("the loop stopped")
	os.Exit(1)
}

func TestRelaunchCanceledClearsPending(t *testing.T) {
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

func TestQuitEventReloadingFlag(t *testing.T) {
	got := make(chan bool, 4)
	off := App.OnBeforeQuit(func(e *QuitEvent) {
		got <- e.Reloading
		e.PreventDefault()
	})
	defer off()

	App.Quit()
	if reloading := <-got; reloading {
		t.Fatalf("App.Quit Reloading = true, want false")
	}
	App.quitForReload()
	if reloading := <-got; !reloading {
		t.Fatalf("App.quitForReload Reloading = false, want true")
	}
}

func TestPrepareQuitWithReentrantGuardAndCancelReset(t *testing.T) {
	calls := 0
	var reentered bool
	off := App.OnBeforeQuit(func(e *QuitEvent) {
		calls++
		// Reentrant prepareQuitWith during OnBeforeQuit must be ignored.
		reentered = App.prepareQuitWith(true)
		e.PreventDefault()
	})
	defer off()

	if onMainValue(func() bool { return App.prepareQuitWith(false) }) {
		t.Fatal("expected prepareQuitWith to return false when prevented")
	}
	if calls != 1 || reentered {
		t.Fatalf("expected 1 OnBeforeQuit call and reentered=false, got calls=%d reentered=%v", calls, reentered)
	}
	// After PreventDefault(), a.quitting must be reset so a later quit fires again cleanly.
	if onMainValue(func() bool { return App.prepareQuitWith(true) }) {
		t.Fatal("expected second prepareQuitWith to return false when prevented")
	}
	if calls != 2 {
		t.Fatalf("expected second prepareQuitWith after cancel to fire OnBeforeQuit (calls=%d)", calls)
	}
}

func TestEndSessionOverridesInFlightInteractiveQuit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), "ETCH_TEST_END_SESSION=preempt")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("subprocess failed: %v\n%s", err, out)
	}
	want := "before false\nbefore true\nclose\nwill true\nquit\nended\n"
	if string(out) != want {
		t.Fatalf("output:\n%s\nwant:\n%s", string(out), want)
	}
}
