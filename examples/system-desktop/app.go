package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/i18n"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/sys/dialog"
	"github.com/ekesti/etch/sys/locale"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/paths"
	"github.com/ekesti/etch/sys/shell"
	"github.com/ekesti/etch/sys/spelling"
	"github.com/ekesti/etch/sys/theme"
	"github.com/ekesti/etch/sys/updater"
	"github.com/ekesti/etch/ui"
)

// Section identifies a page in the System & Desktop Integration example.
type Section string

const (
	SectionOverview Section = "Overview"
	SectionPaths    Section = "Paths"
	SectionActions  Section = "Dialogs & Shell"
	SectionSpelling Section = "Spelling"
	SectionUpdater  Section = "Updater"
)

var allSections = []Section{
	SectionOverview,
	SectionPaths,
	SectionActions,
	SectionSpelling,
	SectionUpdater,
}

var supportedLocales = []string{"en", "zh-Hans", "ja"}

type localizedStrings struct {
	AppTitle      string
	Subtitle      string
	ThemeLabel    string
	LanguageLabel string
	DisplaysTitle string
	WindowTitle   string
	PathsTitle    string
	ActionsTitle  string
	SpellTitle    string
	UpdaterTitle  string
	CheckUpdates  string
	OpenFile      string
	SaveFile      string
	ShowMessage   string
	OpenURL       string
	RevealPath    string
	SingleInst    string
	Fullscreen    string
	Maximize      string
	MinSize       string
}

var stringCatalog = map[string]localizedStrings{
	"en": {
		AppTitle:      "System & Desktop Integration",
		Subtitle:      "Theme, Locale, Paths, Dialogs, Menus, Shell, Spelling, Updater & Screens",
		ThemeLabel:    "Appearance",
		LanguageLabel: "Language",
		DisplaysTitle: "Connected Displays",
		WindowTitle:   "Window State & Title Bar Insets",
		PathsTitle:    "Well-Known Directories (sys/paths)",
		ActionsTitle:  "Native Dialogs & Shell Actions",
		SpellTitle:    "Live Spell Check (sys/spelling)",
		UpdaterTitle:  "Isolated Signed Updater (sys/updater)",
		CheckUpdates:  "Check Updates",
		OpenFile:      "Open File Dialog",
		SaveFile:      "Save File Dialog",
		ShowMessage:   "Message Dialog",
		OpenURL:       "Open Docs URL",
		RevealPath:    "Reveal UserData",
		SingleInst:    "Check Single Instance",
		Fullscreen:    "Toggle Fullscreen",
		Maximize:      "Toggle Maximize",
		MinSize:       "Toggle Min 900×640",
	},
	"zh-Hans": {
		AppTitle:      "系统与桌面集成",
		Subtitle:      "主题、语言、路径、对话框、菜单、外壳、拼写、更新器与显示器",
		ThemeLabel:    "外观主题",
		LanguageLabel: "界面语言",
		DisplaysTitle: "已连接的显示器",
		WindowTitle:   "窗口状态与标题栏边距",
		PathsTitle:    "系统目录路径 (sys/paths)",
		ActionsTitle:  "原生对话框与外壳操作",
		SpellTitle:    "实时拼写检查 (sys/spelling)",
		UpdaterTitle:  "隔离签名更新演示 (sys/updater)",
		CheckUpdates:  "检查更新",
		OpenFile:      "打开文件对话框",
		SaveFile:      "保存文件对话框",
		ShowMessage:   "消息对话框",
		OpenURL:       "打开文档链接",
		RevealPath:    "在文件夹中显示",
		SingleInst:    "检查单实例锁",
		Fullscreen:    "切换全屏",
		Maximize:      "切换最大化",
		MinSize:       "切换最小尺寸",
	},
	"ja": {
		AppTitle:      "システム・デスクトップ連携",
		Subtitle:      "テーマ、言語、パス、ダイアログ、メニュー、シェル、スペル、アップデータ、画面",
		ThemeLabel:    "外観テーマ",
		LanguageLabel: "表示言語",
		DisplaysTitle: "接続中のディスプレイ",
		WindowTitle:   "ウィンドウ状態とタイトルバー余白",
		PathsTitle:    "標準ディレクトリ (sys/paths)",
		ActionsTitle:  "ネイティブダイアログ・シェル操作",
		SpellTitle:    "スペルチェック (sys/spelling)",
		UpdaterTitle:  "分離署名アップデータ (sys/updater)",
		CheckUpdates:  "アップデート確認",
		OpenFile:      "ファイルを開く",
		SaveFile:      "ファイルを保存",
		ShowMessage:   "メッセージ表示",
		OpenURL:       "ドキュメントを開く",
		RevealPath:    "フォルダを表示",
		SingleInst:    "単一インスタンス確認",
		Fullscreen:    "フルスクリーン切替",
		Maximize:      "最大化切替",
		MinSize:       "最小サイズ切替",
	},
}

func stringsFor(loc string) localizedStrings {
	idx := i18n.ResolveIndex(loc, supportedLocales)
	if idx >= 0 && idx < len(supportedLocales) {
		if s, ok := stringCatalog[supportedLocales[idx]]; ok {
			return s
		}
	}
	return stringCatalog["en"]
}

