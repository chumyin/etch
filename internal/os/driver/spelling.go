package driver

// TextIssue describes a spelling or grammar issue reported by the OS checker.
// From and To are byte offsets into the checked UTF-8 string.
type TextIssue struct {
	From        int    `json:"from"`
	To          int    `json:"to"`
	Grammar     bool   `json:"grammar,omitempty"`
	Description string `json:"description,omitempty"`
}

// Spelling accesses the platform's spellchecker, grammar checker, user
// dictionary, and inline text prediction engine.
type Spelling interface {
	CheckText(text string, grammar bool) []TextIssue
	Guesses(text string, from, to int) []string
	Correction(text string, from, to int) string
	LearnWord(word string)
	UnlearnWord(word string)
	HasLearnedWord(word string) bool
	CorrectsAutomatically() bool
	PredictsInline() bool
	Predict(text string, at int, cb func(string))
}

// SpellingProvider is optionally implemented by backends that expose native
// spellchecking and inline prediction (e.g. macOS NSSpellChecker or DevHost).
type SpellingProvider interface {
	Spelling() Spelling
}
