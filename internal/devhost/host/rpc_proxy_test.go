package host

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/sys/transfer"
)

type spyProxyBackend struct {
	*mock.Backend
	mu          sync.Mutex
	defText     string
	defX, defY  float64
	defFont     driver.DefinitionFont
	openURL     string
	openPath    string
	revealed    string
	trashed     string
	policy      string
	hidden      bool
	badge       string
	about       driver.AboutPanelOptions
	langs       []string
	savedLoc    string
	learned     map[string]bool
	autoCorr    bool
	inlinePred  bool
	predSuffix  string
	dialogWinOK bool
}

type spyDefWindow struct {
	driver.Window
	b *spyProxyBackend
}

type spyDefSurface struct {
	driver.Surface
	b *spyProxyBackend
}

func (w *spyDefWindow) Surface() driver.Surface {
	s := w.Window.Surface()
	if s == nil {
		return nil
	}
	return spyDefSurface{Surface: s, b: w.b}
}

func (s spyDefSurface) ShowDefinition(text string, x, y float64, font driver.DefinitionFont) bool {
	s.b.mu.Lock()
	s.b.defText, s.b.defX, s.b.defY, s.b.defFont = text, x, y, font
	s.b.mu.Unlock()
	return true
}

func (b *spyProxyBackend) NewWindow(opts *driver.WindowOptions, h driver.WindowHandler) (driver.Window, error) {
	w, err := b.Backend.NewWindow(opts, h)
	if err != nil {
		return nil, err
	}
	return &spyDefWindow{Window: w, b: b}, nil
}

func (b *spyProxyBackend) Dialogs() driver.Dialogs     { return spyDialogs{b} }
func (b *spyProxyBackend) Shell() driver.Shell         { return spyShell{b} }
func (b *spyProxyBackend) App() driver.AppController   { return spyApp{b} }
func (b *spyProxyBackend) Spelling() driver.Spelling   { return spySpelling{b} }

type spyDialogs struct{ b *spyProxyBackend }

func (d spyDialogs) ShowOpenDialog(p driver.Window, opts *driver.OpenDialogOptions, cb func([]string, error)) {
	d.b.mu.Lock()
	d.b.dialogWinOK = p != nil
	d.b.mu.Unlock()
	cb([]string{"/tmp/" + opts.Title + ".txt"}, nil)
}
func (d spyDialogs) ShowSaveDialog(p driver.Window, opts *driver.SaveDialogOptions, cb func(string, error)) {
	cb("/tmp/saved-"+opts.DefaultPath, nil)
}
func (d spyDialogs) ShowMessageBox(p driver.Window, opts *driver.MessageBoxOptions, cb func(driver.MessageBoxResult, error)) {
	cb(driver.MessageBoxResult{Response: 1, CheckboxChecked: opts.CheckboxChecked}, nil)
}

type spyShell struct{ b *spyProxyBackend }

func (s spyShell) OpenExternal(u string) error         { s.b.mu.Lock(); s.b.openURL = u; s.b.mu.Unlock(); return nil }
func (s spyShell) OpenPath(p string) error             { s.b.mu.Lock(); s.b.openPath = p; s.b.mu.Unlock(); return nil }
func (s spyShell) ShowItemInFolder(p string) error       { s.b.mu.Lock(); s.b.revealed = p; s.b.mu.Unlock(); return nil }
func (s spyShell) TrashItem(p string) error            { s.b.mu.Lock(); s.b.trashed = p; s.b.mu.Unlock(); return nil }
func (s spyShell) TrashItemResult(p string) (string, error) { return "/.Trash/" + p, nil }
func (s spyShell) PreviewItem(string) error            { return driver.ErrUnsupported }
func (s spyShell) Beep()                               {}
func (s spyShell) FileIcon(string, int) ([]byte, error) { return []byte{1, 2, 3}, nil }
func (s spyShell) TypeIcon(string, int) ([]byte, error) { return []byte{4, 5}, nil }
func (s spyShell) OpenApplication(string) error        { return nil }
func (s spyShell) DefaultApp(u string) (driver.Application, error) {
	return driver.Application{Name: "Safari", ID: "com.apple.Safari", Path: "/Applications/Safari.app"}, nil
}