// DesktopHooks isolates OS interactions so headless tests never open real
// dialogs, browsers, Finder windows, sockets, or mutate global OS state.
type DesktopHooks struct {
	SetThemeSource    func(theme.Mode)
	GetThemeSource    func() theme.Mode
	SystemIsDark      func() bool
	WindowButtons     func() theme.ButtonLayout
	SetLocale         func(tag string) error
	GetLocale         func() string
	OpenDialog        func(dialog.OpenOptions) ([]string, error)
	SaveDialog        func(dialog.SaveOptions) (string, error)
	MessageDialog     func(dialog.MessageOptions) (dialog.MessageResult, error)
	OpenExternal      func(url string) error
	ShowItemInFolder  func(path string) error
	CheckSingleInst   func() (bool, error)
	SpellingAvailable func() bool
	SpellingCheck     func(text string, grammar bool) []spelling.Issue
	SpellingGuesses   func(text string, from, to int) []string
	Displays          func() []etch.Display
	ToggleFullscreen  func()
	ToggleMaximize    func()
	SetMinimumSize    func(w, h int)
}

// PathEntry stores a resolved sys/paths entry for display.
type PathEntry struct {
	Name  paths.Name
	Value string
	Err   string
}

// Model holds all reactive state and integration hooks for system-desktop.
type Model struct {
	Section    *ui.State[Section]
	ThemeMode  *ui.State[theme.Mode]
	LocaleTag  *ui.State[string]
	LastAction *ui.State[string]
	MenuLog    *ui.State[string]
	Fullscreen *ui.State[bool]
	Maximized  *ui.State[bool]
	EnforceMin *ui.State[bool]

	SpellText   *ui.State[string]
	SpellIssues *ui.State[[]spelling.Issue]
	SpellFirst  *ui.State[[]string]
	SpellAvail  *ui.State[bool]

	UpdateStatus  *ui.State[string]
	UpdateVersion *ui.State[string]
	UpdateNotes   *ui.State[string]
	UpdateChecks  *ui.State[int]
	UpdateETagHit *ui.State[bool]
	UpdateChannel *ui.State[string]

	Paths          []PathEntry
	Hooks          DesktopHooks
	Updater        *updater.Client
	updaterCleanup func()
	mockSource     *mockUpdateSource
	window         *etch.Window
}

// NewModel creates a Model configured with optional custom hooks.
// When hooks is nil, live Etch OS APIs are used for real desktop runs.
func NewModel(hooks *DesktopHooks) *Model {
	var h DesktopHooks
	if hooks != nil {
		h = *hooks
	} else {
		h = defaultLiveHooks()
	}

	m := &Model{
		Section:       ui.NewState(SectionOverview),
		ThemeMode:     ui.NewState(theme.System),
		LocaleTag:     ui.NewState("en"),
		LastAction:    ui.NewState("Ready"),
		MenuLog:       ui.NewState("No menu action yet"),
		Fullscreen:    ui.NewState(false),
		Maximized:     ui.NewState(false),
		EnforceMin:    ui.NewState(false),
		SpellText:     ui.NewState("Etch renders nativly with zero cgo."),
		SpellIssues:   ui.NewState[[]spelling.Issue](nil),
		SpellFirst:    ui.NewState[[]string](nil),
		SpellAvail:    ui.NewState(false),
		UpdateStatus:  ui.NewState("Not checked yet"),
		UpdateVersion: ui.NewState("1.0.0"),
		UpdateNotes:   ui.NewState(""),
		UpdateChecks:  ui.NewState(0),
		UpdateETagHit: ui.NewState(false),
		UpdateChannel: ui.NewState(updater.DefaultChannel),
		Hooks:         h,
	}

	if h.GetThemeSource != nil {
		m.ThemeMode.Set(h.GetThemeSource())
	}
	if h.GetLocale != nil {
		if loc := h.GetLocale(); loc != "" {
			m.LocaleTag.Set(loc)
		}
	}
	m.Paths = readWellKnownPaths()
	m.setupMockUpdater()
	m.RunSpellCheck()
	return m
}

func defaultLiveHooks() DesktopHooks {
	return DesktopHooks{
		SetThemeSource:    theme.SetSource,
		GetThemeSource:    theme.Source,
		SystemIsDark:      theme.SystemIsDark,
		WindowButtons:     theme.WindowButtons,
		SetLocale:         locale.SetLocale,
		GetLocale:         locale.Locale,
		OpenDialog:        dialog.Open,
		SaveDialog:        dialog.Save,
		MessageDialog:     dialog.Message,
		OpenExternal:      shell.OpenExternal,
		ShowItemInFolder:  shell.ShowItemInFolder,
		CheckSingleInst:   shell.RequestSingleInstanceLock,
		SpellingAvailable: spelling.Available,
		SpellingCheck:     spelling.Check,
		SpellingGuesses:   spelling.Guesses,
		Displays:          etch.Screen.Displays,
	}
}

// AttachWindow binds the live etch.Window for window-state toggle actions.
func (m *Model) AttachWindow(w *etch.Window) {
	m.window = w
	if w == nil {
		return
	}
	if m.Hooks.ToggleFullscreen == nil {
		m.Hooks.ToggleFullscreen = func() {
			w.ToggleFullScreen()
			m.Fullscreen.Set(w.IsFullScreen())
		}
	}
	if m.Hooks.ToggleMaximize == nil {
		m.Hooks.ToggleMaximize = func() {
			w.ToggleMaximize()
			m.Maximized.Set(w.IsMaximized())
		}
	}
	if m.Hooks.SetMinimumSize == nil {
		m.Hooks.SetMinimumSize = w.SetMinimumSize
	}
}

// Close releases temporary resources owned by the isolated mock updater.
func (m *Model) Close() {
	if m.updaterCleanup != nil {
		m.updaterCleanup()
		m.updaterCleanup = nil
	}
}

