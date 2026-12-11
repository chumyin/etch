//go:build darwin && !ios

package darwin

import (
	"slices"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

func TestSpellingCheckAndGuesses(t *testing.T) {
	b := New()
	var prov driver.SpellingProvider = b
	sp := prov.Spelling()
	if sp == nil {
		t.Fatal("darwin.Backend.Spelling() returned nil")
	}

	const sample = "This is teh best."
	issues := sp.CheckText(sample, false)
	var found *driver.TextIssue
	for i := range issues {
		if !issues[i].Grammar && sample[issues[i].From:issues[i].To] == "teh" {
			found = &issues[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected misspelled word \"teh\" in CheckText(%q), got %+v", sample, issues)
	}
	guesses := sp.Guesses(sample, found.From, found.To)
	if len(guesses) == 0 {
		t.Fatalf("expected non-empty guesses for \"teh\"")
	}
	if !slices.Contains(guesses, "the") {
		t.Logf("guesses for \"teh\": %v (expected \"the\" among suggestions)", guesses)
	}

	// Verify UTF-16 surrogate-pair offset conversion (emoji = 4 UTF-8 bytes, 2 UTF-16 units).
	const emojiSample = "😀 This is teh best."
	emojiIssues := sp.CheckText(emojiSample, false)
	emojiOK := false
	for _, iss := range emojiIssues {
		if !iss.Grammar && iss.From >= 0 && iss.To <= len(emojiSample) && emojiSample[iss.From:iss.To] == "teh" {
			emojiOK = true
			break
		}
	}
	if !emojiOK {
		t.Fatalf("expected UTF-16 offset conversion for \"teh\" after emoji in %q, got %+v", emojiSample, emojiIssues)
	}

	// Verify Correction and settings queries do not crash.
	_ = sp.Correction(sample, found.From, found.To)
	_ = sp.CorrectsAutomatically()
	_ = sp.PredictsInline()
}

func TestSpellingLearnUnlearnRoundTrip(t *testing.T) {
	sp := New().Spelling()
	const word = "etchsentineldicword98765"

	sp.UnlearnWord(word)
	defer sp.UnlearnWord(word)

	if sp.HasLearnedWord(word) {
		t.Fatalf("sentinel word %q should not be learned before LearnWord", word)
	}
	sp.LearnWord(word)
	if !sp.HasLearnedWord(word) {
		t.Fatalf("expected HasLearnedWord(%q) == true after LearnWord", word)
	}
	sp.UnlearnWord(word)
	if sp.HasLearnedWord(word) {
		t.Fatalf("expected HasLearnedWord(%q) == false after UnlearnWord", word)
	}
}
