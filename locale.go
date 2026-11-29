package etch

import (
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/surface"
)

// The locale model tracks the active application language, RTL direction,
// and user regional format preferences.

// Region is the user's regional formats (App.Region).
type Region = surface.Region

// localeState is what the app knows of its languages. Guarded by mu but
// shown, which the main thread sets and every goroutine reads.
type localeState struct {
	mu sync.Mutex
	// languages are those SetLanguages set, or nil for the catalogs'.
	languages []string
	// override is the language the app chose (SetLocale, the one saved,
	// or ETCH_LOCALE), "" to follow the user's; fromEnv tells that
	// ETCH_LOCALE set it, which makes SetLocale save nothing.
	override string
	fromEnv  bool
	// loaded tells that the saved language and ETCH_LOCALE were read.
	loaded bool
	// chosen tells that SetLocale chose the language, which reading the
	// saved one again does not undo.
	chosen bool
	// generation counts the SetLocale calls; the work they queue runs for
	// the last one only.
	generation uint64
	// shown is what the app shows, as the windows and listeners last heard
	// of it, nil before anything asked.
	shown atomic.Pointer[shownLocale]

	onLocaleChanged listeners[func(string)]
	onRegionChanged listeners[func(Region)]
}

// shownLocale is the language and the formats the app shows.
type shownLocale struct {
	locale    string
	preferred []string
	region    Region
}

var locales localeState

// PreferredLanguages returns the languages the user reads, most preferred
// first, as normalized BCP 47 tags, e.g. ["zh-Hans-CN", "en-GB"]: on
// macOS the languages of System Settings, on Windows the display
// languages, on Linux LANGUAGE, then the locale of messages (LC_ALL,
// LC_MESSAGES, LANG), in a browser navigator.languages. The language the
// app chose (SetLocale) never changes them.
func (a *Application) PreferredLanguages() []string {
	return slices.Clone(a.shownLocale().preferred)
}

// SetLanguages sets the languages the app is written in, its own
// language first, which the app falls back to: those the app's texts are
// translated to, e.g. "en", "de", "zh-Hans". Locale picks among them. By
// default they are the languages of the catalogs of the app (package
// i18n), and English alone without any. It panics on a tag that names no
// language.
func (a *Application) SetLanguages(tags ...string) {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		n := normalizeLocale(t)
		if n == "" {
			panic("etch: SetLanguages: " + strings.TrimSpace(t) + " is not a language tag")
		}
		out = append(out, n)
	}
	locales.mu.Lock()
	locales.languages = out
	if len(out) == 0 {
		locales.languages = nil
	}
	locales.mu.Unlock()
	postMain(func() { a.updateLocale(true) })
}

// Languages returns the languages the app is written in, its own first
// (SetLanguages).
func (a *Application) Languages() []string {
	locales.mu.Lock()
	defer locales.mu.Unlock()
	return appLanguages(locales.languages)
}

// appLanguages returns set, else English.
func appLanguages(set []string) []string {
	if len(set) > 0 {
		return slices.Clone(set)
	}
	return []string{"en"}
}

// Locale returns the language the app shows, as a tag of the languages
// it is written in (SetLanguages), e.g. "zh-Hans": the one the user reads
// best of them, or the one SetLocale chose, else the app's own language.
// The app's own texts, Etch's controls and menus, the text engine and the
// pages (etch.locale) all show it.
//
// Before Etch 0.5 it was the user's preferred language whatever the app
// is written in; PreferredLanguages reports those now.
func (a *Application) Locale() string {
	return a.shownLocale().locale
}

// SetLocale makes the app show the language of tag, a BCP 47 tag such as
// "de" or "zh-Hant-TW", of those it is written in, or "" to follow the
// user's languages again, which is the default. The app shows it at once:
// windows of native UI draw anew, menus say their items in it, pages hear
// the etch:locale event and those loaded later start with it, and
// OnLocaleChanged listeners are called. It is kept for the next launches:
// on macOS as the app's language in its defaults, which System Settings
// shows and AppKit and WebKit say their own texts in from the next launch,
// in browsers in localStorage, elsewhere in a file in PathUserData. The
// ETCH_LOCALE environment variable (`etch dev -lang`) chooses the language
// for one run and keeps nothing.
//
// The pseudo locales en-XA and ar-XB are always shown, to test what
// translations would do. SetLocale panics on a tag that names no language.
// It is safe from any goroutine; calls made before the main thread gets to
// them show the last tag only. While ETCH_LOCALE is set, calls made before
// the app is ready change nothing.
func (a *Application) SetLocale(tag string) {
	normalized := ""
	if strings.TrimSpace(tag) != "" {
		if normalized = normalizeLocale(tag); normalized == "" {
			panic("etch: SetLocale: " + strings.TrimSpace(tag) + " is not a language tag")
		}
	}
	locales.mu.Lock()
	locales.generation++
	generation := locales.generation
	locales.mu.Unlock()
	apply := func() {
		loadLocale()
		locales.mu.Lock()
		if locales.generation != generation || locales.fromEnv && !a.IsReady() {
			// A later call shows its own; ETCH_LOCALE wins over the
			// language the app starts with.
			locales.mu.Unlock()
			return
		}
		locales.override, locales.chosen = normalized, true
		save := !locales.fromEnv
		locales.mu.Unlock()
		if save {
			saveLocale(normalized)
		}
		a.updateLocale(true)
	}
	if isMainThread() {
		apply()
	} else {
		postMain(apply)
	}
}