func readWellKnownPaths() []PathEntry {
	names := []paths.Name{
		paths.Home,
		paths.AppData,
		paths.UserData,
		paths.Cache,
		paths.Logs,
		paths.Temp,
		paths.Documents,
		paths.Downloads,
		paths.Desktop,
	}
	out := make([]PathEntry, 0, len(names))
	for _, n := range names {
		p, err := paths.Get(n)
		entry := PathEntry{Name: n, Value: p}
		if err != nil {
			entry.Err = err.Error()
		}
		out = append(out, entry)
	}
	return out
}

// BuildAppMenu builds a native sys/menu definition wired to the model.
func BuildAppMenu(m *Model) *menu.Menu {
	return menu.NewMenu([]*menu.MenuItem{
		{Role: menu.RoleAppMenu},
		{
			Label: "File",
			Submenu: []*menu.MenuItem{
				{
					ID:          "file.open",
					Label:       "Open…",
					Accelerator: "CmdOrCtrl+O",
					Click: func(_ *menu.MenuItem, _ *etch.Window) {
						m.MenuLog.Set("Menu: File → Open")
						m.TriggerOpenDialog()
					},
				},
				{
					ID:          "file.save",
					Label:       "Save As…",
					Accelerator: "CmdOrCtrl+Shift+S",
					Click: func(_ *menu.MenuItem, _ *etch.Window) {
						m.MenuLog.Set("Menu: File → Save As")
						m.TriggerSaveDialog()
					},
				},
				menu.Separator(),
				{Role: menu.RoleClose},
			},
		},
		{Role: menu.RoleEditMenu},
		{
			Label: "View",
			Submenu: []*menu.MenuItem{
				{
					ID:      "view.theme.system",
					Label:   "Follow System Theme",
					Type:    menu.MenuItemRadio,
					Checked: m.ThemeMode.Peek() == theme.System,
					Click: func(_ *menu.MenuItem, _ *etch.Window) {
						m.SetThemeMode(theme.System)
						m.MenuLog.Set("Menu: View → System Theme")
					},
				},
				{
					ID:      "view.theme.light",
					Label:   "Light Theme",
					Type:    menu.MenuItemRadio,
					Checked: m.ThemeMode.Peek() == theme.Light,
					Click: func(_ *menu.MenuItem, _ *etch.Window) {
						m.SetThemeMode(theme.Light)
						m.MenuLog.Set("Menu: View → Light Theme")
					},
				},
				{
					ID:      "view.theme.dark",
					Label:   "Dark Theme",
					Type:    menu.MenuItemRadio,
					Checked: m.ThemeMode.Peek() == theme.Dark,
					Click: func(_ *menu.MenuItem, _ *etch.Window) {
						m.SetThemeMode(theme.Dark)
						m.MenuLog.Set("Menu: View → Dark Theme")
					},
				},
				menu.Separator(),
				{
					ID:    "view.updates",
					Label: "Check for Updates",
					Badge: "Mock",
					Click: func(_ *menu.MenuItem, _ *etch.Window) {
						m.MenuLog.Set("Menu: View → Check Updates")
						m.CheckUpdates()
					},
				},
				{Role: menu.RoleToggleFullScreen},
			},
		},
		{Role: menu.RoleWindowMenu},
	})
}

// SetThemeMode updates the theme override state and invokes the configured hook.
func (m *Model) SetThemeMode(mode theme.Mode) {
	m.ThemeMode.Set(mode)
	if m.Hooks.SetThemeSource != nil {
		m.Hooks.SetThemeSource(mode)
	}
	m.LastAction.Set(fmt.Sprintf("Theme override set to %s", mode))
}

// SetLocale updates the active locale tag and invokes the configured hook.
func (m *Model) SetLocale(tag string) {
	m.LocaleTag.Set(tag)
	if m.Hooks.SetLocale != nil {
		if err := m.Hooks.SetLocale(tag); err != nil {
			m.LastAction.Set("Locale error: " + err.Error())
			return
		}
	}
	m.LastAction.Set(fmt.Sprintf("Locale set to %s (%s)", tag, i18n.Autonym(tag)))
}

// TriggerOpenDialog invokes the guarded Open dialog callback.
func (m *Model) TriggerOpenDialog() {
	if m.Hooks.OpenDialog == nil {
		m.LastAction.Set("OpenDialog hook unavailable")
		return
	}
	chosen, err := m.Hooks.OpenDialog(dialog.OpenOptions{
		Title: "Select Document",
		Filters: []dialog.FileFilter{
			{Name: "Markdown & Text", Extensions: []string{"md", "txt"}},
		},
	})
	if err != nil {
		m.LastAction.Set("Open dialog error: " + err.Error())
		return
	}
	if len(chosen) == 0 {
		m.LastAction.Set("Open dialog canceled")
		return
	}
	m.LastAction.Set("Opened: " + strings.Join(chosen, ", "))
}

// TriggerSaveDialog invokes the guarded Save dialog callback.
func (m *Model) TriggerSaveDialog() {
	if m.Hooks.SaveDialog == nil {
		m.LastAction.Set("SaveDialog hook unavailable")
		return
	}
	path, err := m.Hooks.SaveDialog(dialog.SaveOptions{
		Title:       "Export Report",
		DefaultPath: "system-report.txt",
	})
	if err != nil {
		m.LastAction.Set("Save dialog error: " + err.Error())
		return
	}
	if path == "" {
		m.LastAction.Set("Save dialog canceled")
		return
	}
	m.LastAction.Set("Saved to: " + path)
}

