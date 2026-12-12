package spelling

import (
	"slices"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/os/stub"
)

type fakeSpelling struct {
	learned    map[string]bool
	auto       bool
	inline     bool
	prediction string
}

func (f *fakeSpelling) CheckText(text string, grammar bool) []driver.TextIssue {
	var out []driver.TextIssue
	if text == "teh cat" && !f.learned["teh"] {
		out = append(out, driver.TextIssue{From: 0, To: 3})
	}
	if grammar {
		out = append(out, driver.TextIssue{From: 0, To: len(text), Grammar: true, Description: "test grammar"})
	}
	return out
}

func (f *fakeSpelling) Guesses(text string, from, to int) []string {
	if text[from:to] == "teh" {
		return []string{"the", "tea"}
	}
	return nil
}

func (f *fakeSpelling) Correction(text string, from, to int) string {
	if text[from:to] == "teh" {
		return "the"
	}
	return ""
}

func (f *fakeSpelling) LearnWord(word string)           { f.learned[word] = true }
func (f *fakeSpelling) UnlearnWord(word string)         { delete(f.learned, word) }
func (f *fakeSpelling) HasLearnedWord(word string) bool { return f.learned[word] }
func (f *fakeSpelling) CorrectsAutomatically() bool     { return f.auto }
func (f *fakeSpelling) PredictsInline() bool            { return f.inline }
func (f *fakeSpelling) Predict(text string, at int, cb func(string)) {
	cb(f.prediction)
}

type fakeSpellingBackend struct {
	stub.Backend
	sp driver.Spelling
}

func (b *fakeSpellingBackend) Spelling() driver.Spelling { return b.sp }

func withBackend(t *testing.T, b driver.Backend) {
	t.Helper()
	prev := host.Backend
	host.Backend = func() driver.Backend { return b }
	t.Cleanup(func() { host.Backend = prev })
}

func TestSpellingUnavailableGraceful(t *testing.T) {
	withBackend(t, stub.New())

	if Available() {
		t.Fatal("expected Available() == false for stub backend")
	}
	if got := Check("teh cat", true); got != nil {
		t.Fatalf("expected nil Check, got %+v", got)
	}
	if got := Guesses("teh", 0, 3); got != nil {
		t.Fatalf("expected nil Guesses, got %v", got)
	}
	if got := Correction("teh", 0, 3); got != "" {
		t.Fatalf("expected empty Correction, got %q", got)
	}
	LearnWord("foo")
	UnlearnWord("foo")
	if HasLearnedWord("foo") || CorrectsAutomatically() || PredictsInline() {
		t.Fatal("expected false flags when unavailable")
	}
	gotPred := "unset"
	Predict("hello", 5, func(s string) { gotPred = s })
	if gotPred != "" {
		t.Fatalf("expected empty prediction when unavailable, got %q", gotPred)
	}
}

func TestSpellingWithProvider(t *testing.T) {
	fs := &fakeSpelling{
		learned:    map[string]bool{},
		auto:       true,
		inline:     true,
		prediction: " world",
	}
	withBackend(t, &fakeSpellingBackend{sp: fs})

	if !Available() {
		t.Fatal("expected Available() == true")
	}
	issues := Check("teh cat", true)
	if len(issues) != 2 || issues[0] != (Issue{From: 0, To: 3}) || !issues[1].Grammar || issues[1].Description != "test grammar" {
		t.Fatalf("unexpected Check issues: %+v", issues)
	}
	if got := Guesses("teh cat", 0, 3); !slices.Equal(got, []string{"the", "tea"}) {
		t.Fatalf("unexpected Guesses: %v", got)
	}
	if got := Correction("teh cat", 0, 3); got != "the" {
		t.Fatalf("unexpected Correction: %q", got)
	}
	if !CorrectsAutomatically() || !PredictsInline() {
		t.Fatal("expected auto/inline flags true")
	}
	LearnWord("teh")
	if !HasLearnedWord("teh") {
		t.Fatal("expected HasLearnedWord(teh) == true")
	}
	if issues := Check("teh cat", false); len(issues) != 0 {
		t.Fatalf("expected learned word to clear issue, got %+v", issues)
	}
	UnlearnWord("teh")
	if HasLearnedWord("teh") {
		t.Fatal("expected HasLearnedWord(teh) == false after UnlearnWord")
	}
	var pred string
	Predict("hello", 5, func(s string) { pred = s })
	if pred != " world" {
		t.Fatalf("unexpected prediction: %q", pred)
	}
}

func TestSpellingDispatchesToMainThreadAndChecksNeedsApp(t *testing.T) {
	fs := &fakeSpelling{
		learned:    map[string]bool{},
		auto:       true,
		inline:     true,
		prediction: "!",
	}
	withBackend(t, &fakeSpellingBackend{sp: fs})

	prevNeedsApp := host.NeedsApp
	prevIsMain := host.IsMainThread
	prevOnMain := host.OnMain
	t.Cleanup(func() {
		host.NeedsApp = prevNeedsApp
		host.IsMainThread = prevIsMain
		host.OnMain = prevOnMain
	})

	var needsCalls []string
	var mainDispatches int
	host.NeedsApp = func(call string) { needsCalls = append(needsCalls, call) }
	host.IsMainThread = func() bool { return false }
	host.OnMain = func(fn func()) {
		mainDispatches++
		fn()
	}

	if !Available() {
		t.Fatal("expected Available() == true")
	}
	if len(needsCalls) != 0 || mainDispatches != 0 {
		t.Fatalf("Available() should not require NeedsApp/OnMain, got needs=%d main=%d", len(needsCalls), mainDispatches)
	}
	_ = Check("teh cat", true)
	_ = Guesses("teh cat", 0, 3)
	_ = Correction("teh cat", 0, 3)
	LearnWord("teh")
	_ = HasLearnedWord("teh")
	UnlearnWord("teh")
	_ = CorrectsAutomatically()
	_ = PredictsInline()
	Predict("hi", 2, func(string) {})

	if len(needsCalls) != 9 {
		t.Fatalf("NeedsApp called %d times (%v), want 9", len(needsCalls), needsCalls)
	}
	if mainDispatches != 9 {
		t.Fatalf("OnMain called %d times, want 9", mainDispatches)
	}
}
