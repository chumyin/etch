package etch

import (
	"testing"
	"time"
)

func TestLocaleHelpers(t *testing.T) {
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
