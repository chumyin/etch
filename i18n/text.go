package i18n

// Text is a lightweight lazy localized value suitable for storing in static
// metadata (menus, command descriptors, setting definitions, notices) without
// freezing text into a single locale at init time.
type Text struct {
	fn      func(locale string) string
	literal string
}

// Literal constructs a non-localized Text value.
func Literal(s string) Text {
	return Text{literal: s}
}

// Dynamic constructs a lazy Text resolved via fn for any requested locale.
func Dynamic(fn func(locale string) string) Text {
	return Text{fn: fn}
}

// In resolves the Text in the given BCP 47 locale tag.
func (t Text) In(locale string) string {
	if t.fn != nil {
		return t.fn(locale)
	}
	if IsPseudo(locale) {
		return Pseudo(locale, t.literal)
	}
	return t.literal
}

// String resolves the Text in the active application locale.
func (t Text) String() string {
	return t.In(Locale())
}

// IsZero reports whether t is an uninitialized empty Text value.
func (t Text) IsZero() bool {
	return t.fn == nil && t.literal == ""
}

// T marks an inline source string (with optional translator comment) for
// extraction by `etch i18n extract`. At runtime it returns source, or the
// pseudo-localized form when a pseudo locale is active.
func T(source string, _ ...string) string {
	if loc := Locale(); IsPseudo(loc) {
		return Pseudo(loc, source)
	}
	return source
}
