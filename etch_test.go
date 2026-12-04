package etch

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/transfer"
)

var fb *mock.Backend

// TestMain runs the application on the main goroutine with the fake backend,
// like a real program, and runs the test suite on a worker goroutine.
func TestMain(m *testing.M) {
	if os.Getenv("ETCH_TEST_INSTANCE_CHILD") == "1" {
		// Child process used by cross-process launch tests.
		fmt.Println("child started")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	fb = mock.New()
	backendOnce.Do(func() { theBackend = fb })
	if os.Getenv("ETCH_TEST_STUCK_QUIT") == "1" {
		stuckQuit()
	}
	if dir := os.Getenv("ETCH_TEST_CLEAR_WINDOW_STATES"); dir != "" {
		clearWindowStatesOnQuit(dir)
	}
	if mode := os.Getenv("ETCH_TEST_END_SESSION"); mode != "" {
		endSession(mode)
	}
	// A quit that a test lets through must not end the tests.
	stopGrace = 0
	if os.Getenv("ETCH_TEST_BEFORE_RUN") == "1" {
		beforeRun()
	}
	App.SetName("EtchTest")
	// Keep running when tests close their windows.
	App.OnWindowAllClosed(func() {})
	App.WhenReady(func() {
		go func() { os.Exit(m.Run()) }()
	})
	if err := App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// testWindow creates a window and returns it with its fake native window.
func testWindow(t *testing.T, opts WindowOptions) (*Window, *mock.Window) {
	t.Helper()
	w := NewWindow(opts)
	t.Cleanup(w.Destroy)
	wins := fb.Windows()
	return w, wins[len(wins)-1]
}

// needsAppCalls lists the calls that require a running application loop.
var needsAppCalls = []struct {
	name string
	call func()
}{
	{"App.Focus", func() { App.Focus() }},
	{"App.Hide", func() { App.Hide() }},
	{"App.Show", func() { App.Show() }},
	{"App.IsHidden", func() { App.IsHidden() }},
	{"App.SetBadgeCount", func() { App.SetBadgeCount(1) }},
	{"App.ShowAboutPanel", func() { App.ShowAboutPanel(AboutPanelOptions{}) }},
	{"App.Dock.SetBadge", func() { App.Dock.SetBadge("1") }},
	{"App.Dock.Badge", func() { App.Dock.Badge() }},
	{"App.Dock.Bounce", func() { App.Dock.Bounce(false) }},
	{"App.Dock.CancelBounce", func() { App.Dock.CancelBounce(1) }},
	{"App.Dock.SetIcon", func() { App.Dock.SetIcon(nil) }},
	{"Clipboard.ReadText", func() { Clipboard.ReadText() }},
	{"Clipboard.WriteText", func() { Clipboard.WriteText("x") }},
	{"Clipboard.ReadHTML", func() { Clipboard.ReadHTML() }},
	{"Clipboard.WriteHTML", func() { Clipboard.WriteHTML("x") }},
	{"Clipboard.ReadImage", func() { Clipboard.ReadImage() }},
	{"Clipboard.WriteImage", func() { Clipboard.WriteImage(nil) }},
	{"Clipboard.Clear", func() { Clipboard.Clear() }},
	{"Clipboard.AvailableFormats", func() { Clipboard.AvailableFormats() }},
	{"Clipboard.Write", func() { Clipboard.Write(transfer.Data{}) }},
	{"Clipboard.Read", func() { Clipboard.Read() }},
	{"Clipboard.Formats", func() { Clipboard.Formats() }},
	{"Clipboard.ReadFormat", func() { Clipboard.ReadFormat(transfer.Text) }},
	{"Clipboard.ReadFiles", func() { Clipboard.ReadFiles() }},
	{"Clipboard.WriteFiles", func() { Clipboard.WriteFiles() }},
	{"Clipboard.Flush", func() { Clipboard.Flush() }},
	{"Screen.Displays", func() { Screen.Displays() }},
	{"Screen.PrimaryDisplay", func() { Screen.PrimaryDisplay() }},
	{"Screen.CursorScreenPoint", func() { Screen.CursorScreenPoint() }},
	{"Screen.DisplayNearestPoint", func() { Screen.DisplayNearestPoint(Point{}) }},
	{"Screen.DisplayMatching", func() { Screen.DisplayMatching(Rectangle{}) }},
	{"Theme.IsDark", func() { Theme.IsDark() }},
	{"Theme.Preferences", func() { Theme.Preferences() }},
	{"Dialog.Open", func() { Dialog.Open(OpenDialogOptions{}) }},
	{"Dialog.Save", func() { Dialog.Save(SaveDialogOptions{}) }},
	{"Dialog.Message", func() { Dialog.Message(MessageOptions{}) }},
	{"Dialog.Error", func() { Dialog.Error("title", "content") }},
	{"Menu.Popup", func() { NewMenu(nil).Popup(nil) }},
	{"Menu.PopupAt", func() { NewMenu(nil).PopupAt(nil, 0, 0) }},
}

// beforeRun runs in a helper process for TestBeforeRun before App.Run initializes
// the backend, testing both deferred configuration setters and pre-Run guards.
func beforeRun() {
	Theme.SetSource(ThemeDark)
	_ = Theme.SetGTKCSS("headerbar {}")
	App.Dock.SetMenu(NewMenu([]*MenuItem{{Label: "New Window"}}))
	App.Locale()
	for _, c := range needsAppCalls {
		func() {
			defer func() { fmt.Printf("%s: %v\n", c.name, recover()) }()
			c.call()
		}()
	}
	App.WhenReady(func() {
		fmt.Println("dark:", Theme.IsDark())
		fmt.Println("gtk css:", fb.StyleSheet == "headerbar {}")
		fmt.Println("dock menu:", fb.DockMenu != nil && fb.DockMenu.Items[0].Label == "New Window")
		App.Quit()
	})
	if err := App.Run(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	os.Exit(0)
}

// TestBeforeRun checks that settings made before Run apply once the backend is
// initialized, while calls requiring a running loop panic with consistent errors.
func TestBeforeRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "ETCH_TEST_BEFORE_RUN=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	text := string(out)
	wants := []string{"dark: true\n", "gtk css: true\n", "dock menu: true\n"}
	for _, c := range needsAppCalls {
		wants = append(wants, c.name+": etch: "+c.name+" called before ")
	}
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in the output:\n%s", want, text)
		}
	}
}

