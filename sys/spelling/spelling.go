// Package spelling exposes the operating system's spellchecker, grammar
// checker, user dictionary, and inline text prediction engine.
//
// Platform support: native spelling is currently implemented on macOS only
// (NSSpellChecker). On Windows and Linux, Available reports false and all
// functions are safe no-ops returning zero/empty values (Check and Guesses
// return nil, Correction returns "", HasLearnedWord, CorrectsAutomatically,
// and PredictsInline return false, LearnWord and UnlearnWord do nothing, and
// Predict invokes cb("")).
package spelling

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// Issue describes a spelling or grammar issue in checked text.
// From and To are byte offsets into the checked UTF-8 string.
type Issue struct {
	From        int
	To          int
	Grammar     bool
	Description string
}

func provider() driver.Spelling {
	if host.Backend == nil {
		return nil
	}
	b := host.Backend()
	if b == nil {
		return nil
	}
	sp, ok := b.(driver.SpellingProvider)
	if !ok {
		return nil
	}
	return sp.Spelling()
}

func runOnMain(call string, fn func()) {
	if host.NeedsApp != nil {
		host.NeedsApp(call)
	}
	if host.OnMain != nil {
		host.OnMain(fn)
		return
	}
	fn()
}

func runOnMainValue[T any](call string, fn func() T) T {
	if host.NeedsApp != nil {
		host.NeedsApp(call)
	}
	if host.OnMain != nil && host.IsMainThread != nil {
		return host.OnMainValue(fn)
	}
	return fn()
}

// Available reports whether the active OS backend supports native spelling
// (currently true on macOS and false on Windows and Linux).
// It is safe to call before App.Run and from any goroutine.
func Available() bool { return provider() != nil }

// Check reports spelling issues in text and, when grammar is true, grammar
// issues as well on backends that support native grammar checking (backends
// without grammar support return spelling issues only).
func Check(text string, grammar bool) []Issue {
	return runOnMainValue("spelling.Check", func() []Issue {
		sp := provider()
		if sp == nil || text == "" {
			return nil
		}
		raw := sp.CheckText(text, grammar)
		if len(raw) == 0 {
			return nil
		}
		out := make([]Issue, len(raw))
		for i, r := range raw {
			out[i] = Issue{From: r.From, To: r.To, Grammar: r.Grammar, Description: r.Description}
		}
		return out
	})
}

// Guesses returns suggested replacements for the word at byte range [from, to)
// in text, ordered best first.
func Guesses(text string, from, to int) []string {
	return runOnMainValue("spelling.Guesses", func() []string {
		sp := provider()
		if sp == nil || from < 0 || from >= to || to > len(text) {
			return nil
		}
		return sp.Guesses(text, from, to)
	})
}

// Correction returns the checker's single automatic correction for the word at
// byte range [from, to) in text, or "" when none is offered.
func Correction(text string, from, to int) string {
	return runOnMainValue("spelling.Correction", func() string {
		sp := provider()
		if sp == nil || from < 0 || from >= to || to > len(text) {
			return ""
		}
		return sp.Correction(text, from, to)
	})
}

// LearnWord adds word to the user's shared dictionary.
func LearnWord(word string) {
	runOnMain("spelling.LearnWord", func() {
		if sp := provider(); sp != nil && word != "" {
			sp.LearnWord(word)
		}
	})
}

// UnlearnWord removes word from the user's shared dictionary.
func UnlearnWord(word string) {
	runOnMain("spelling.UnlearnWord", func() {
		if sp := provider(); sp != nil && word != "" {
			sp.UnlearnWord(word)
		}
	})
}

// HasLearnedWord reports whether word is in the user's shared dictionary.
func HasLearnedWord(word string) bool {
	return runOnMainValue("spelling.HasLearnedWord", func() bool {
		if sp := provider(); sp != nil && word != "" {
			return sp.HasLearnedWord(word)
		}
		return false
	})
}

// CorrectsAutomatically reports whether automatic spelling correction is
// enabled in system settings.
func CorrectsAutomatically() bool {
	return runOnMainValue("spelling.CorrectsAutomatically", func() bool {
		if sp := provider(); sp != nil {
			return sp.CorrectsAutomatically()
		}
		return false
	})
}

// PredictsInline reports whether inline predictive text is enabled in system
// settings.
func PredictsInline() bool {
	return runOnMainValue("spelling.PredictsInline", func() bool {
		if sp := provider(); sp != nil {
			return sp.PredictsInline()
		}
		return false
	})
}

// Predict requests inline text prediction at byte offset at in text and
// invokes cb on the main thread with the predicted suffix, or "".
func Predict(text string, at int, cb func(string)) {
	if cb == nil {
		return
	}
	runOnMain("spelling.Predict", func() {
		sp := provider()
		if sp == nil || text == "" || at < 0 || at > len(text) {
			cb("")
			return
		}
		sp.Predict(text, at, cb)
	})
}