type spyApp struct{ b *spyProxyBackend }

func (a spyApp) SetActivationPolicy(p string) { a.b.mu.Lock(); a.b.policy = p; a.b.mu.Unlock() }
func (a spyApp) Activate()                    {}
func (a spyApp) AllowForeground()             {}
func (a spyApp) WithActivationToken(_ string, fn func()) { fn() }
func (a spyApp) Hide()                        { a.b.mu.Lock(); a.b.hidden = true; a.b.mu.Unlock() }
func (a spyApp) Unhide()                      { a.b.mu.Lock(); a.b.hidden = false; a.b.mu.Unlock() }
func (a spyApp) IsHidden() bool               { a.b.mu.Lock(); defer a.b.mu.Unlock(); return a.b.hidden }
func (a spyApp) IsActive() bool               { return true }
func (a spyApp) SetBadge(l string)            { a.b.mu.Lock(); a.b.badge = l; a.b.mu.Unlock() }
func (a spyApp) Badge() string                { a.b.mu.Lock(); defer a.b.mu.Unlock(); return a.b.badge }
func (a spyApp) Bounce(bool) int              { return 7 }
func (a spyApp) CancelBounce(int)             {}
func (a spyApp) SetDockIcon([]byte) error     { return nil }
func (a spyApp) SetDockMenu(*driver.Menu)     {}
func (a spyApp) ShowAboutPanel(o driver.AboutPanelOptions) { a.b.mu.Lock(); a.b.about = o; a.b.mu.Unlock() }
func (a spyApp) PreferredLanguages() []string { return []string{"ja-JP", "en-US"} }
func (a spyApp) Region() driver.Region        { return driver.Region{Locale: "ja-JP", FirstWeekday: 0, HourCycle: 24} }
func (a spyApp) SavedLocale() (string, bool)  { a.b.mu.Lock(); defer a.b.mu.Unlock(); return a.b.savedLoc, a.b.savedLoc != "" }
func (a spyApp) SaveLocale(t string) bool     { a.b.mu.Lock(); a.b.savedLoc = t; a.b.mu.Unlock(); return true }
func (a spyApp) SetLanguages(l []string, _ bool) { a.b.mu.Lock(); a.b.langs = slices.Clone(l); a.b.mu.Unlock() }
func (a spyApp) RegisterURLScheme(string, string, string) error   { return nil }
func (a spyApp) UnregisterURLScheme(string, string, string) error { return nil }
func (a spyApp) IsURLSchemeRegistered(string, string, string) bool { return true }
func (a spyApp) SetOpenAtLogin(bool, string, string, string) error { return nil }
func (a spyApp) OpenAtLogin(string, string, string) bool           { return false }
func (a spyApp) OpenedAtLogin() bool                               { return false }
func (a spyApp) Package() (driver.PackageInfo, bool) {
	return driver.PackageInfo{Name: "TestApp", Version: "1.2.3", Identifier: "com.test.app"}, true
}
func (a spyApp) AddRecentDocument(string) error  { return nil }
func (a spyApp) ClearRecentDocuments() error     { return nil }
func (a spyApp) SetJumpList(driver.JumpList) error { return driver.ErrUnsupported }

type spySpelling struct{ b *spyProxyBackend }

