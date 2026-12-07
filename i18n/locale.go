// Package i18n provides compiled multi-locale message support, lazy localized
// text values, CLDR plural rules, pseudo-localization, and deterministic
// date, relative-time, and number formatters.
package i18n

import (
	"slices"
	"strings"
	"sync"

	"golang.org/x/text/language"

	"github.com/ekesti/etch/internal/os/host"
	syslocale "github.com/ekesti/etch/sys/locale"
)

// Dir is the layout/reading direction of a locale.
type Dir uint8

const (
	// DirLTR lays content out left to right.
	DirLTR Dir = iota
	// DirRTL lays content out right to left.
	DirRTL
)

func (d Dir) String() string {
	if d == DirRTL {
		return "rtl"
	}
	return "ltr"
}

// CatalogInfo describes a registered compiled catalog for tooling and DevTools.
type CatalogInfo struct {
	Name      string   `json:"name"`
	Source    string   `json:"source"`
	Languages []string `json:"languages"`
	Messages  int      `json:"messages"`
}

var (
	catalogMu   sync.Mutex
	catalogList []CatalogInfo
	appLangs    []string
)

func init() {
	host.I18nStats = func() any {
		return Catalogs()
	}
}

// RegisterCatalog records metadata for a compiled message catalog and announces
// its supported languages to sys/locale. The source language of the first
// registered catalog becomes the fallback primary language.
func RegisterCatalog(name, source string, languages []string, messages int) {
	langs := make([]string, 0, len(languages)+1)
	if s := Normalize(source); s != "" {
		langs = append(langs, s)
	}
	for _, l := range languages {
		if n := Normalize(l); n != "" && !slices.Contains(langs, n) {
			langs = append(langs, n)
		}
	}

	catalogMu.Lock()
	replaced := false
	for i := range catalogList {
		if catalogList[i].Name == name {
			catalogList[i] = CatalogInfo{
				Name:      name,
				Source:    Normalize(source),
				Languages: slices.Clone(langs),
				Messages:  messages,
			}
			replaced = true
			break
		}
	}
	if !replaced {
		catalogList = append(catalogList, CatalogInfo{
			Name:      name,
			Source:    Normalize(source),
			Languages: slices.Clone(langs),
			Messages:  messages,
		})
	}
	appLangs = appLangs[:0]
	for _, cat := range catalogList {
		for _, l := range cat.Languages {
			if !slices.Contains(appLangs, l) {
				appLangs = append(appLangs, l)
			}
		}
	}
	merged := slices.Clone(appLangs)
	catalogMu.Unlock()

	if len(merged) > 0 {
		syslocale.SetLanguages(merged...)
	}
}

// Catalogs returns metadata for all registered compiled catalogs.
func Catalogs() []CatalogInfo {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	out := make([]CatalogInfo, len(catalogList))
	for i, c := range catalogList {
		c.Languages = slices.Clone(c.Languages)
		out[i] = c
	}
	return out
}

// Languages returns the registered application languages in priority order.
func Languages() []string {
	catalogMu.Lock()
	if len(appLangs) > 0 {
		out := slices.Clone(appLangs)
		catalogMu.Unlock()
		return out
	}
	catalogMu.Unlock()
	return syslocale.Languages()
}

// Locale returns the active application locale from sys/locale.
func Locale() string {
	return syslocale.Locale()
}

// Normalize canonicalizes a locale string (including POSIX tags like
// "zh_CN.UTF-8", legacy ISO aliases "iw"/"in", and pseudo locales en-XA/ar-XB)
// to a normalized BCP 47 tag, or "" if invalid or POSIX/C.
func Normalize(locale string) string {
	s := strings.TrimSpace(locale)
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '@'); i >= 0 {
		s = s[:i]
	}
	if s == "" || strings.EqualFold(s, "C") || strings.EqualFold(s, "POSIX") {
		return ""
	}
	s = strings.ReplaceAll(s, "_", "-")
	if strings.EqualFold(s, PseudoAccents) {
		return PseudoAccents
	}
	if strings.EqualFold(s, PseudoBidi) {
		return PseudoBidi
	}
	tag, err := language.Parse(s)
	if err != nil {
		return ""
	}
	out := tag.String()
	// Upgrade legacy codes normalized inconsistently across platforms.
	switch out {
	case "iw":
		return "he"
	case "in":
		return "id"
	case "ji":
		return "yi"
	case "jw":
		return "jv"
	}
	return out
}