// ChosenLocale returns the language the app chose for its users
// (SetLocale) as SetLocale keeps it, a normalized BCP 47 tag such as
// "de-AT", or "" while the app follows the user's languages, which is the
// default. Locale returns the language shown; ChosenLocale tells a
// language menu's "System" item apart from the language the system
// resolves to, and reports the tag kept even where the app is not written
// in it and shows another. It is the language saved in an earlier run
// until SetLocale chooses another. While the ETCH_LOCALE environment
// variable (`etch dev -lang`) is set, it is that language, until
// SetLocale chooses another as the app runs, for that run. The pseudo
// locales en-XA and ar-XB are reported as they are.
//
// It is safe from any goroutine. Off the main thread it waits for it, so
// that it reports the SetLocale calls made before it, from any goroutine,
// which the main thread runs in turn; before Run it waits for Run, as
// Locale does.
func (a *Application) ChosenLocale() string {
	tag, ran := "", false
	onMain(func() {
		loadLocale()
		tag, ran = chosenLocale(), true
	})
	if !ran {
		// The app has quit: the language it chose last.
		tag = chosenLocale()
	}
	return tag
}

// chosenLocale returns the language the app chose, as loadLocale and
// SetLocale left it.
func chosenLocale() string {
	locales.mu.Lock()
	defer locales.mu.Unlock()
	return locales.override
}

// OnLocaleChanged calls fn on the main thread with the language the app
// shows when it changes: SetLocale chose another, the languages the app
// is written in changed, or the user's languages changed while the app
// follows them. It returns a function that stops the listener.
func (a *Application) OnLocaleChanged(fn func(locale string)) (off func()) {
	return locales.onLocaleChanged.add(fn, false)
}

// Region returns the user's regional formats, as the system's settings
// have them, with the changes the user made: the locale of the formats,
// which may be another language's than the app's (an English app reading
// German dates for a reader in Germany), the first day of the week and
// the hour cycle. macOS, Windows and browsers report changes while the
// app runs (OnRegionChanged); Linux reads the environment (LC_TIME,
// LC_ALL, LANG) once.
func (a *Application) Region() Region {
	return a.shownLocale().region
}

// OnRegionChanged calls fn on the main thread with the user's regional
// formats when they change. It returns a function that stops the
// listener.
func (a *Application) OnRegionChanged(fn func(Region)) (off func()) {
	return locales.onRegionChanged.add(fn, false)
}

// currentLocale returns the language the app shows from any goroutine.
func currentLocale() string {
	if s := locales.shown.Load(); s != nil {
		return s.locale
	}
	App.mu.Lock()
	running := App.running
	App.mu.Unlock()
	if running || isMainThread() {
		return App.Locale()
	}
	locales.mu.Lock()
	langs := appLanguages(locales.languages)
	locales.mu.Unlock()
	return resolveLocale(normalizeLocale(os.Getenv("ETCH_LOCALE")), nil, langs)
}

// shownLocale returns what the app shows, working it out on the main
// thread the first time.
func (a *Application) shownLocale() *shownLocale {
	if s := locales.shown.Load(); s != nil {
		return s
	}
	return onMainValue(func() *shownLocale {
		if s := locales.shown.Load(); s != nil {
			return s
		}
		a.updateLocale(false)
		return locales.shown.Load()
	})
}

// startLocale tells the backend the app's languages, once it runs. Main
// thread only.
func (a *Application) startLocale() {
	locales.mu.Lock()
	if !locales.chosen {
		// Read before Run, the saved language may have been looked for
		// under the name and paths the app had then: read it again where
		// they put it now.
		locales.loaded = false
	}
	locales.mu.Unlock()
	a.updateLocale(false)
	backend().App().SetLanguages(webLanguages(locales.shown.Load()), appRightToLeft())
	// Menus made before the app knew its language took their roles'
	// labels in its own language.
	relabelMenus()
}

