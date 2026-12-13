package locale

import (
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/testutil"
)

func TestLocaleHelpers(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"":              "",
		"C":             "",
		"POSIX":         "",
		"  en_us.UTF-8": "en-US",
		"iw":            "he",
		"in_id":         "id-ID",
		"zh_hans_cn":    "zh-Hans-CN",
		"en-xa":         "en-XA",
		"ar-xb":         "ar-XB",
		"123":           "",
	} {
		if got := normalizeLocale(in); got != want {
			t.Errorf("normalizeLocale(%q) = %q, want %q", in, got, want)
		}
	}

	if got := regionLocale("en_US@rg=gbzzzz"); got != "en-GB" {
		t.Errorf("regionLocale(en_US@rg=gbzzzz) = %q, want en-GB", got)
	}
	if got := regionCode("en-AU"); got != "AU" {
		t.Errorf("regionCode(en-AU) = %q, want AU", got)
	}

	if !isRTLLocale("ar") || !isRTLLocale("he-IL") || !isRTLLocale("ku-Arab") || !isRTLLocale("ar-XB") {
		t.Error("expected RTL locales to report true")
	}
	if isRTLLocale("en-US") || isRTLLocale("ku-Latn") || isRTLLocale("ar-Latn") {
		t.Error("expected LTR locales to report false")
	}

	if got := matchLocale([]string{"zh-TW", "en-US"}, []string{"en", "zh-Hans", "zh-Hant"}); got != "zh-Hant" {
		t.Errorf("matchLocale(zh-TW) = %q, want zh-Hant", got)
	}
	if got := matchLocale([]string{"zh-CN"}, []string{"en", "zh-Hans", "zh-Hant"}); got != "zh-Hans" {
		t.Errorf("matchLocale(zh-CN) = %q, want zh-Hans", got)
	}
	if got := matchLocale([]string{"ja-JP"}, []string{"en", "de"}); got != "" {
		t.Errorf("matchLocale(ja-JP against en/de) = %q, want empty", got)
	}

	if defaultFirstWeekday("en-US") != time.Sunday || defaultFirstWeekday("de-DE") != time.Monday {
		t.Error("unexpected defaultFirstWeekday")
	}
	if defaultHourCycle("en-US") != 12 || defaultHourCycle("de-DE") != 24 {
		t.Error("unexpected defaultHourCycle")
	}
}

func TestLocaleSelectionAndListeners(t *testing.T) {
	dir := t.TempDir()
	origAppPath := host.AppPath
	host.AppPath = func(name string) (string, error) {
		if name == host.PathUserData {
			return dir, nil
		}
		return dir, nil
	}
	t.Cleanup(func() {
		_ = SetLocale("")
		_ = SetLanguages("en")
		_ = ChosenLocale()
		host.AppPath = origAppPath
	})

	if err := SetLanguages("en", "ja", "ar"); err != nil {
		t.Fatalf("SetLanguages: %v", err)
	}
	if err := SetLanguages("invalid%%%tag"); err == nil {
		t.Fatal("expected error for invalid SetLanguages tag")
	}
	if err := SetLocale("invalid%%%tag"); err == nil {
		t.Fatal("expected error for invalid SetLocale tag")
	}
	if got := Languages(); !slices.Equal(got, []string{"en", "ja", "ar"}) {
		t.Fatalf("Languages = %v", got)
	}

	gotCh := make(chan string, 4)
	off := OnLocaleChanged(func(loc string) { gotCh <- loc })
	defer off()

	if err := SetLocale("ja"); err != nil {
		t.Fatalf("SetLocale(ja): %v", err)
	}
	if got := testutil.For(t, "OnLocaleChanged(ja)", gotCh); got != "ja" {
		t.Errorf("OnLocaleChanged = %q, want ja", got)
	}
	if Locale() != "ja" || ChosenLocale() != "ja" || IsRTL() {
		t.Errorf("Locale=%q ChosenLocale=%q IsRTL=%v", Locale(), ChosenLocale(), IsRTL())
	}
	if got := driver.CurrentTexts().Cancel; got != "キャンセル" {
		t.Errorf("driver.CurrentTexts().Cancel = %q, want キャンセル", got)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "locale")); err != nil || string(data) != "ja\n" {
		t.Errorf("saved locale file = (%q, %v)", data, err)
	}

	if err := SetLocale("ar"); err != nil {
		t.Fatalf("SetLocale(ar): %v", err)
	}
	if got := testutil.For(t, "OnLocaleChanged(ar)", gotCh); got != "ar" {
		t.Errorf("OnLocaleChanged = %q, want ar", got)
	}
	if !IsRTL() {
		t.Error("IsRTL() = false for ar")
	}

	t.Setenv("ETCH_DIRECTION", "ltr")
	if IsRTL() {
		t.Error("ETCH_DIRECTION=ltr did not override IsRTL")
	}

	_ = ChosenLocale()
	var refreshed atomic.Int32
	origRefresh := host.RefreshMenus
	host.RefreshMenus = func() { refreshed.Add(1) }
	t.Cleanup(func() {
		_ = ChosenLocale()
		host.RefreshMenus = origRefresh
	})

	if err := SetLocale(""); err != nil {
		t.Fatalf("SetLocale(\"\"): %v", err)
	}
	if got := testutil.For(t, "OnLocaleChanged(\"\")", gotCh); got != "en" {
		t.Errorf("OnLocaleChanged = %q, want en", got)
	}
	if refreshed.Load() != 1 {
		t.Errorf("RefreshMenus called %d times, want 1", refreshed.Load())
	}
}