// Base returns the normalized base language subtag (e.g. "zh" for "zh-Hant-TW").
func Base(locale string) string {
	n := Normalize(locale)
	if n == "" {
		return ""
	}
	if i := strings.IndexByte(n, '-'); i >= 0 {
		return n[:i]
	}
	return n
}

// stripExtensions drops BCP 47 "-u-" / "-t-" / "-x-" extensions without allocating.
func stripExtensions(tag string) string {
	if len(tag) < 5 {
		return tag
	}
	for i := 0; i+2 < len(tag); i++ {
		if tag[i] == '-' && tag[i+2] == '-' {
			switch tag[i+1] | 0x20 {
			case 'u', 't', 'x':
				return tag[:i]
			}
		}
	}
	return tag
}

// Parent returns the CLDR parent locale of tag, or "" when tag is at root.
func Parent(tag string) string {
	t := stripExtensions(tag)
	if t == "" {
		return ""
	}
	// Special CLDR parent rules before generic subtag truncation.
	switch t {
	case "zh-TW", "zh-HK", "zh-MO", "zh-Hant-TW", "zh-Hant-HK", "zh-Hant-MO":
		if strings.HasPrefix(t, "zh-Hant-") {
			return "zh-Hant"
		}
		return "zh-Hant"
	case "zh-CN", "zh-SG", "zh-MY", "zh-Hans-CN", "zh-Hans-SG", "zh-Hans-MY":
		return "zh-Hans"
	case "nb", "nn":
		return "no"
	case "en-AU", "en-CA", "en-GB", "en-HK", "en-IN", "en-NZ", "en-SG", "en-ZA":
		return "en-001"
	case "en-001":
		return "en"
	case "es-419", "es-AR", "es-CL", "es-CO", "es-MX", "es-PE", "es-US":
		if t == "es-419" {
			return "es"
		}
		return "es-419"
	case "pt-PT":
		return "pt"
	}
	lang, rest, ok := strings.Cut(t, "-")
	if !ok {
		return ""
	}
	// zh-Hant -> root (distinct script), whereas zh-Hans is default for zh.
	if len(rest) == 4 && isASCIILetters(rest) {
		if (lang == "zh" && rest == "Hant") || (lang == "sr" && rest == "Latn") || (lang == "uz" && rest == "Cyrl") {
			return ""
		}
	}
	idx := strings.LastIndexByte(t, '-')
	if idx <= 0 {
		return ""
	}
	return t[:idx]
}