// localeChangedFromSystem tells the app that the user's languages or
// formats may have changed.
func (a *Application) localeChangedFromSystem() {
	postMain(func() { a.updateLocale(true) })
}

// updateLocale works out what the app shows and, when tell is set and it
// changed, tells the windows, the menus, the backend and the listeners.
// Main thread only.
func (a *Application) updateLocale(tell bool) {
	loadLocale()
	ctl := backend().App()
	next := &shownLocale{preferred: normalizeTags(ctl.PreferredLanguages())}
	locales.mu.Lock()
	next.locale = resolveLocale(locales.override, next.preferred, appLanguages(locales.languages))
	locales.mu.Unlock()
	next.region = regionOf(ctl.Region(), next.preferred)
	before := locales.shown.Swap(next)
	if before == nil || before.locale != next.locale {
		platform.SetTexts(platformTexts(next.locale))
	}
	if before == nil {
		return // nothing heard of a language before
	}
	localeChanged := before.locale != next.locale
	if (localeChanged || !slices.Equal(before.preferred, next.preferred)) && a.initialized {
		ctl.SetLanguages(webLanguages(next), appRightToLeft())
	}
	regionChanged := before.region != next.region
	if !tell || !localeChanged && !regionChanged {
		return
	}
	contentLocaleChanged()
	if localeChanged {
		relabelMenus()
		fire1(&locales.onLocaleChanged, next.locale)
	}
	if regionChanged {
		fire1(&locales.onRegionChanged, next.region)
	}
}

// appRightToLeft reports whether the app is laid out right to left: as the
// language it shows is written, unless ETCH_DIRECTION ("rtl" or "ltr")
// lays it out otherwise, to try a layout without translating the app.
// Native UI, the pages (etch.dir) and the backend's widgets agree.
func appRightToLeft() bool {
	switch os.Getenv("ETCH_DIRECTION") {
	case "rtl":
		return true
	case "ltr":
		return false
	}
	return isRTLLocale(App.Locale())
}

// resolveLocale returns the language of supported to show a reader of
// preferred, or of override and then preferred when the app chose one.
func resolveLocale(override string, preferred, supported []string) string {
	want := preferred
	if override != "" {
		if isPseudoLocale(override) {
			return override
		}
		want = append([]string{override}, preferred...)
	}
	if m := matchLocale(want, supported); m != "" {
		return m
	}
	return supported[0]
}

// webLanguages returns the languages for what the backend shows: the
// app's, then the user's others.
func webLanguages(s *shownLocale) []string {
	out := []string{s.locale}
	for _, p := range s.preferred {
		if !slices.ContainsFunc(out, func(t string) bool { return strings.EqualFold(t, p) }) {
			out = append(out, p)
		}
	}
	return out
}