func TestLocaleFallbackPathWithoutHostAppPath(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	// Drain any prior async PostMain locale callbacks before mutating host.AppPath.
	_ = ChosenLocale()
	origAppPath := host.AppPath
	host.AppPath = nil
	t.Cleanup(func() {
		_ = ChosenLocale()
		host.AppPath = origAppPath
	})

	p, err := localeFilePath()
	if err != nil {
		t.Fatalf("localeFilePath: %v", err)
	}
	if filepath.Base(p) != localeFile {
		t.Errorf("localeFilePath = %q, want base %q", p, localeFile)
	}
}

func TestDevOverrideTransientAndPseudo(t *testing.T) {
	dir := t.TempDir()
	origAppPath := host.AppPath
	host.AppPath = func(string) (string, error) { return dir, nil }
	t.Cleanup(func() {
		_ = setDevOverride("")
		_ = SetLocale("")
		_ = SetLanguages("en")
		_ = ChosenLocale()
		host.AppPath = origAppPath
	})

	ch := make(chan string, 8)
	off := OnLocaleChanged(func(loc string) { ch <- loc })
	defer off()

	if err := SetLanguages("en", "ja", "zh-Hans"); err != nil {
		t.Fatalf("SetLanguages: %v", err)
	}
	if err := SetLocale("ja"); err != nil {
		t.Fatalf("SetLocale(ja): %v", err)
	}
	if got := testutil.For(t, "OnLocaleChanged(ja)", ch); got != "ja" {
		t.Fatalf("OnLocaleChanged(ja) = %q, want ja", got)
	}
	if Locale() != "ja" || ChosenLocale() != "ja" {
		t.Fatalf("initial Locale=%q ChosenLocale=%q", Locale(), ChosenLocale())
	}

	if err := setDevOverride("invalid%%%tag"); err == nil {
		t.Fatal("expected error for invalid dev override tag")
	}
	if err := setDevOverride("zh-Hans"); err != nil {
		t.Fatalf("setDevOverride(zh-Hans): %v", err)
	}
	if got := Locale(); got != "zh-Hans" {
		t.Fatalf("Locale() under dev override = %q, want zh-Hans", got)
	}
	if got := devOverride(); got != "zh-Hans" {
		t.Fatalf("devOverride() = %q, want zh-Hans", got)
	}
	if got := ChosenLocale(); got != "ja" {
		t.Fatalf("ChosenLocale() mutated by dev override: got %q, want ja", got)
	}
	if data, err := os.ReadFile(filepath.Join(dir, localeFile)); err != nil || string(data) != "ja\n" {
		t.Fatalf("saved locale overwritten by dev override: (%q, %v)", data, err)
	}

	if err := setDevOverride("ar-XB"); err != nil {
		t.Fatalf("setDevOverride(ar-XB): %v", err)
	}
	if Locale() != "ar-XB" || !IsRTL() {
		t.Fatalf("ar-XB: Locale=%q IsRTL=%v", Locale(), IsRTL())
	}

	if err := setDevOverride(""); err != nil {
		t.Fatalf("setDevOverride(\"\"): %v", err)
	}
	if Locale() != "ja" || devOverride() != "" || IsRTL() {
		t.Fatalf("after reset: Locale=%q devOverride=%q IsRTL=%v", Locale(), devOverride(), IsRTL())
	}
}