// TriggerMessageDialog invokes the guarded Message dialog callback.
func (m *Model) TriggerMessageDialog() {
	if m.Hooks.MessageDialog == nil {
		m.LastAction.Set("MessageDialog hook unavailable")
		return
	}
	res, err := m.Hooks.MessageDialog(dialog.MessageOptions{
		Type:            dialog.MessageInfo,
		Title:           "Etch System Demo",
		Message:         "Native message dialog completed.",
		Detail:          "Headless tests substitute a mock callback here.",
		Buttons:         []string{"OK", "Cancel"},
		DefaultButton:   0,
		HasCancelButton: true,
		CancelButton:    1,
	})
	if err != nil {
		m.LastAction.Set("Message dialog error: " + err.Error())
		return
	}
	m.LastAction.Set(fmt.Sprintf("Message result: button=%d checkbox=%v", res.Button, res.CheckboxChecked))
}

// TriggerOpenURL invokes the guarded OpenExternal hook.
func (m *Model) TriggerOpenURL() {
	const target = "https://github.com/ekesti/etch"
	if m.Hooks.OpenExternal == nil {
		m.LastAction.Set("OpenExternal hook unavailable")
		return
	}
	if err := m.Hooks.OpenExternal(target); err != nil {
		m.LastAction.Set("OpenExternal error: " + err.Error())
		return
	}
	m.LastAction.Set("Opened URL: " + target)
}

// TriggerRevealUserData invokes the guarded ShowItemInFolder hook.
func (m *Model) TriggerRevealUserData() {
	if m.Hooks.ShowItemInFolder == nil {
		m.LastAction.Set("ShowItemInFolder hook unavailable")
		return
	}
	target := ""
	for _, p := range m.Paths {
		if p.Name == paths.UserData && p.Value != "" {
			target = p.Value
			break
		}
	}
	if target == "" {
		target = os.TempDir()
	}
	if err := m.Hooks.ShowItemInFolder(target); err != nil {
		m.LastAction.Set("Reveal error: " + err.Error())
		return
	}
	m.LastAction.Set("Revealed: " + target)
}

// TriggerSingleInstance invokes the guarded single-instance lock check.
func (m *Model) TriggerSingleInstance() {
	if m.Hooks.CheckSingleInst == nil {
		m.LastAction.Set("SingleInstance hook unavailable")
		return
	}
	primary, err := m.Hooks.CheckSingleInst()
	if err != nil {
		m.LastAction.Set("Single-instance error: " + err.Error())
		return
	}
	if primary {
		m.LastAction.Set("Single-instance lock acquired (primary instance)")
	} else {
		m.LastAction.Set("Forwarded arguments to existing instance")
	}
}

// RunSpellCheck checks SpellText using the configured sys/spelling hooks.
func (m *Model) RunSpellCheck() {
	avail := false
	if m.Hooks.SpellingAvailable != nil {
		avail = m.Hooks.SpellingAvailable()
	}
	m.SpellAvail.Set(avail)
	if !avail || m.Hooks.SpellingCheck == nil {
		m.SpellIssues.Set(nil)
		m.SpellFirst.Set(nil)
		return
	}
	txt := m.SpellText.Peek()
	issues := m.Hooks.SpellingCheck(txt, true)
	m.SpellIssues.Set(issues)
	if len(issues) > 0 && m.Hooks.SpellingGuesses != nil {
		first := issues[0]
		m.SpellFirst.Set(m.Hooks.SpellingGuesses(txt, first.From, first.To))
	} else {
		m.SpellFirst.Set(nil)
	}
}

// ToggleFullscreen flips the fullscreen state via hook.
func (m *Model) ToggleFullscreen() {
	if m.Hooks.ToggleFullscreen != nil {
		m.Hooks.ToggleFullscreen()
	} else {
		m.Fullscreen.Update(func(v *bool) { *v = !*v })
	}
	m.LastAction.Set(fmt.Sprintf("Fullscreen toggled: %v", m.Fullscreen.Peek()))
}

// ToggleMaximize flips the maximize state via hook.
func (m *Model) ToggleMaximize() {
	if m.Hooks.ToggleMaximize != nil {
		m.Hooks.ToggleMaximize()
	} else {
		m.Maximized.Update(func(v *bool) { *v = !*v })
	}
	m.LastAction.Set(fmt.Sprintf("Maximize toggled: %v", m.Maximized.Peek()))
}

// ToggleMinSize toggles enforcing a 900x640 minimum window size.
func (m *Model) ToggleMinSize() {
	var next bool
	m.EnforceMin.Update(func(v *bool) {
		*v = !*v
		next = *v
	})
	w, h := 0, 0
	if next {
		w, h = 900, 640
	}
	if m.Hooks.SetMinimumSize != nil {
		m.Hooks.SetMinimumSize(w, h)
	}
	m.LastAction.Set(fmt.Sprintf("Minimum size: %dx%d", w, h))
}

// --- Isolated Ed25519-signed mock updater.Source (zero real HTTP) ---