// normalizeTags normalizes tags, leaving out those that name no language
// and those named before.
func normalizeTags(tags []string) []string {
	var out []string
	for _, t := range tags {
		if n := normalizeLocale(t); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// loadLocale reads the language the app chose in an earlier run, or
// ETCH_LOCALE, which wins and is never saved, once. Main thread only.
func loadLocale() {
	locales.mu.Lock()
	if locales.loaded {
		locales.mu.Unlock()
		return
	}
	locales.loaded = true
	locales.mu.Unlock()
	tag, fromEnv := os.Getenv("ETCH_LOCALE"), true
	if strings.TrimSpace(tag) == "" {
		tag, fromEnv = savedLocale(), false
	}
	tag = normalizeLocale(tag)
	locales.mu.Lock()
	locales.override, locales.fromEnv = tag, fromEnv && tag != ""
	locales.mu.Unlock()
}

// savedLocale returns the language the app saved, where the system keeps
// it or in the file. Main thread only.
func savedLocale() string {
	if tag, kept := backend().App().SavedLocale(); kept {
		return tag
	}
	return readLocaleFile()
}

// saveLocale keeps the language the app chose, "" for none. Main thread
// only.
func saveLocale(tag string) {
	if !backend().App().SaveLocale(tag) {
		writeLocaleFile(tag)
	}
}

// regionOf returns the formats of the system, with sensible defaults when omitted.
func regionOf(r platform.Region, preferred []string) Region {
	out := Region{Locale: regionLocale(r.Locale), FirstWeekday: time.Monday, HourCycle: r.HourCycle}
	if out.Locale == "" && len(preferred) > 0 {
		out.Locale = preferred[0]
	}
	if r.FirstWeekday >= 0 && r.FirstWeekday <= 6 {
		out.FirstWeekday = time.Weekday(r.FirstWeekday)
	} else if out.Locale != "" {
		out.FirstWeekday = defaultFirstWeekday(out.Locale)
	}
	if out.HourCycle != 12 && out.HourCycle != 24 {
		out.HourCycle = defaultHourCycle(out.Locale)
	}
	return out
}

// regionLocale normalizes the locale of regional formats, whose region
// the "rg" key of macOS's locales changes: en_US@rg=gbzzzz -> en-GB.
func regionLocale(locale string) string {
	if i := strings.IndexByte(locale, '@'); i >= 0 {
		var rg string
		for _, kw := range strings.Split(locale[i+1:], ";") {
			if k, v, ok := strings.Cut(kw, "="); ok && strings.EqualFold(k, "rg") {
				rg = v
			}
		}
		base := normalizeLocale(locale[:i])
		if len(rg) >= 2 && base != "" {
			lang := base
			if r := regionCode(base); r != "" {
				lang = strings.TrimSuffix(base, "-"+r)
			}
			if n := normalizeLocale(lang + "-" + strings.ToUpper(rg[:2])); n != "" {
				return n
			}
		}
		locale = locale[:i]
	}
	return normalizeLocale(locale)
}

// regionCode returns the region of a normalized tag, as "GB" of "en-GB",
// or "" without one.
func regionCode(tag string) string {
	parts := strings.Split(tag, "-")
	for _, p := range parts[1:] {
		if len(p) == 2 && p[0] >= 'A' && p[0] <= 'Z' || len(p) == 3 && p[0] >= '0' && p[0] <= '9' {
			return p
		}
	}
	return ""
}

func normalizeLocale(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, ".@"); i >= 0 {
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "_", "-")
	switch strings.ToLower(s) {
	case "", "c", "posix":
		return ""
	}
	parts := strings.Split(s, "-")
	for i, p := range parts {
		if p == "" {
			return ""
		}
		switch {
		case i == 0:
			lo := strings.ToLower(p)
			if len(lo) < 2 || len(lo) > 8 || !isASCIIAlpha(lo) {
				return ""
			}
			switch lo {
			case "iw":
				lo = "he"
			case "in":
				lo = "id"
			}
			parts[0] = lo
		case len(p) == 4 && isASCIIAlpha(p):
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		case len(p) == 2 && isASCIIAlpha(p):
			parts[i] = strings.ToUpper(p)
		case len(p) == 3 && isASCIIDigits(p):
			parts[i] = p
		default:
			parts[i] = strings.ToLower(p)
		}
	}
	return strings.Join(parts, "-")
}

func isASCIIAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return s != ""
}

func isASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func isPseudoLocale(tag string) bool {
	return strings.EqualFold(tag, "en-XA") || strings.EqualFold(tag, "ar-XB")
}

func isRTLLocale(tag string) bool {
	if strings.EqualFold(tag, "ar-XB") {
		return true
	}
	lo := strings.ToLower(tag)
	base, _, _ := strings.Cut(lo, "-")
	switch base {
	case "ar", "he", "fa", "ur", "ps", "sd", "ug", "yi", "ckb", "dv":
		return true
	case "ku":
		return strings.Contains(lo, "-arab")
	}
	return false
}

func matchLocale(want, supported []string) string {
	for _, w := range want {
		nw := normalizeLocale(w)
		if nw == "" {
			continue
		}
		for _, s := range supported {
			if strings.EqualFold(nw, s) {
				return s
			}
		}
		// Prefer Hans/Hant script match for Chinese region subtags.
		if strings.HasPrefix(strings.ToLower(nw), "zh-") {
			wantScript := "-hans"
			lo := strings.ToLower(nw)
			if strings.Contains(lo, "-hant") || strings.HasPrefix(lo, "zh-tw") || strings.HasPrefix(lo, "zh-hk") || strings.HasPrefix(lo, "zh-mo") {
				wantScript = "-hant"
			}
			for _, s := range supported {
				if strings.Contains(strings.ToLower(s), wantScript) {
					return s
				}
			}
		}
		wBase, _, _ := strings.Cut(nw, "-")
		for _, s := range supported {
			sBase, _, _ := strings.Cut(s, "-")
			if strings.EqualFold(wBase, sBase) {
				return s
			}
		}
	}
	return ""
}

func defaultFirstWeekday(locale string) time.Weekday {
	switch regionCode(locale) {
	case "US", "CA", "JP", "TW", "HK", "MO", "KR", "BR", "MX", "IL", "PH":
		return time.Sunday
	}
	return time.Monday
}

func defaultHourCycle(locale string) int {
	switch regionCode(locale) {
	case "US", "CA", "AU", "PH", "EG", "SA":
		return 12
	}
	return 24
}