func (s spySpelling) CheckText(text string, grammar bool) []driver.TextIssue {
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	var out []driver.TextIssue
	if text == "teh" && !s.b.learned["teh"] {
		out = append(out, driver.TextIssue{From: 0, To: 3})
	}
	if grammar {
		out = append(out, driver.TextIssue{From: 0, To: len(text), Grammar: true, Description: "g"})
	}
	return out
}
func (s spySpelling) Guesses(string, int, int) []string { return []string{"the"} }
func (s spySpelling) Correction(string, int, int) string { return "the" }
func (s spySpelling) LearnWord(w string)                { s.b.mu.Lock(); s.b.learned[w] = true; s.b.mu.Unlock() }
func (s spySpelling) UnlearnWord(w string)              { s.b.mu.Lock(); delete(s.b.learned, w); s.b.mu.Unlock() }
func (s spySpelling) HasLearnedWord(w string) bool      { s.b.mu.Lock(); defer s.b.mu.Unlock(); return s.b.learned[w] }
func (s spySpelling) CorrectsAutomatically() bool       { return s.b.autoCorr }
func (s spySpelling) PredictsInline() bool              { return s.b.inlinePred }
func (s spySpelling) Predict(_ string, _ int, cb func(string)) {
	cb(s.b.predSuffix)
}

type vetoWinHandler struct {
	noopWinHandler
	allowClose atomic.Bool
}

func (v *vetoWinHandler) ShouldClose() bool { return v.allowClose.Load() }
func (v *vetoWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if ev.Kind == driver.SurfaceCommandEnabled {
		if ev.Text == "copy" {
			return driver.OutcomeHandled
		}
		return driver.OutcomeIgnored
	}
	return driver.OutcomeHandled
}

