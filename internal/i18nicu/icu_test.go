package i18nicu

import (
	"strings"
	"testing"
)

func TestParseMessageAndTrimPluralBranches(t *testing.T) {
	t.Parallel()
	pm, err := ParseMessage("{count, plural, =0 {No words} one {# word} other {{total} words}}")
	if err != nil {
		t.Fatalf("ParseMessage plural: %v", err)
	}
	if len(pm.Args) != 2 || pm.Args[0].Name != "count" || pm.Args[0].Type != ArgInt || pm.Args[1].Name != "total" || pm.Args[1].Type != ArgString {
		t.Fatalf("unexpected plural args: %+v", pm.Args)
	}

	trimmed, err := TrimPluralBranches("{count, plural, =0 {Zero} one {# item} other {# items}}", "zh-Hans")
	if err != nil {
		t.Fatalf("TrimPluralBranches: %v", err)
	}
	if strings.Contains(trimmed, "one {") || !strings.Contains(trimmed, "=0 {Zero}") || !strings.Contains(trimmed, "other {# items}") {
		t.Fatalf("unexpected TrimPluralBranches output: %q", trimmed)
	}

	// Apostrophe inside English contractions must not swallow following placeholders.
	if _, err := ParseMessage("{count, plural, one {1 file couldn't be loaded.} other {{count} files couldn't be loaded.}}"); err != nil {
		t.Fatalf("apostrophe in contraction failed: %v", err)
	}
	// '#' outside plural is literal.
	if tagMsg, err := ParseMessage("Create #{tag}"); err != nil || len(tagMsg.Nodes) != 2 || tagMsg.Nodes[0].Text != "Create #" {
		t.Fatalf("literal # outside plural failed: %+v, err=%v", tagMsg, err)
	}
}
