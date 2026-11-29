package l10n

import "testing"

func TestIn(t *testing.T) {
	if got := In("en").Cancel(); got != "Cancel" {
		t.Fatalf("en Cancel = %q", got)
	}
	if got := In("ja-JP").MenuQuitApp("Etch"); got != "Etchを終了" {
		t.Fatalf("ja MenuQuitApp = %q", got)
	}
	if got := In("zh-TW").Ok(); got != "好" {
		t.Fatalf("zh-TW Ok = %q", got)
	}
	if got := In("zh_CN").MenuSave(); got != "保存" {
		t.Fatalf("zh_CN MenuSave = %q", got)
	}
	if got := In("fr").Cancel(); got != "Cancel" {
		t.Fatalf("fallback Cancel = %q", got)
	}
}