func TestDevHostLiveIPCProxies(t *testing.T) {
	t.Parallel()
	spyB := &spyProxyBackend{
		Backend:    mock.New(),
		learned:    map[string]bool{},
		autoCorr:   true,
		inlinePred: true,
		predSuffix: " world",
	}
	liveHost, err := New(Config{
		Backend: spyB,
		Addr:    shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "ProxyTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErr := make(chan error, 1)
	go func() { hostErr <- liveHost.Run() }()
	defer func() {
		liveHost.Quit()
		<-hostErr
	}()

	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(&noopAppHandler{}, driver.AppOptions{Name: "Child"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	vh := &vetoWinHandler{}
	win, err := cli.NewWindow(&driver.WindowOptions{Title: "Main", Width: 320, Height: 200, Surface: true}, vh)
	if err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}
	cliDone := make(chan error, 1)
	go func() { cliDone <- cli.Run() }()
	defer func() {
		cli.Quit()
		<-cliDone
	}()

	// 1. ShouldClose synchronous veto
	mw := spyB.Backend.Windows()[0]
	vh.allowClose.Store(false)
	if mw.H.ShouldClose() {
		t.Fatal("expected ShouldClose to honor false veto from Process B")
	}
	vh.allowClose.Store(true)
	if !mw.H.ShouldClose() {
		t.Fatal("expected ShouldClose to return true when Process B allows close")
	}

	// 2. SurfaceCommandEnabled synchronous validation
	if got := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceCommandEnabled, Text: "copy"}); got != driver.OutcomeHandled {
		t.Fatalf("expected copy command enabled (OutcomeHandled), got %v", got)
	}
	if got := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceCommandEnabled, Text: "undo"}); got != driver.OutcomeIgnored {
		t.Fatalf("expected undo command disabled (OutcomeIgnored), got %v", got)
	}

	// 3. remoteTheme.SetSource
	cli.Theme().SetSource("dark")
	if !spyB.Theme().IsDark() || !cli.Theme().IsDark() {
		t.Fatalf("expected dark theme after SetSource(dark): host=%v cli=%v", spyB.Theme().IsDark(), cli.Theme().IsDark())
	}
	cli.Theme().SetSource("light")
	if spyB.Theme().IsDark() || cli.Theme().IsDark() {
		t.Fatalf("expected light theme after SetSource(light): host=%v cli=%v", spyB.Theme().IsDark(), cli.Theme().IsDark())
	}

	// 4. CanShowDefinition / ShowDefinition
	ds, ok := win.Surface().(driver.DefinitionSurface)
	if !ok {
		t.Fatal("expected remoteWindow.Surface() to implement driver.DefinitionSurface")
	}
	wantFont := driver.DefinitionFont{Family: "SF Pro", Size: 16, Weight: 600, Italic: true}
	if !ds.ShowDefinition("serendipity", 42, 84, wantFont) {
		t.Fatal("expected ShowDefinition to return true")
	}
	spyB.mu.Lock()
	if spyB.defText != "serendipity" || spyB.defX != 42 || spyB.defY != 84 || spyB.defFont != wantFont {
		spyB.mu.Unlock()
		t.Fatalf("unexpected ShowDefinition args on host")
	}
	spyB.mu.Unlock()

	// 5. Dialogs proxy (Open, Save, MessageBox)
	openCh := make(chan []string, 1)
	cli.Dialogs().ShowOpenDialog(win, &driver.OpenDialogOptions{Title: "pick"}, func(paths []string, err error) {
		if err != nil {
			t.Errorf("ShowOpenDialog err: %v", err)
		}
		openCh <- paths
	})
	select {
	case paths := <-openCh:
		if !slices.Equal(paths, []string{"/tmp/pick.txt"}) {
			t.Fatalf("unexpected open paths: %v", paths)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ShowOpenDialog timed out")
	}
	spyB.mu.Lock()
	if !spyB.dialogWinOK {
		spyB.mu.Unlock()
		t.Fatal("expected ShowOpenDialog parent window to resolve on host")
	}
	spyB.mu.Unlock()

	saveCh := make(chan string, 1)
	cli.Dialogs().ShowSaveDialog(win, &driver.SaveDialogOptions{DefaultPath: "doc.md"}, func(path string, err error) {
		saveCh <- path
	})
	if got := <-saveCh; got != "/tmp/saved-doc.md" {
		t.Fatalf("unexpected save path: %q", got)
	}

	msgCh := make(chan driver.MessageBoxResult, 1)
	cli.Dialogs().ShowMessageBox(win, &driver.MessageBoxOptions{Message: "Sure?", CheckboxChecked: true}, func(res driver.MessageBoxResult, err error) {
		msgCh <- res
	})
	if got := <-msgCh; got.Response != 1 || !got.CheckboxChecked {
		t.Fatalf("unexpected message box result: %+v", got)
	}

	// 6. Shell proxy (including ErrUnsupported round-trip)
	if err := cli.Shell().OpenExternal("https://example.com"); err != nil {
		t.Fatalf("OpenExternal: %v", err)
	}
	if err := cli.Shell().OpenPath("/tmp/doc"); err != nil {
		t.Fatalf("OpenPath: %v", err)
	}
	if err := cli.Shell().ShowItemInFolder("/tmp/reveal"); err != nil {
		t.Fatalf("ShowItemInFolder: %v", err)
	}
	if err := cli.Shell().TrashItem("/tmp/del"); err != nil {
		t.Fatalf("TrashItem: %v", err)
	}
	if loc, err := cli.Shell().TrashItemResult("x"); err != nil || loc != "/.Trash/x" {
		t.Fatalf("TrashItemResult: %q, %v", loc, err)
	}
	if err := cli.Shell().PreviewItem("/tmp/x"); !errors.Is(err, driver.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported from PreviewItem, got %v", err)
	}
	if app, err := cli.Shell().DefaultApp("https://example.com"); err != nil || app.Name != "Safari" {
		t.Fatalf("DefaultApp: %+v, %v", app, err)
	}
	spyB.mu.Lock()
	if spyB.openURL != "https://example.com" || spyB.openPath != "/tmp/doc" || spyB.revealed != "/tmp/reveal" || spyB.trashed != "/tmp/del" {
		spyB.mu.Unlock()
		t.Fatalf("unexpected shell spy state")
	}
	spyB.mu.Unlock()

	// 7. App proxy
	cli.App().SetActivationPolicy("accessory")
	cli.App().Hide()
	if !cli.App().IsHidden() {
		t.Fatal("expected App.IsHidden() == true")
	}
	cli.App().Unhide()
	if cli.App().IsHidden() {
		t.Fatal("expected App.IsHidden() == false")
	}
	cli.App().SetBadge("3")
	if got := cli.App().Badge(); got != "3" {
		t.Fatalf("expected badge 3, got %q", got)
	}
	cli.App().ShowAboutPanel(driver.AboutPanelOptions{ApplicationName: "EtchLive"})
	if langs := cli.App().PreferredLanguages(); !slices.Equal(langs, []string{"ja-JP", "en-US"}) {
		t.Fatalf("unexpected PreferredLanguages: %v", langs)
	}
	if reg := cli.App().Region(); reg.Locale != "ja-JP" || reg.HourCycle != 24 {
		t.Fatalf("unexpected Region: %+v", reg)
	}
	if !cli.App().SaveLocale("ja") {
		t.Fatal("expected SaveLocale == true")
	}
	if tag, kept := cli.App().SavedLocale(); !kept || tag != "ja" {
		t.Fatalf("unexpected SavedLocale: %q, %v", tag, kept)
	}
	if pkg, ok := cli.App().Package(); !ok || pkg.Identifier != "com.test.app" {
		t.Fatalf("unexpected Package: %+v, %v", pkg, ok)
	}

	// 8. Spelling proxy
	sp := cli.Spelling()
	if sp == nil {
		t.Fatal("expected cli.Spelling() non-nil when host implements SpellingProvider")
	}
	if issues := sp.CheckText("teh", true); len(issues) != 2 || !issues[1].Grammar {
		t.Fatalf("unexpected CheckText: %+v", issues)
	}
	if g := sp.Guesses("teh", 0, 3); !slices.Equal(g, []string{"the"}) {
		t.Fatalf("unexpected Guesses: %v", g)
	}
	if c := sp.Correction("teh", 0, 3); c != "the" {
		t.Fatalf("unexpected Correction: %q", c)
	}
	sp.LearnWord("teh")
	if !sp.HasLearnedWord("teh") {
		t.Fatal("expected HasLearnedWord(teh) == true")
	}
	sp.UnlearnWord("teh")
	if sp.HasLearnedWord("teh") {
		t.Fatal("expected HasLearnedWord(teh) == false")
	}
	if !sp.CorrectsAutomatically() || !sp.PredictsInline() {
		t.Fatal("expected auto/inline flags true")
	}
	predCh := make(chan string, 1)
	predOnMain := make(chan bool, 1)
	sp.Predict("hello", 5, func(s string) {
		predOnMain <- cli.IsMainThread()
		predCh <- s
	})
	select {
	case got := <-predCh:
		if got != " world" {
			t.Fatalf("unexpected Predict result: %q", got)
		}
		if !<-predOnMain {
			t.Fatal("expected Predict callback to run on client main thread")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Predict timed out")
	}

	// 9. Clipboard over unified HostRPC
	cli.Clipboard().WriteText("live-clip")
	if got := cli.Clipboard().ReadText(); got != "live-clip" {
		t.Fatalf("expected clipboard text live-clip, got %q", got)
	}
	if err := cli.Clipboard().WriteData(transfer.TextData("wire-data"), false, nil); err != nil {
		t.Fatalf("WriteData: %v", err)
	}
	if d, err := cli.Clipboard().ReadData([]transfer.Format{transfer.Text}); err != nil {
		t.Fatalf("ReadData: %v", err)
	} else if b, rerr := d.Read(transfer.Text); rerr != nil || string(b) != "wire-data" {
		t.Fatalf("unexpected ReadData: %q, %v", string(b), rerr)
	}
}