type mockManifestPayload struct {
	Schema      int               `json:"schema"`
	Target      string            `json:"target"`
	Channel     string            `json:"channel,omitempty"`
	Version     string            `json:"version"`
	Sequence    uint64            `json:"sequence,omitempty"`
	Date        string            `json:"date,omitempty"`
	Notes       string            `json:"notes,omitempty"`
	NotesByLang map[string]string `json:"notesByLang,omitempty"`
	Artifact    struct {
		URL    string `json:"url"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"artifact"`
}

type mockSignedEnvelope struct {
	V          int    `json:"v"`
	Payload    []byte `json:"payload"`
	Signatures []struct {
		KeyID string `json:"kid"`
		Sig   string `json:"sig"`
	} `json:"signatures"`
}

type mockUpdateSource struct {
	mu       sync.Mutex
	signed   []byte
	etag     string
	requests int
}

func (s *mockUpdateSource) Manifest(_ context.Context, q updater.ManifestQuery) (updater.ManifestResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	if q.ETag != "" && q.ETag == s.etag {
		return updater.ManifestResult{ETag: s.etag, NotModified: true}, nil
	}
	return updater.ManifestResult{
		Body: io.NopCloser(bytes.NewReader(s.signed)),
		ETag: s.etag,
	}, nil
}

func (s *mockUpdateSource) Open(_ context.Context, _ string, _ int64) (io.ReadCloser, bool, error) {
	return nil, false, fmt.Errorf("mock source: download disabled in demo")
}

func (m *Model) setupMockUpdater() {
	tmp, err := os.MkdirTemp("", "etch-system-desktop-upd-*")
	if err != nil {
		m.UpdateStatus.Set("tempdir error: " + err.Error())
		return
	}
	m.updaterCleanup = func() { _ = os.RemoveAll(tmp) }

	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		m.UpdateStatus.Set("keygen error: " + err.Error())
		return
	}
	target := runtime.GOOS + "-" + runtime.GOARCH
	sum := sha256.Sum256([]byte("etch-demo-archive"))

	payload := mockManifestPayload{
		Schema:   2,
		Target:   target,
		Channel:  updater.DefaultChannel,
		Version:  "1.2.0",
		Sequence: 12,
		Date:     "2026-12-01T12:00:00Z",
		Notes:    "• Faster virtualized table rendering\n• Improved screen inset reporting",
		NotesByLang: map[string]string{
			"zh-Hans": "• 更快的虚拟化表格渲染\n• 改进标题栏边距报告",
			"ja":      "• 仮想テーブル描画の高速化\n• タイトルバー余白情報の改善",
		},
	}
	payload.Artifact.URL = "https://mock.local/etch-demo-1.2.0.tar.zst"
	payload.Artifact.Size = 1024
	payload.Artifact.SHA256 = hex.EncodeToString(sum[:])

	rawPayload, _ := json.Marshal(payload)
	const domain = "app-update-manifest-v2\n"
	msg := make([]byte, len(domain)+len(rawPayload))
	copy(msg, domain)
	copy(msg[len(domain):], rawPayload)

	keySum := sha256.Sum256(pub)
	env := mockSignedEnvelope{V: 2, Payload: rawPayload}
	env.Signatures = []struct {
		KeyID string `json:"kid"`
		Sig   string `json:"sig"`
	}{{
		KeyID: hex.EncodeToString(keySum[:8]),
		Sig:   base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg)),
	}}
	signed, _ := json.Marshal(env)

	src := &mockUpdateSource{signed: signed, etag: `"mock-v12"`}
	m.mockSource = src
	m.Updater = updater.New(updater.Options{
		PublicKeys:     base64.StdEncoding.EncodeToString(pub),
		Target:         target,
		DefaultChannel: updater.DefaultChannel,
		CurrentVersion: "1.0.0",
		Identifier:     "dev.etch.examples.system-desktop",
		CacheDir:       tmp,
		InstallTarget:  tmp,
		Source:         src,
	})
}

// CheckUpdates queries the isolated Ed25519-signed mock updater.Source.
func (m *Model) CheckUpdates() {
	if m.Updater == nil {
		m.UpdateStatus.Set("Updater not initialized")
		return
	}
	loc := m.LocaleTag.Peek()
	ch := m.UpdateChannel.Peek()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	up, err := m.Updater.Check(ctx, updater.CheckOptions{Channel: ch, Locale: loc})
	if err != nil {
		m.UpdateStatus.Set("Check failed: " + err.Error())
		return
	}
	var prevChecks int
	m.UpdateChecks.Update(func(v *int) {
		prevChecks = *v
		*v++
	})
	m.UpdateETagHit.Set(prevChecks > 0)
	if up == nil {
		m.UpdateStatus.Set("Already up to date")
		return
	}
	m.UpdateVersion.Set(up.Version)
	m.UpdateNotes.Set(up.NotesFor(loc))
	status := fmt.Sprintf("Verified %s (seq %d) via mock Source", up.Version, up.Sequence)
	if prevChecks > 0 {
		status += " — cached manifest reused (ETag 304)"
	}
	m.UpdateStatus.Set(status)
	m.LastAction.Set(status)
}

// --- Palette & UI ---

type palette struct {
	dark    bool
	bg      ui.Color
	surface ui.Color
	alt     ui.Color
	border  ui.Color
	fg      ui.Color
	muted   ui.Color
	accent  ui.Color
	ok      ui.Color
	warn    ui.Color
}

func resolvePalette(c *ui.Ctx, mode theme.Mode) palette {
	dark := c.Env().Dark
	switch mode {
	case theme.Dark:
		dark = true
	case theme.Light:
		dark = false
	}
	if dark {
		return palette{
			dark:    true,
			bg:      ui.Hex(0x0B1120),
			surface: ui.Hex(0x131C31),
			alt:     ui.Hex(0x1E293B),
			border:  ui.Hex(0x2D3C55),
			fg:      ui.Hex(0xF1F5F9),
			muted:   ui.Hex(0x94A3B8),
			accent:  ui.Hex(0x818CF8),
			ok:      ui.Hex(0x34D399),
			warn:    ui.Hex(0xFBBF24),
		}
	}
	return palette{
		dark:    false,
		bg:      ui.Hex(0xF1F5F9),
		surface: ui.Hex(0xFFFFFF),
		alt:     ui.Hex(0xE2E8F0),
		border:  ui.Hex(0xCBD5E1),
		fg:      ui.Hex(0x0F172A),
		muted:   ui.Hex(0x475569),
		accent:  ui.Hex(0x4F46E5),
		ok:      ui.Hex(0x059669),
		warn:    ui.Hex(0xD97706),
	}
}

