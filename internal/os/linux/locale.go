//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"os"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/internal/os/driver"
)

// The languages and regional formats of the user are those of the
// environment, as gettext and glibc read them: no setting of the desktop
// changes them while the app runs.

// PreferredLanguages returns the languages of the environment as gettext
// reads them: LANGUAGE, a list separated by colons, unless the locale is C,
// then the locale of messages, LC_ALL, LC_MESSAGES or LANG.
func (a appController) PreferredLanguages() []string {
	locale := envLocale("LC_MESSAGES")
	var out []string
	if locale != "" {
		for _, l := range strings.Split(os.Getenv("LANGUAGE"), ":") {
			if l != "" {
				out = append(out, l)
			}
		}
		out = append(out, locale)
	}
	return out
}

// rawEnvLocale returns the locale of a category as glibc reads the
// environment: LC_ALL, then the category's variable, then LANG.
func rawEnvLocale(category string) string {
	for _, env := range []string{"LC_ALL", category, "LANG"} {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	return ""
}

// envLocale returns the locale of a category as gettext reads it, returning ""
// for the C / POSIX locale (where LANGUAGE is ignored).
func envLocale(category string) string {
	v := rawEnvLocale(category)
	if v == "C" || v == "POSIX" || strings.HasPrefix(v, "C.") {
		return ""
	}
	return v
}

// SavedLocale and SaveLocale leave the app's language to the core's file.
func (a appController) SavedLocale() (string, bool) { return "", false }
func (a appController) SaveLocale(string) bool      { return false }

// SetLanguages is a no-op on Linux; Etch lays out its own surfaces directly.
func (a appController) SetLanguages(tags []string, rtl bool) {}

// Region returns the formats of LC_TIME, as glibc has them for the
// environment's locale: the first day of the week and the hour cycle of
// its time format. A libc without them, as musl, or a locale the system
// has not generated, leaves them to the core.
func (a appController) Region() driver.Region {
	locale := rawEnvLocale("LC_TIME")
	if locale == "" {
		return driver.Region{FirstWeekday: -1}
	}
	regionCache.mu.Lock()
	if regionCache.valid && regionCache.locale == locale {
		r := regionCache.region
		regionCache.mu.Unlock()
		return r
	}
	regionCache.mu.Unlock()

	r := computeRegion(locale)

	regionCache.mu.Lock()
	regionCache.locale = locale
	regionCache.region = r
	regionCache.valid = true
	regionCache.mu.Unlock()
	return r
}

var regionCache struct {
	mu     sync.Mutex
	valid  bool
	locale string
	region driver.Region
}

func computeRegion(locale string) driver.Region {
	r := driver.Region{Locale: locale, FirstWeekday: -1}
	langinfo.once.Do(loadLanginfo)
	if langinfo.newlocale == nil {
		return r
	}
	loc := langinfo.newlocale(lcTimeMask, "", 0)
	if loc == 0 {
		return r // not generated
	}
	defer langinfo.freelocale(loc)
	if f := langinfo.get(tFmt, loc); f != 0 {
		r.HourCycle = hourCycleOf(goString(f))
	}
	// _NL_TIME_FIRST_WEEKDAY counts from _NL_TIME_WEEK_1STDAY, a date: 1
	// is the day of that date, Sunday for 19971130 and Monday for
	// 19971201, as GTK's calendar reads them.
	if first := langinfo.get(nlTimeFirstWeekday, loc); first != 0 {
		day := int(*(*byte)(cptr(first)))
		start := -1
		switch uint32(langinfo.get(nlTimeWeek1stDay, loc)) {
		case nlTimeWeekOriginSunday:
			start = 0
		case nlTimeWeekOriginMonday:
			start = 1
		}
		if start >= 0 && day >= 1 && day <= 7 {
			r.FirstWeekday = (start + day - 1) % 7
		}
	}
	return r
}

// Items of nl_langinfo for LC_TIME in glibc: _NL_ITEM(LC_TIME, index).
const (
	lcTimeCategory         = 2 // LC_TIME in glibc and musl
	lcTimeMask             = 1 << lcTimeCategory
	tFmt                   = lcTimeCategory<<16 | 42
	nlTimeWeek1stDay       = lcTimeCategory<<16 | 102
	nlTimeFirstWeekday     = lcTimeCategory<<16 | 104
	nlTimeWeekOriginSunday = 19971130
	nlTimeWeekOriginMonday = 19971201
)

// langinfoLib is libc's locale objects, bound once.
type langinfoLib struct {
	once       sync.Once
	newlocale  func(mask int32, locale string, base uintptr) uintptr
	freelocale func(loc uintptr)
	langinfoL  uintptr
}

var langinfo langinfoLib

func loadLanginfo() {
	sym := func(name string) uintptr {
		p, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return 0
		}
		return p
	}
	n, f, l := sym("newlocale"), sym("freelocale"), sym("nl_langinfo_l")
	if n == 0 || f == 0 || l == 0 {
		return
	}
	purego.RegisterFunc(&langinfo.newlocale, n)
	purego.RegisterFunc(&langinfo.freelocale, f)
	langinfo.langinfoL = l
}

// get calls nl_langinfo_l, whose result is a string, or for some items a
// number, in a pointer.
func (l *langinfoLib) get(item int, loc uintptr) uintptr {
	r, _, _ := purego.SyscallN(l.langinfoL, uintptr(item), loc)
	if r != 0 && item != nlTimeWeek1stDay && *(*byte)(cptr(r)) == 0 {
		return 0 // an empty string: an item the libc has not
	}
	return r
}

func cptr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	base := cptr(p)
	n := 0
	for *(*byte)(unsafe.Add(base, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(base), n))
}

// hourCycleOf returns the hour cycle of a strftime format: 12 for %I, %l
// and %r, 24 for %H, %k, %R and %T, 0 for none.
func hourCycleOf(format string) int {
	for i := 0; i+1 < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		// Flags and modifiers between % and the conversion.
		for i < len(format) && strings.IndexByte("_-0^#EO", format[i]) >= 0 {
			i++
		}
		if i >= len(format) {
			break
		}
		switch format[i] {
		case 'I', 'l', 'r':
			return 12
		case 'H', 'k', 'R', 'T':
			return 24
		}
	}
	return 0
}