func isASCIILetters(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

// Direction reports the layout direction for locale.
func Direction(locale string) Dir {
	if IsRTL(locale) {
		return DirRTL
	}
	return DirLTR
}

// IsRTL reports whether locale is written right-to-left (including ar-XB).
func IsRTL(locale string) bool {
	n := Normalize(locale)
	if n == "" {
		return false
	}
	if n == PseudoBidi {
		return true
	}
	t, err := language.Parse(n)
	if err != nil {
		return false
	}
	if s, conf := t.Script(); conf == language.Exact {
		switch s.String() {
		case "Arab", "Hebr", "Syrc", "Thaa", "Adlm", "Nkoo", "Rohg":
			return true
		case "Latn", "Cyrl", "Grek":
			return false
		}
	}
	switch Base(n) {
	case "ar", "he", "fa", "ur", "ps", "sd", "ug", "yi", "ckb", "dv":
		return true
	}
	return false
}

// Match returns the best matching locale from supported for preferred tags,
// or "" if none matches cleanly.
func Match(preferred, supported []string) string {
	for _, pref := range preferred {
		if idx := resolveIndexStrict(pref, supported); idx >= 0 {
			return supported[idx]
		}
	}
	return ""
}

// ResolveIndex returns the best index in supported for locale, falling back to
// 0 (the source language) when no closer locale matches or for empty/pseudo tags.
func ResolveIndex(locale string, supported []string) int {
	if len(supported) <= 1 || locale == "" || locale == supported[0] {
		return 0
	}
	if IsPseudo(locale) {
		return 0
	}
	if idx := resolveIndexStrict(locale, supported); idx >= 0 {
		return idx
	}
	return 0
}

func resolveIndexStrict(locale string, supported []string) int {
	if len(supported) == 0 || locale == "" {
		return -1
	}
	for i, s := range supported {
		if s == locale {
			return i
		}
	}
	cur := stripExtensions(locale)
	if cur == locale {
		cur = Parent(cur)
	}
	for cur != "" {
		for i, s := range supported {
			if s == cur {
				return i
			}
		}
		cur = Parent(cur)
	}
	norm := Normalize(locale)
	if norm == "" || norm == locale {
		return -1
	}
	cur = stripExtensions(norm)
	for cur != "" {
		for i, s := range supported {
			if strings.EqualFold(s, cur) {
				return i
			}
		}
		cur = Parent(cur)
	}
	return -1
}

var autonyms = map[string]string{
	"en":       "English",
	"en-US":    "English (United States)",
	"en-GB":    "English (United Kingdom)",
	"en-AU":    "English (Australia)",
	"en-CA":    "English (Canada)",
	"en-XA":    "English (Pseudo-Accents)",
	"ar":       "العربية",
	"ar-XB":    "العربية (Pseudo-Bidi)",
	"bg":       "Български",
	"bn":       "বাংলা",
	"ca":       "Català",
	"cs":       "Čeština",
	"da":       "Dansk",
	"de":       "Deutsch",
	"de-AT":    "Österreichisches Deutsch",
	"de-CH":    "Schweizer Hochdeutsch",
	"el":       "Ελληνικά",
	"es":       "Español",
	"es-419":   "Español (Latinoamérica)",
	"es-MX":    "Español (México)",
	"et":       "Eesti",
	"fa":       "فارسی",
	"fi":       "Suomi",
	"fr":       "Français",
	"fr-CA":    "Français (Canada)",
	"he":       "עברית",
	"hi":       "हिन्दी",
	"hr":       "Hrvatski",
	"hu":       "Magyar",
	"id":       "Bahasa Indonesia",
	"it":       "Italiano",
	"ja":       "日本語",
	"ko":       "한국어",
	"lt":       "Lietuvių",
	"lv":       "Latviešu",
	"ms":       "Bahasa Melayu",
	"nb":       "Norsk bokmål",
	"nl":       "Nederlands",
	"nn":       "Norsk nynorsk",
	"no":       "Norsk",
	"pl":       "Polski",
	"pt":       "Português",
	"pt-BR":    "Português (Brasil)",
	"pt-PT":    "Português (Portugal)",
	"ro":       "Română",
	"ru":       "Русский",
	"sk":       "Slovenčina",
	"sl":       "Slovenščina",
	"sr":       "Српски",
	"sv":       "Svenska",
	"th":       "ไทย",
	"tr":       "Türkçe",
	"uk":       "Українська",
	"ur":       "اردو",
	"vi":       "Tiếng Việt",
	"zh":       "中文",
	"zh-Hans":  "简体中文",
	"zh-CN":    "简体中文",
	"zh-SG":    "简体中文（新加坡）",
	"zh-Hant":  "繁體中文",
	"zh-TW":    "繁體中文（台灣）",
	"zh-HK":    "繁體中文（香港）",
	"zh-Hant-TW": "繁體中文（台灣）",
	"zh-Hant-HK": "繁體中文（香港）",
}

// Autonym returns the native display name of locale (e.g. "日本語", "简体中文").
func Autonym(locale string) string {
	if s, ok := autonyms[locale]; ok {
		return s
	}
	n := stripExtensions(Normalize(locale))
	if n == "" {
		return locale
	}
	if s, ok := autonyms[n]; ok {
		return s
	}
	if p := Parent(n); p != "" {
		if s, ok := autonyms[p]; ok {
			return s
		}
	}
	if b := Base(n); b != "" {
		if s, ok := autonyms[b]; ok {
			return s
		}
	}
	return n
}