func actionButton(c *ui.Ctx, p palette, label, testID string, active bool, onClick func()) {
	bg := p.alt
	fg := p.fg
	if active {
		bg = p.accent
		fg = ui.Hex(0xFFFFFF)
	}
	control.Button(c, onClick, control.ButtonOpts{Label: label, TestID: testID}).
		H(ui.Px(32)).PadXY(12, 0).Radius(6).Bg(bg).
		Border(ui.Border{Width: 1, Color: p.border}).
		Center().Body(func() {
		ui.Text(c, label, text.Style{Size: 12}).Fg(fg).NoWrap()
	})
}

func kvRow(c *ui.Ctx, p palette, k, v string) {
	ui.Row(c).W(ui.Fill).Gap(10).PadXY(0, 3).Cross(ui.AlignCenter).Body(func() {
		ui.Text(c, k, text.Style{Size: 12}).W(ui.Px(140)).Fg(p.muted).NoWrap()
		ui.Text(c, v, text.Style{Size: 12}).W(ui.Flex(1)).Fg(p.fg).Ellipsis().NoWrap()
	})
}

// Root builds the full System & Desktop Integration UI.
func Root(c *ui.Ctx, m *Model) {
	if m == nil {
		m = ui.Use(c, func() *Model { return NewModel(nil) })
	}
	mode := m.ThemeMode.Get(c)
	loc := m.LocaleTag.Get(c)
	env := c.Env()
	p := resolvePalette(c, mode)
	tr := stringsFor(loc)
	dir := ui.DirLTR
	if i18n.Direction(loc) == i18n.DirRTL {
		dir = ui.DirRTL
	}

	ui.Col(c).Size(ui.Fill, ui.Fill).Dir(dir).Bg(p.bg).PadAll(16).Gap(12).Body(func() {
		// Header bar
		ui.Row(c).W(ui.Fill).Bg(p.surface).Radius(10).PadAll(14).Gap(12).
			Border(ui.Border{Width: 1, Color: p.border}).Cross(ui.AlignCenter).Body(func() {
			ui.Col(c).W(ui.Flex(1)).Gap(2).Body(func() {
				ui.Text(c, tr.AppTitle, text.Style{Size: 18, Weight: 600}).Fg(p.fg).NoWrap()
				ui.Text(c, tr.Subtitle, text.Style{Size: 12}).Fg(p.muted).NoWrap()
			})
			badgeColor := p.accent
			modeLabel := fmt.Sprintf("Theme: %s", mode)
			if p.dark {
				modeLabel += " (Dark)"
			} else {
				modeLabel += " (Light)"
			}
			ui.Row(c).H(ui.Px(26)).PadXY(10, 0).Radius(13).Bg(badgeColor).Center().Body(func() {
				ui.Text(c, modeLabel, text.Style{Size: 11}).Fg(ui.Hex(0xFFFFFF)).NoWrap()
			})
		})

		// Global Theme & Language bar
		ui.Row(c).W(ui.Fill).Bg(p.surface).Radius(8).PadXY(12, 8).Gap(16).
			Border(ui.Border{Width: 1, Color: p.border}).Cross(ui.AlignCenter).Body(func() {
			ui.Row(c).Gap(6).Cross(ui.AlignCenter).Body(func() {
				ui.Text(c, tr.ThemeLabel+":", text.Style{Size: 12}).Fg(p.muted).NoWrap()
				for _, tm := range []theme.Mode{theme.System, theme.Light, theme.Dark} {
					label := string(tm)
					actionButton(c, p, label, "theme-"+label, mode == tm, func() { m.SetThemeMode(tm) })
				}
			})
			ui.Spacer(c)
			ui.Row(c).Gap(6).Cross(ui.AlignCenter).Body(func() {
				ui.Text(c, tr.LanguageLabel+":", text.Style{Size: 12}).Fg(p.muted).NoWrap()
				for _, tag := range supportedLocales {
					actionButton(c, p, i18n.Autonym(tag), "lang-"+tag, loc == tag, func() { m.SetLocale(tag) })
				}
			})
		})

		// Main tabbed sections
		nav.Tabs(c, m.Section, allSections, func(c *ui.Ctx, api nav.TabsAPI[Section]) {
			api.TabList(c, func(render func(func(*ui.Ctx, ui.Handle, Section, nav.TabState))) {
				render(func(c *ui.Ctx, h ui.Handle, item Section, st nav.TabState) {
					tabBg := p.surface
					tabFg := p.fg
					if st.Selected {
						tabBg = p.accent
						tabFg = ui.Hex(0xFFFFFF)
					}
					h.H(ui.Px(34)).PadXY(14, 0).Radius(7).Bg(tabBg).
						Border(ui.Border{Width: 1, Color: p.border}).
						TestID("tab-" + string(item)).
						Center().Body(func() {
						ui.Text(c, string(item), text.Style{Size: 12}).Fg(tabFg).NoWrap()
					})
				})
			}).Gap(8)

			api.Panel(c, SectionOverview, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
				h.W(ui.Fill).H(ui.Flex(1)).Bg(p.surface).Radius(10).PadAll(16).
					Border(ui.Border{Width: 1, Color: p.border}).Body(func() {
					renderOverview(c, m, p, tr, env)
				})
			})
			api.Panel(c, SectionPaths, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
				h.W(ui.Fill).H(ui.Flex(1)).Bg(p.surface).Radius(10).PadAll(16).
					Border(ui.Border{Width: 1, Color: p.border}).Body(func() {
					renderPaths(c, m, p, tr)
				})
			})
			api.Panel(c, SectionActions, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
				h.W(ui.Fill).H(ui.Flex(1)).Bg(p.surface).Radius(10).PadAll(16).
					Border(ui.Border{Width: 1, Color: p.border}).Body(func() {
					renderActions(c, m, p, tr)
				})
			})
			api.Panel(c, SectionSpelling, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
				h.W(ui.Fill).H(ui.Flex(1)).Bg(p.surface).Radius(10).PadAll(16).
					Border(ui.Border{Width: 1, Color: p.border}).Body(func() {
					renderSpelling(c, m, p, tr)
				})
			})
			api.Panel(c, SectionUpdater, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
				h.W(ui.Fill).H(ui.Flex(1)).Bg(p.surface).Radius(10).PadAll(16).
					Border(ui.Border{Width: 1, Color: p.border}).Body(func() {
					renderUpdater(c, m, p, tr)
				})
			})
		}, nav.TabsOpts[Section]{Label: "System Integration Sections"})

		// Status bar
		ui.Row(c).W(ui.Fill).H(ui.Px(30)).Bg(p.surface).Radius(6).PadXY(12, 0).Gap(12).
			Border(ui.Border{Width: 1, Color: p.border}).Cross(ui.AlignCenter).Body(func() {
			ui.Text(c, m.LastAction.Get(c), text.Style{Size: 12}).W(ui.Flex(1)).Fg(p.fg).TestID("status-bar").Ellipsis().NoWrap()
			ui.Text(c, fmt.Sprintf("AppMenu:%v  WinMenu:%v", menu.AppMenuSupported(), menu.WindowMenuSupported()),
				text.Style{Size: 11}).Fg(p.muted).NoWrap()
		})
	})
}

