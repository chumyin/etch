package i18n

import (
	"strings"
	"unicode"
)

const (
	// PseudoAccents is en-XA: accents ASCII letters and expands text length in
	// brackets so layout clipping and non-catalog strings stand out immediately.
	PseudoAccents = "en-XA"
	// PseudoBidi is ar-XB: reverses words visually with bidi override markers and
	// forces RTL layout so mirroring bugs stand out immediately.
	PseudoBidi = "ar-XB"
)

// IsPseudo reports whether locale is en-XA or ar-XB.
func IsPseudo(locale string) bool {
	return strings.EqualFold(locale, PseudoAccents) || strings.EqualFold(locale, PseudoBidi)
}

var pseudoAccented = [128]string{
	'a': "å", 'b': "ƀ", 'c': "ç", 'd': "ð", 'e': "é", 'f': "ƒ", 'g': "ĝ", 'h': "ĥ", 'i': "î",
	'j': "ĵ", 'k': "ķ", 'l': "ļ", 'm': "ɱ", 'n': "ñ", 'o': "ö", 'p': "þ", 'q': "ǫ", 'r': "ŕ",
	's': "š", 't': "ţ", 'u': "û", 'v': "ṽ", 'w': "ŵ", 'x': "ẋ", 'y': "ý", 'z': "ž",
	'A': "Å", 'B': "Ɓ", 'C': "Ç", 'D': "Ð", 'E': "É", 'F': "Ƒ", 'G': "Ĝ", 'H': "Ĥ", 'I': "Î",
	'J': "Ĵ", 'K': "Ķ", 'L': "Ļ", 'M': "Ṁ", 'N': "Ñ", 'O': "Ö", 'P': "Þ", 'Q': "Ǫ", 'R': "Ŕ",
	'S': "Š", 'T': "Ţ", 'U': "Û", 'V': "Ṽ", 'W': "Ŵ", 'X': "Ẋ", 'Y': "Ý", 'Z': "Ž",
}

var pseudoPadWords = [...]string{
	"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
}

// Pseudo transforms s for the given pseudo locale (en-XA or ar-XB). If locale
// is not a pseudo locale, s is returned unchanged.
func Pseudo(locale, s string) string {
	switch {
	case strings.EqualFold(locale, PseudoAccents):
		var b strings.Builder
		b.Grow(len(s) + len(s)/2 + 4)
		b.WriteByte('[')
		runeCount := 0
		for _, r := range s {
			if r < 128 && pseudoAccented[r] != "" {
				b.WriteString(pseudoAccented[r])
			} else {
				b.WriteRune(r)
			}
			runeCount++
		}
		pad := (runeCount*2 + 4) / 5
		for i, n := 0, 0; n < pad; i++ {
			w := pseudoPadWords[i%len(pseudoPadWords)]
			b.WriteByte(' ')
			b.WriteString(w)
			n += 1 + len(w)
		}
		b.WriteByte(']')
		return b.String()

	case strings.EqualFold(locale, PseudoBidi):
		const (
			rlm = "\u200f"
			rlo = "\u202e"
			pdf = "\u202c"
		)
		var b strings.Builder
		b.Grow(len(s) + 12)
		for len(s) > 0 {
			end := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsSpace(r) })
			if end < 0 {
				b.WriteString(s)
				break
			}
			b.WriteString(s[:end])
			s = s[end:]
			wordEnd := strings.IndexFunc(s, unicode.IsSpace)
			if wordEnd < 0 {
				wordEnd = len(s)
			}
			b.WriteString(rlm + rlo)
			b.WriteString(s[:wordEnd])
			b.WriteString(pdf + rlm)
			s = s[wordEnd:]
		}
		return b.String()

	default:
		return s
	}
}
