// Package locale tracks the active application language, RTL layout
// direction, and user regional format preferences.
package locale

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/language"

	"github.com/ekesti/etch/internal/os/appfile"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	osinput "github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/os/l10n"
)

// Region describes regional date, time, and calendar formatting preferences.
type Region struct {
	Locale       string
	FirstWeekday time.Weekday
	HourCycle    int
}

// localeState is what the app knows of its languages. Guarded by mu except
// shown, which the main thread sets and every goroutine reads.
type localeState struct {
	mu sync.Mutex
	// languages are those SetLanguages set, or nil for the default.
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
	// devOverride is a transient developer override (e.g. via etch ctl)
	// that takes precedence over override without being saved to disk.
	devOverride string
	// generation counts the SetLocale calls; the work they queue runs for
	// the last one only.
	generation uint64
	// shown is what the app shows, as the windows and listeners last heard
	// of it, nil before anything asked.
	shown    atomic.Pointer[shownLocale]
	fallback atomic.Pointer[fallbackCache]

	onLocaleChanged host.Listeners[func(string)]
	onRegionChanged host.Listeners[func(Region)]
}

type fallbackCache struct {
	env   string
	shown *shownLocale
}

// shownLocale is the language and the formats the app shows.
type shownLocale struct {
	locale    string
	preferred []string
	region    Region
}

var locales localeState

func init() {
	host.LocaleStart = startLocale
	host.LocaleChanged = localeChangedFromSystem
	host.LocaleCurrent = Locale
	host.LocaleRegion = func() osinput.Region {
		r := CurrentRegion()
		return osinput.Region{Locale: r.Locale, FirstWeekday: r.FirstWeekday, HourCycle: r.HourCycle}
	}
	host.LocaleRTL = IsRTL
	host.LocaleLanguages = Languages
	host.LocaleChosen = ChosenLocale
	host.LocalePreferred = PreferredLanguages
	host.LocaleSetDevOverride = SetDevOverride
	host.LocaleDevOverride = DevOverride
}

// PreferredLanguages returns the languages the user reads, most preferred
// first, as normalized BCP 47 tags, e.g. ["zh-Hans-CN", "en-GB"]: on
// macOS the languages of System Settings, on Windows the display
// languages, and on Linux LANGUAGE, then the locale of messages (LC_ALL,
// LC_MESSAGES, LANG). The language the app chose (SetLocale) never changes
// them.
func PreferredLanguages() []string {
	return slices.Clone(shown().preferred)
}

// SetLanguages sets the languages the app is written in, its own
// language first, which the app falls back to: e.g. "en", "de",
// "zh-Hans". Locale picks among them; by default the only language is
// English ("en"). It panics on a tag that names no language.
func SetLanguages(tags ...string) {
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
	locales.fallback.Store(nil)
	locales.mu.Unlock()
	if host.PostMain != nil {
		host.PostMain(func() { updateLocale(true) })
	}
}

// Languages returns the languages the app is written in, its own first
// (SetLanguages).
func Languages() []string {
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
// Etch's controls, menus, and the text engine all follow it.
func Locale() string {
	return shown().locale
}

// SetLocale makes the app show the language of tag, a BCP 47 tag such as
// "de" or "zh-Hant-TW", of those it is written in, or "" to follow the
// user's languages again, which is the default. The app shows it at once:
// menus update their items, native UI surfaces receive the locale update,
// and OnLocaleChanged listeners are called. It is kept for the next
// launches: on macOS in the app's defaults (which System Settings shows),
// and elsewhere in a file in paths.UserData. The ETCH_LOCALE environment
// variable overrides the language for one run without saving it.
//
// The pseudo locales en-XA and ar-XB are always shown. SetLocale panics
// on a tag that names no language. It is safe from any goroutine; calls
// made before the main thread gets to them show the last tag only. While
// ETCH_LOCALE is set, calls made before the app is ready change nothing.
func SetLocale(tag string) {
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
		if locales.generation != generation || locales.fromEnv && !isReady() {
			// A later call shows its own; ETCH_LOCALE wins over the
			// language the app starts with.
			locales.mu.Unlock()
			return
		}
		locales.override, locales.chosen = normalized, true
		save := !locales.fromEnv
		locales.fallback.Store(nil)
		locales.mu.Unlock()
		if save {
			saveLocale(normalized)
		}
		updateLocale(true)
	}
	if host.IsMainThread() {
		apply()
	} else {
		host.PostMain(apply)
	}
}