func renderOverview(c *ui.Ctx, m *Model, p palette, tr localizedStrings, env ui.Env) {
	sysDark := false
	if m.Hooks.SystemIsDark != nil {
		sysDark = m.Hooks.SystemIsDark()
	}
	var btns theme.ButtonLayout
	if m.Hooks.WindowButtons != nil {
		btns = m.Hooks.WindowButtons()
	}
	var displays []etch.Display
	if m.Hooks.Displays != nil {
		displays = m.Hooks.Displays()
	}
	fs := m.Fullscreen.Get(c)
	mx := m.Maximized.Get(c)
	minOn := m.EnforceMin.Get(c)

	ui.Col(c).Fill().Gap(14).Body(func() {
		ui.Text(c, tr.WindowTitle, text.Style{Size: 14, Weight: 600}).Fg(p.fg).NoWrap()
		kvRow(c, p, "OS Dark Mode", fmt.Sprintf("%v", sysDark))
		kvRow(c, p, "Scale / HighContrast", fmt.Sprintf("%.2fx / %v (TextScale %.2f)", env.Scale, env.Preferences.HighContrast, env.Preferences.TextScale))
		kvRow(c, p, "TitleBar Insets", fmt.Sprintf("H=%d  L=%d  R=%d  B=%d", env.TitleBar.Height, env.TitleBar.Left, env.TitleBar.Right, env.TitleBar.Bottom))
		kvRow(c, p, "Button Layout", fmt.Sprintf("Start=%v  End=%v", btns.Start, btns.End))
		kvRow(c, p, "Menu Log", m.MenuLog.Get(c))

		ui.Row(c).Gap(8).Body(func() {
			actionButton(c, p, tr.Fullscreen, "btn-fullscreen", fs, m.ToggleFullscreen)
			actionButton(c, p, tr.Maximize, "btn-maximize", mx, m.ToggleMaximize)
			actionButton(c, p, tr.MinSize, "btn-minsize", minOn, m.ToggleMinSize)
		})

		ui.Box(c).W(ui.Fill).H(ui.Px(1)).Bg(p.border)
		ui.Text(c, tr.DisplaysTitle, text.Style{Size: 14, Weight: 600}).Fg(p.fg).NoWrap()
		if len(displays) == 0 {
			ui.Text(c, "No displays reported (headless mode).", text.Style{Size: 12}).Fg(p.muted).NoWrap()
		} else {
			for _, d := range displays {
				kvRow(c, p,
					fmt.Sprintf("%s (primary=%v)", d.Label, d.Primary),
					fmt.Sprintf("%dx%d @ %.2fx  work=%dx%d", d.Bounds.Width, d.Bounds.Height, d.ScaleFactor, d.WorkArea.Width, d.WorkArea.Height),
				)
			}
		}
	})
}

func renderPaths(c *ui.Ctx, m *Model, p palette, tr localizedStrings) {
	ui.Col(c).Fill().Gap(8).Body(func() {
		ui.Text(c, tr.PathsTitle, text.Style{Size: 14, Weight: 600}).Fg(p.fg).NoWrap()
		ui.Col(c).W(ui.Fill).H(ui.Flex(1)).Clip(ui.ClipRect).Scroll(ui.ScrollOpts{Axes: ui.ScrollVertical}).Body(func() {
			ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(4).Body(func() {
				for _, entry := range m.Paths {
					val := entry.Value
					if entry.Err != "" {
						val = "error: " + entry.Err
					}
					kvRow(c, p, string(entry.Name), val)
				}
			})
		})
	})
}

