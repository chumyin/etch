package i18n

import (
	"math"
	"strings"
)

// Plural is a CLDR cardinal plural category.
type Plural uint8

const (
	PluralOther Plural = iota
	PluralZero
	PluralOne
	PluralTwo
	PluralFew
	PluralMany
)

var pluralNames = [...]string{
	PluralOther: "other",
	PluralZero:  "zero",
	PluralOne:   "one",
	PluralTwo:   "two",
	PluralFew:   "few",
	PluralMany:  "many",
}

// String returns the CLDR keyword ("zero", "one", "two", "few", "many", "other").
func (p Plural) String() string {
	if int(p) < len(pluralNames) {
		return pluralNames[p]
	}
	return "other"
}

// ParsePlural parses a CLDR plural category keyword.
func ParsePlural(s string) (Plural, bool) {
	switch s {
	case "zero":
		return PluralZero, true
	case "one":
		return PluralOne, true
	case "two":
		return PluralTwo, true
	case "few":
		return PluralFew, true
	case "many":
		return PluralMany, true
	case "other":
		return PluralOther, true
	default:
		return PluralOther, false
	}
}

func pluralBase(locale string) string {
	base := locale
	for i := 0; i < len(locale); i++ {
		if locale[i] == '-' || locale[i] == '_' {
			base = locale[:i]
			break
		}
	}
	for i := 0; i < len(base); i++ {
		if base[i] < 'a' || base[i] > 'z' {
			return strings.ToLower(base)
		}
	}
	return base
}

// PluralCategories returns the CLDR cardinal plural categories used by locale
// for integer values, ordered canonical-first.
func PluralCategories(locale string) []Plural {
	if IsPseudo(locale) {
		return []Plural{PluralOne, PluralOther}
	}
	switch pluralBase(locale) {
	case "ja", "zh", "ko", "vi", "th", "id", "ms", "lo", "km", "my", "bo", "dz":
		return []Plural{PluralOther}
	case "ar":
		return []Plural{PluralZero, PluralOne, PluralTwo, PluralFew, PluralMany, PluralOther}
	case "ru", "uk", "be", "sr", "hr", "bs":
		return []Plural{PluralOne, PluralFew, PluralMany, PluralOther}
	case "pl":
		return []Plural{PluralOne, PluralFew, PluralMany, PluralOther}
	case "cs", "sk":
		return []Plural{PluralOne, PluralFew, PluralOther}
	case "fr", "pt":
		return []Plural{PluralOne, PluralMany, PluralOther}
	case "es", "it", "ca":
		return []Plural{PluralOne, PluralMany, PluralOther}
	case "he", "iw":
		return []Plural{PluralOne, PluralTwo, PluralOther}
	case "ga":
		return []Plural{PluralOne, PluralTwo, PluralFew, PluralMany, PluralOther}
	case "cy":
		return []Plural{PluralZero, PluralOne, PluralTwo, PluralFew, PluralMany, PluralOther}
	case "lt":
		return []Plural{PluralOne, PluralFew, PluralOther}
	case "lv":
		return []Plural{PluralZero, PluralOne, PluralOther}
	case "ro":
		return []Plural{PluralOne, PluralFew, PluralOther}
	default:
		return []Plural{PluralOne, PluralOther}
	}
}

// PluralCategoryInt returns the CLDR cardinal plural category for integer n in locale.
func PluralCategoryInt(locale string, n int) Plural {
	if n < 0 {
		n = -n
	}
	base := pluralBase(locale)
	switch base {
	case "ja", "zh", "ko", "vi", "th", "id", "ms", "lo", "km", "my", "bo", "dz":
		return PluralOther
	case "fr", "pt":
		if n == 0 || n == 1 {
			return PluralOne
		}
		if n >= 1000000 && n%1000000 == 0 {
			return PluralMany
		}
		return PluralOther
	case "hi", "bn", "fa", "gu", "kn", "mr", "zu":
		if n == 0 || n == 1 {
			return PluralOne
		}
		return PluralOther
	case "ru", "uk", "sr", "hr", "bs":
		mod10, mod100 := n%10, n%100
		if mod10 == 1 && mod100 != 11 {
			return PluralOne
		}
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return PluralFew
		}
		return PluralMany
	case "be":
		mod10, mod100 := n%10, n%100
		if mod10 == 1 && mod100 != 11 {
			return PluralOne
		}
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return PluralFew
		}
		if mod10 == 0 || (mod10 >= 5 && mod10 <= 9) || (mod100 >= 11 && mod100 <= 14) {
			return PluralMany
		}
		return PluralOther
	case "pl":
		if n == 1 {
			return PluralOne
		}
		mod10, mod100 := n%10, n%100
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return PluralFew
		}
		return PluralMany
	case "cs", "sk":
		if n == 1 {
			return PluralOne
		}
		if n >= 2 && n <= 4 {
			return PluralFew
		}
		return PluralOther
	case "ar":
		if n == 0 {
			return PluralZero
		}
		if n == 1 {
			return PluralOne
		}
		if n == 2 {
			return PluralTwo
		}
		mod100 := n % 100
		if mod100 >= 3 && mod100 <= 10 {
			return PluralFew
		}
		if mod100 >= 11 {
			return PluralMany
		}
		return PluralOther
	case "he", "iw":
		if n == 1 {
			return PluralOne
		}
		if n == 2 {
			return PluralTwo
		}
		return PluralOther
	case "es", "it", "ca":
		if n == 1 {
			return PluralOne
		}
		if n >= 1000000 && n%1000000 == 0 {
			return PluralMany
		}
		return PluralOther
	case "ro":
		if n == 1 {
			return PluralOne
		}
		if n == 0 || (n%100 >= 1 && n%100 <= 19) {
			return PluralFew
		}
		return PluralOther
	case "lt":
		mod10, mod100 := n%10, n%100
		if mod10 == 1 && (mod100 < 11 || mod100 > 19) {
			return PluralOne
		}
		if mod10 >= 2 && mod10 <= 9 && (mod100 < 11 || mod100 > 19) {
			return PluralFew
		}
		return PluralOther
	case "lv":
		mod10, mod100 := n%10, n%100
		if mod10 == 0 || (mod100 >= 11 && mod100 <= 19) {
			return PluralZero
		}
		if mod10 == 1 && mod100 != 11 {
			return PluralOne
		}
		return PluralOther
	default:
		if n == 1 {
			return PluralOne
		}
		return PluralOther
	}
}

// PluralCategory returns the CLDR cardinal plural category for float64 n in locale.
func PluralCategory(locale string, n float64) Plural {
	abs := math.Abs(n)
	if abs == math.Trunc(abs) && abs <= float64(math.MaxInt) {
		return PluralCategoryInt(locale, int(abs))
	}
	base := pluralBase(locale)
	switch base {
	case "ja", "zh", "ko", "vi", "th", "id", "ms":
		return PluralOther
	case "fr", "pt":
		if abs < 2 {
			return PluralOne
		}
		return PluralOther
	}
	return PluralOther
}
