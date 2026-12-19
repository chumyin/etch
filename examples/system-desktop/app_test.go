package main

import (
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/sys/dialog"
	"github.com/ekesti/etch/sys/spelling"
	"github.com/ekesti/etch/sys/theme"
	"github.com/ekesti/etch/sys/updater"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func mockHooks(recorded *[]string) DesktopHooks {
	curTheme := theme.System
	curLocale := "en"
	return DesktopHooks{
		SetThemeSource: func(m theme.Mode) {
			curTheme = m
			*recorded = append(*recorded, "theme:"+string(m))
		},
		GetThemeSource: func() theme.Mode { return curTheme },
		SystemIsDark:   func() bool { return true },
		WindowButtons: func() theme.ButtonLayout {
			return theme.ButtonLayout{Start: []theme.WindowButton{theme.WindowButtonClose, theme.WindowButtonMinimize, theme.WindowButtonMaximize}}
		},
		SetLocale: func(tag string) error {
			curLocale = tag
			*recorded = append(*recorded, "locale:"+tag)
			return nil
		},
		GetLocale: func() string { return curLocale },
		OpenDialog: func(opts dialog.OpenOptions) ([]string, error) {
			*recorded = append(*recorded, "dialog:open:"+opts.Title)
			return []string{"/mock/notes.md"}, nil
		},
		SaveDialog: func(opts dialog.SaveOptions) (string, error) {
			*recorded = append(*recorded, "dialog:save:"+opts.DefaultPath)
			return "/mock/export.txt", nil
		},
		MessageDialog: func(opts dialog.MessageOptions) (dialog.MessageResult, error) {
			*recorded = append(*recorded, "dialog:msg:"+opts.Title)
			return dialog.MessageResult{Button: 0, CheckboxChecked: true}, nil
		},
		OpenExternal: func(url string) error {
			*recorded = append(*recorded, "shell:url:"+url)
			return nil
		},
		ShowItemInFolder: func(path string) error {
			*recorded = append(*recorded, "shell:reveal:"+path)
			return nil
		},
		CheckSingleInst: func() (bool, error) {
			*recorded = append(*recorded, "shell:single")
			return true, nil
		},
		SpellingAvailable: func() bool { return true },
		SpellingCheck: func(text string, _ bool) []spelling.Issue {
			idx := strings.Index(text, "nativly")
			if idx < 0 {
				return nil
			}
			return []spelling.Issue{{From: idx, To: idx + len("nativly"), Description: "Misspelled"}}
		},
		SpellingGuesses: func(text string, from, to int) []string {
			if from >= 0 && to <= len(text) && text[from:to] == "nativly" {
				return []string{"natively"}
			}
			return nil
		},
		Displays: func() []etch.Display {
			return []etch.Display{{
				ID:          1,
				Label:       "Mock Retina Display",
				Bounds:      etch.Rectangle{Width: 1728, Height: 1117},
				WorkArea:    etch.Rectangle{Y: 32, Width: 1728, Height: 1030},
				ScaleFactor: 2.0,
				Primary:     true,
			}}
		},
		SetMinimumSize: func(w, h int) {
			*recorded = append(*recorded, "win:minsize")
		},
	}
}

func TestSystemDesktopAllSectionsAndMockHooks(t *testing.T) {
	var recorded []string
	h := mockHooks(&recorded)
	m := NewModel(&h)
	defer m.Close()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   960,
		Height:  640,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	for range 3 {
		tv.StepFrame(16 * time.Millisecond)
	}

	// Verify menu definition compiles and exposes expected IDs.
	appMenu := BuildAppMenu(m)
	if appMenu.ItemByID("file.open") == nil || appMenu.ItemByID("view.updates") == nil {
		t.Fatal("expected file.open and view.updates in app menu")
	}

	// Theme & locale overrides through UI clicks.
	tv.ClickTestID(t, "theme-dark")
	if m.ThemeMode.Peek() != theme.Dark {
		t.Fatalf("ThemeMode = %q, want dark", m.ThemeMode.Peek())
	}
	tv.ClickTestID(t, "lang-ja")
	if m.LocaleTag.Peek() != "ja" {
		t.Fatalf("LocaleTag = %q, want ja", m.LocaleTag.Peek())
	}

	// Overview window state toggles.
	tv.ClickTestID(t, "btn-fullscreen")
	if !m.Fullscreen.Peek() {
		t.Fatal("expected Fullscreen to toggle true")
	}
	tv.ClickTestID(t, "btn-maximize")
	if !m.Maximized.Peek() {
		t.Fatal("expected Maximized to toggle true")
	}
	tv.ClickTestID(t, "btn-minsize")
	if !m.EnforceMin.Peek() {
		t.Fatal("expected EnforceMin to toggle true")
	}

	// Dialogs & Shell actions (all mocked, zero real OS calls).
	tv.ClickTestID(t, "tab-"+string(SectionActions))
	tv.StepFrame(16 * time.Millisecond)
	tv.ClickTestID(t, "btn-open-dialog")
	tv.ClickTestID(t, "btn-save-dialog")
	tv.ClickTestID(t, "btn-msg-dialog")
	tv.ClickTestID(t, "btn-open-url")
	tv.ClickTestID(t, "btn-reveal-path")
	tv.ClickTestID(t, "btn-single-inst")

	// Spelling tab should show mocked misspelling & guess.
	tv.ClickTestID(t, "tab-"+string(SectionSpelling))
	tv.StepFrame(16 * time.Millisecond)
	if got := m.SpellIssues.Peek(); len(got) != 1 {
		t.Fatalf("SpellIssues len = %d, want 1", len(got))
	}
	if guesses := m.SpellFirst.Peek(); len(guesses) != 1 || guesses[0] != "natively" {
		t.Fatalf("SpellFirst = %v, want [natively]", guesses)
	}

	// Paths tab renders cleanly.
	tv.ClickTestID(t, "tab-"+string(SectionPaths))
	tv.StepFrame(16 * time.Millisecond)
	if len(m.Paths) == 0 {
		t.Fatal("expected populated sys/paths entries")
	}

	// Isolated Ed25519-signed mock updater: first check verifies signature, second hits ETag 304.
	tv.ClickTestID(t, "tab-"+string(SectionUpdater))
	tv.StepFrame(16 * time.Millisecond)
	if m.Updater == nil || m.Updater.Availability() != updater.Available {
		t.Fatalf("expected isolated mock updater Available, got %v", m.Updater)
	}
	tv.ClickTestID(t, "btn-check-updates")
	if m.UpdateVersion.Peek() != "1.2.0" {
		t.Fatalf("UpdateVersion = %q, want 1.2.0 (status=%q)", m.UpdateVersion.Peek(), m.UpdateStatus.Peek())
	}
	if !strings.Contains(m.UpdateNotes.Peek(), "仮想テーブル") {
		t.Fatalf("expected localized ja release notes, got %q", m.UpdateNotes.Peek())
	}
	tv.ClickTestID(t, "btn-check-updates")
	if !m.UpdateETagHit.Peek() {
		t.Fatal("expected second check to reuse cached manifest via ETag 304")
	}

	// Confirm mock hooks were invoked instead of real OS dialogs/browsers.
	joined := strings.Join(recorded, ",")
	for _, want := range []string{"theme:dark", "locale:ja", "dialog:open:", "dialog:save:", "dialog:msg:", "shell:url:", "shell:reveal:", "shell:single", "win:minsize"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected hook call %q in %v", want, recorded)
		}
	}
}