func renderActions(c *ui.Ctx, m *Model, p palette, tr localizedStrings) {
	ui.Col(c).Fill().Gap(12).Body(func() {
		ui.Text(c, tr.ActionsTitle, text.Style{Size: 14, Weight: 600}).Fg(p.fg).NoWrap()
		ui.Text(c, "sys/dialog & sys/shell buttons route through DesktopHooks so headless tests inject mocks.", text.Style{Size: 12}).Fg(p.muted).NoWrap()
		ui.Row(c).Gap(8).Body(func() {
			actionButton(c, p, tr.OpenFile, "btn-open-dialog", false, m.TriggerOpenDialog)
			actionButton(c, p, tr.SaveFile, "btn-save-dialog", false, m.TriggerSaveDialog)
			actionButton(c, p, tr.ShowMessage, "btn-msg-dialog", false, m.TriggerMessageDialog)
		})
		ui.Row(c).Gap(8).Body(func() {
			actionButton(c, p, tr.OpenURL, "btn-open-url", false, m.TriggerOpenURL)
			actionButton(c, p, tr.RevealPath, "btn-reveal-path", false, m.TriggerRevealUserData)
			actionButton(c, p, tr.SingleInst, "btn-single-inst", false, m.TriggerSingleInstance)
		})
		ui.Box(c).W(ui.Fill).H(ui.Px(1)).Bg(p.border)
		ui.Text(c, "Last Result", text.Style{Size: 12, Weight: 600}).Fg(p.muted).NoWrap()
		ui.Text(c, m.LastAction.Get(c), text.Style{Size: 13}).Fg(p.fg)
	})
}

func renderSpelling(c *ui.Ctx, m *Model, p palette, tr localizedStrings) {
	avail := m.SpellAvail.Get(c)
	issues := m.SpellIssues.Get(c)
	guesses := m.SpellFirst.Get(c)
	txt := m.SpellText.Get(c)

	ui.Col(c).Fill().Gap(10).Body(func() {
		ui.Text(c, tr.SpellTitle, text.Style{Size: 14, Weight: 600}).Fg(p.fg).NoWrap()
		availText := "Unavailable on this platform/backend (safe no-op)"
		availColor := p.warn
		if avail {
			availText = "Available (native spell checker active)"
			availColor = p.ok
		}
		ui.Text(c, availText, text.Style{Size: 12}).Fg(availColor).NoWrap()
		ui.Row(c).W(ui.Fill).Gap(8).Cross(ui.AlignCenter).Body(func() {
			edit.TextInput(c, m.SpellText, edit.TextInputOpts{
				Label:  "Text to spell check",
				TestID: "spell-input",
				OnChange: func(_ string) {
					m.RunSpellCheck()
				},
			}).W(ui.Flex(1)).H(ui.Px(34)).Bg(p.bg).Radius(6).PadXY(10, 0).
				Border(ui.Border{Width: 1, Color: p.border})
			actionButton(c, p, "Check", "btn-spell-check", true, m.RunSpellCheck)
		})
		if len(issues) == 0 {
			ui.Text(c, "No spelling issues reported.", text.Style{Size: 12}).Fg(p.muted).NoWrap()
		} else {
			for _, iss := range issues {
				word := ""
				if iss.From >= 0 && iss.To <= len(txt) && iss.From <= iss.To {
					word = txt[iss.From:iss.To]
				}
				kind := "spelling"
				if iss.Grammar {
					kind = "grammar"
				}
				kvRow(c, p, fmt.Sprintf("%s [%d:%d]", kind, iss.From, iss.To), fmt.Sprintf("%q %s", word, iss.Description))
			}
			if len(guesses) > 0 {
				kvRow(c, p, "Suggestions", strings.Join(guesses, ", "))
			}
		}
	})
}

func renderUpdater(c *ui.Ctx, m *Model, p palette, tr localizedStrings) {
	status := m.UpdateStatus.Get(c)
	notes := m.UpdateNotes.Get(c)
	checks := m.UpdateChecks.Get(c)
	etagHit := m.UpdateETagHit.Get(c)
	availStr := "uninitialized"
	targetStr := runtime.GOOS + "-" + runtime.GOARCH
	curVer := "1.0.0"
	if m.Updater != nil {
		availStr = m.Updater.Availability().String()
		targetStr = m.Updater.Target()
		curVer = m.Updater.CurrentVersion()
	}

	ui.Col(c).Fill().Gap(10).Body(func() {
		ui.Text(c, tr.UpdaterTitle, text.Style{Size: 14, Weight: 600}).Fg(p.fg).NoWrap()
		kvRow(c, p, "Availability", availStr)
		kvRow(c, p, "Target / Current", fmt.Sprintf("%s / %s", targetStr, curVer))
		kvRow(c, p, "Channel", m.UpdateChannel.Get(c))
		kvRow(c, p, "Checks / ETag 304", fmt.Sprintf("%d (last hit 304: %v)", checks, etagHit))
		kvRow(c, p, "Status", status)

		ui.Row(c).Gap(8).Body(func() {
			actionButton(c, p, tr.CheckUpdates, "btn-check-updates", true, m.CheckUpdates)
			actionButton(c, p, "Channel: release", "btn-ch-release", m.UpdateChannel.Peek() == updater.DefaultChannel, func() {
				m.UpdateChannel.Set(updater.DefaultChannel)
				if m.Updater != nil {
					m.Updater.SetChannel(updater.DefaultChannel)
				}
			})
			actionButton(c, p, "Channel: prerelease", "btn-ch-pre", m.UpdateChannel.Peek() == updater.PrereleaseChannel, func() {
				m.UpdateChannel.Set(updater.PrereleaseChannel)
				if m.Updater != nil {
					m.Updater.SetChannel(updater.PrereleaseChannel)
				}
			})
		})

		if notes != "" {
			ui.Box(c).W(ui.Fill).Bg(p.bg).Radius(8).PadAll(10).Border(ui.Border{Width: 1, Color: p.border}).Body(func() {
				ui.Col(c).W(ui.Fill).Gap(4).Body(func() {
					ui.Text(c, fmt.Sprintf("Release Notes (%s)", m.UpdateVersion.Get(c)), text.Style{Size: 12, Weight: 600}).Fg(p.fg).NoWrap()
					ui.Text(c, notes, text.Style{Size: 12}).Fg(p.muted)
				})
			})
		}
	})
}