func isReady() bool {
	return host.IsReady != nil && host.IsReady()
}

// ChosenLocale returns the language the app chose for its users
// (SetLocale) as SetLocale keeps it, a normalized BCP 47 tag such as
// "de-AT", or "" while the app follows the user's languages, which is the
// default. Locale returns the language shown; ChosenLocale tells a
// language menu's "System" item apart from the language the system
// resolves to, and reports the tag kept even where the app is not written
// in it and shows another. It is the language saved in an earlier run
// until SetLocale chooses another. While ETCH_LOCALE is set, it is that
// language, until SetLocale chooses another as the app runs, for that run.
// The pseudo locales en-XA and ar-XB are reported as they are.
//
// It is safe from any goroutine. Off the main thread it waits for it, so
// that it reports the SetLocale calls made before it, from any goroutine,
// which the main thread runs in turn; before Run it waits for Run, as
// Locale does.
func ChosenLocale() string {
	tag, ran := "", false
	host.OnMain(func() {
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
func OnLocaleChanged(fn func(locale string)) (off func()) {
	return locales.onLocaleChanged.Add(fn, false)
}

// Region returns the user's regional formats, as the system's settings
// have them, with the changes the user made: the locale of the formats,
// which may be another language's than the app's (an English app reading
// German dates for a reader in Germany), the first day of the week and
// the hour cycle. macOS and Windows report changes while the app runs
// (OnRegionChanged); Linux reads the environment (LC_TIME, LC_ALL, LANG)
// once.
func CurrentRegion() Region {
	return shown().region
}

// OnRegionChanged calls fn on the main thread with the user's regional
// formats when they change. It returns a function that stops the
// listener.
func OnRegionChanged(fn func(Region)) (off func()) {
	return locales.onRegionChanged.Add(fn, false)
}

// IsRTL reports whether the app is laid out right to left: as the
// language it shows is written, unless ETCH_DIRECTION ("rtl" or "ltr")
// overrides it for layout testing.
func IsRTL() bool {
	switch os.Getenv("ETCH_DIRECTION") {
	case "rtl":
		return true
	case "ltr":
		return false
	}
	return isRTLLocale(Locale())
}

// SetDevOverride sets or clears a transient developer locale override (e.g.
// "ja", "zh-Hans", "en-XA", "ar-XB", or "" to clear). Unlike SetLocale, it is
// never saved to disk or system defaults.
func SetDevOverride(tag string) error {
	normalized := ""
	if strings.TrimSpace(tag) != "" {
		if normalized = normalizeLocale(tag); normalized == "" {
			return fmt.Errorf("etch/sys/locale: invalid locale tag %q", tag)
		}
	}
	apply := func() {
		locales.mu.Lock()
		locales.devOverride = normalized
		locales.fallback.Store(nil)
		locales.mu.Unlock()
		if host.Backend != nil && host.Initialized != nil && host.Initialized() && host.Backend() != nil {
			updateLocale(true)
		}
	}
	if host.IsMainThread != nil && host.PostMain != nil && host.Initialized != nil && host.Initialized() {
		if host.IsMainThread() {
			apply()
		} else {
			done := make(chan struct{})
			if !host.PostMain(func() {
				defer close(done)
				apply()
			}) {
				apply()
			} else {
				<-done
			}
		}
	} else {
		apply()
	}
	return nil
}

// DevOverride returns the active transient developer locale override, or "".
func DevOverride() string {
	locales.mu.Lock()
	defer locales.mu.Unlock()
	return locales.devOverride
}

// shown returns what the app shows, working it out on the main thread the first time.
func shown() *shownLocale {
	if s := locales.shown.Load(); s != nil {
		return s
	}
	if host.Backend != nil && host.OnMain != nil && host.Initialized != nil && host.Initialized() && host.Backend() != nil {
		var res *shownLocale
		host.OnMain(func() {
			if s := locales.shown.Load(); s != nil {
				res = s
				return
			}
			updateLocale(false)
			res = locales.shown.Load()
		})
		if res != nil {
			return res
		}
	}
	return fallbackShown()
}

func fallbackShown() *shownLocale {
	env := os.Getenv("ETCH_LOCALE")
	if fc := locales.fallback.Load(); fc != nil && fc.env == env {
		return fc.shown
	}
	locales.mu.Lock()
	eff := locales.devOverride
	if eff == "" {
		eff = locales.override
	}
	if eff == "" {
		if envTag := normalizeLocale(env); envTag != "" {
			eff = envTag
		}
	}
	loc := resolveLocale(eff, nil, appLanguages(locales.languages))
	s := &shownLocale{locale: loc}
	locales.fallback.Store(&fallbackCache{env: env, shown: s})
	locales.mu.Unlock()
	return s
}

// startLocale tells the backend the app's languages, once it runs. Main
// thread only.
func startLocale() {
	locales.mu.Lock()
	if !locales.chosen {
		// Read before Run, the saved language may have been looked for
		// under the name and paths the app had then: read it again where
		// they put it now.
		locales.loaded = false
	}
	locales.mu.Unlock()
	updateLocale(false)
	host.Backend().App().SetLanguages(webLanguages(locales.shown.Load()), IsRTL())
	// Menus made before the app knew its language took their roles'
	// labels in its own language.
	if host.RefreshMenus != nil {
		host.RefreshMenus()
	}
}

// localeChangedFromSystem tells the app that the user's languages or
// formats may have changed.
func localeChangedFromSystem() {
	host.PostMain(func() { updateLocale(true) })
}

// updateLocale works out what the app shows and, when tell is set and it
// changed, tells the windows, the menus, the backend and the listeners.
// Main thread only.
func updateLocale(tell bool) {
	loadLocale()
	ctl := host.Backend().App()
	next := &shownLocale{preferred: normalizeTags(ctl.PreferredLanguages())}
	locales.mu.Lock()
	eff := locales.devOverride
	if eff == "" {
		eff = locales.override
	}
	next.locale = resolveLocale(eff, next.preferred, appLanguages(locales.languages))
	locales.mu.Unlock()
	next.region = regionOf(ctl.Region(), next.preferred)
	before := locales.shown.Swap(next)
	if before == nil || before.locale != next.locale {
		driver.SetTexts(platformTexts(next.locale))
	}
	if before == nil {
		return // nothing heard of a language before
	}
	localeChanged := before.locale != next.locale
	if (localeChanged || !slices.Equal(before.preferred, next.preferred)) && host.Initialized != nil && host.Initialized() {
		ctl.SetLanguages(webLanguages(next), IsRTL())
	}
	regionChanged := before.region != next.region
	if !tell || !localeChanged && !regionChanged {
		return
	}
	if host.ContentLocaleChanged != nil {
		host.ContentLocaleChanged()
	}
	if localeChanged {
		if host.RefreshMenus != nil {
			host.RefreshMenus()
		}
		host.Fire1(&locales.onLocaleChanged, next.locale)
	}
	if regionChanged {
		host.Fire1(&locales.onRegionChanged, next.region)
	}
}

func platformTexts(loc string) driver.Texts {
	tx := l10n.In(loc)
	return driver.Texts{
		OK:           tx.Ok(),
		Cancel:       tx.Cancel(),
		Open:         tx.Open(),
		Save:         tx.Save(),
		SelectFolder: tx.SelectFolder(),
		About:        tx.MenuAbout("\x00"),
		NotAFolder:   tx.NotAFolder(),
	}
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
	locales.fallback.Store(nil)
	locales.mu.Unlock()
}

// savedLocale returns the language the app saved, where the system keeps
// it or in the file. Main thread only.
func savedLocale() string {
	if tag, kept := host.Backend().App().SavedLocale(); kept {
		return tag
	}
	return readLocaleFile()
}

// saveLocale keeps the language the app chose, "" for none. Main thread
// only.
func saveLocale(tag string) {
	if !host.Backend().App().SaveLocale(tag) {
		writeLocaleFile(tag)
	}
}

const localeFile = "locale"

func localeFilePath() (string, error) {
	if host.AppPath != nil {
		dir, err := host.AppPath(host.PathUserData)
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, localeFile), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	name := "etch"
	if host.AppName != nil {
		if n := host.AppName(); n != "" {
			name = n
		}
	}
	return filepath.Join(dir, name, localeFile), nil
}

func readLocaleFile() string {
	path, err := localeFilePath()
	if err != nil {
		return ""
	}
	data, err := appfile.Read(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeLocaleFile(tag string) {
	path, err := localeFilePath()
	if err != nil {
		return
	}
	if tag == "" {
		_ = os.Remove(path)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = appfile.Write(path, func(w io.Writer) error {
		_, err := io.WriteString(w, tag+"\n")
		return err
	})
}

// regionOf returns the formats of the system, with sensible defaults when omitted.
func regionOf(r driver.Region, preferred []string) Region {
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
	basePart, kwPart, hasKW := strings.Cut(locale, "@")
	if hasKW {
		var rg string
		for _, kw := range strings.Split(kwPart, ";") {
			if k, v, ok := strings.Cut(kw, "="); ok && strings.EqualFold(k, "rg") {
				rg = v
				break
			}
		}
		if len(rg) >= 2 {
			if baseTag, ok := parseLocaleTag(basePart); ok {
				if reg, err := language.ParseRegion(rg[:2]); err == nil {
					b, _ := baseTag.Base()
					s, conf := baseTag.Script()
					var parts []any
					parts = append(parts, b)
					if conf == language.Exact {
						parts = append(parts, s)
					}
					parts = append(parts, reg)
					if tag, err := language.Compose(parts...); err == nil {
						return tag.String()
					}
				}
			}
		}
	}
	return normalizeLocale(basePart)
}

// regionCode returns the region of a normalized tag, as "GB" of "en-GB",
// or "" without one.
func regionCode(tag string) string {
	t, ok := parseLocaleTag(tag)
	if !ok {
		return ""
	}
	if r, conf := t.Region(); conf != language.No {
		return r.String()
	}
	return ""
}

func parseLocaleTag(s string) (language.Tag, bool) {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, ".@"); i >= 0 {
		s = s[:i]
	}
	switch strings.ToLower(s) {
	case "", "c", "posix":
		return language.Und, false
	}
	tag, err := language.Parse(s)
	if err != nil || tag == language.Und {
		return language.Und, false
	}
	if _, conf := tag.Base(); conf == language.No {
		return language.Und, false
	}
	return tag, true
}

func normalizeLocale(s string) string {
	tag, ok := parseLocaleTag(s)
	if !ok {
		return ""
	}
	return tag.String()
}

func isPseudoLocale(tag string) bool {
	return strings.EqualFold(tag, "en-XA") || strings.EqualFold(tag, "ar-XB")
}

func isRTLLocale(tag string) bool {
	if strings.EqualFold(tag, "ar-XB") {
		return true
	}
	t, ok := parseLocaleTag(tag)
	if !ok {
		return false
	}
	if s, conf := t.Script(); conf == language.Exact {
		return s.String() == "Arab" || s.String() == "Hebr" || s.String() == "Syrc" || s.String() == "Thaa"
	}
	base, _ := t.Base()
	switch base.String() {
	case "ar", "he", "fa", "ur", "ps", "sd", "ug", "yi", "ckb", "dv":
		return true
	}
	return false
}

func matchLocale(want, supported []string) string {
	if len(want) == 0 || len(supported) == 0 {
		return ""
	}
	var supTags []language.Tag
	supIdx := make([]int, 0, len(supported))
	for i, s := range supported {
		if t, ok := parseLocaleTag(s); ok {
			supTags = append(supTags, t)
			supIdx = append(supIdx, i)
		}
	}
	if len(supTags) == 0 {
		return ""
	}
	matcher := language.NewMatcher(supTags)
	for _, w := range want {
		wt, ok := parseLocaleTag(w)
		if !ok {
			continue
		}
		_, idx, conf := matcher.Match(wt)
		if conf != language.No {
			return supported[supIdx[idx]]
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