func TestPaths(t *testing.T) {
	dir, err := App.Path(PathUserData)
	if err != nil || !strings.HasSuffix(dir, "EtchTest") {
		t.Fatalf("userData = %q, %v", dir, err)
	}
	defer os.Remove(dir)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Error("userData was not created")
	}
	App.SetPath(PathDownloads, "/tmp/dl")
	if p, _ := App.Path(PathDownloads); p != "/tmp/dl" {
		t.Errorf("override = %q", p)
	}
	if _, err := App.Path("nope"); err == nil {
		t.Error("unknown path should fail")
	}
	wd, _ := os.Getwd()
	exe, _ := os.Executable()
	if p, err := App.Path(PathResources); err != nil || p != resourcesDir(exe, wd) {
		t.Errorf("resources = %q, %v", p, err)
	}
	for _, c := range []struct{ exe, want string }{
		{"/Applications/My App.app/Contents/MacOS/My App", "/Applications/My App.app/Contents/Resources"},
		{"/opt/my-app/my-app", "/opt/my-app"},
		{`/tmp/go-build123/b001/exe/app`, "/work/resources"},
		{`/tmp/go-build123/b001/app.test`, "/work/resources"},
	} {
		exe, want := filepath.FromSlash(c.exe), filepath.FromSlash(c.want)
		if got := resourcesDir(exe, filepath.FromSlash("/work")); got != want {
			t.Errorf("resourcesDir(%q) = %q, want %q", exe, got, want)
		}
	}
}

func TestPackageInfo(t *testing.T) {
	defer func(n, v, id string) { packageName, packageVersion, packageIdentifier = n, v, id }(packageName, packageVersion, packageIdentifier)
	if _, ok := packageInfo(); ok {
		t.Fatal("the test binary is not packaged")
	}
	packageName, packageVersion, packageIdentifier = "My App", "1.2.3", "com.example.app"
	if info, ok := packageInfo(); !ok || info.Name != "My App" || info.Version != "1.2.3" || info.Identifier != "com.example.app" || !App.IsPackaged() {
		t.Errorf("linked package info = %+v %v", info, ok)
	}
}

func TestFileArgs(t *testing.T) {
	defer func(s string) { packageFileExtensions = s }(packageFileExtensions)
	packageFileExtensions = "md,txt"
	dir := t.TempDir()
	for _, f := range []string{"a.md", "b.TXT", "c.png"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(dir, "b.TXT"))}).String()
	if runtime.GOOS == "windows" {
		fileURL = "file:///" + filepath.ToSlash(filepath.Join(dir, "b.TXT"))
	}
	got := fileArgs([]string{"--flag", "a.md", fileURL, "c.png", "missing.md", dir}, dir)
	want := []string{filepath.Join(dir, "a.md"), filepath.Join(dir, "b.TXT")}
	if !slices.Equal(got, want) {
		t.Errorf("fileArgs = %q, want %q", got, want)
	}
	var opened []string
	off := App.OnOpenFile(func(p string) { opened = append(opened, p) })
	onMain(func() { deliverArgs([]string{"a.md"}, dir) })
	off()
	if len(opened) != 1 {
		t.Errorf("OnOpenFile got %q", opened)
	}
}
