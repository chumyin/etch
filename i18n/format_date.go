package i18n

import (
	"strconv"
	"strings"
	"time"

	syslocale "github.com/ekesti/etch/sys/locale"
)

// DateStyle picks a standard localized date or time length.
type DateStyle uint8

const (
	StyleNone DateStyle = iota
	StyleShort
	StyleMedium
	StyleLong
	StyleFull
)

// DateOptions selects either standard Date/Time styles or a CLDR skeleton
// (such as "Hm", "EEEE", "MMMd", "yMMMd", "yMMMEdHm").
type DateOptions struct {
	Date     DateStyle
	Time     DateStyle
	Skeleton string
	// HourCycle overrides the clock cycle (12 or 24). Zero uses
	// sys/locale.CurrentRegion().HourCycle when set, falling back to the
	// locale's built-in convention.
	HourCycle int
}

type localeKind uint8

const (
	kindEn localeKind = iota
	kindJa
	kindZhHans
	kindZhHant
	kindKo
	kindDe
	kindFr
	kindEs
	kindCount
)

type dateLocale struct {
	weekdaysLong  [7]string
	weekdaysShort [7]string
	monthsShort   [12]string
	monthsLong    [12]string
	am, pm        string
}

var dateLocales = [kindCount]dateLocale{
	kindEn: {
		weekdaysLong:  [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
		weekdaysShort: [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
		monthsShort:   [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
		monthsLong:    [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
		am:            "AM",
		pm:            "PM",
	},
	kindJa: {
		weekdaysLong:  [7]string{"日曜日", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日"},
		weekdaysShort: [7]string{"日", "月", "火", "水", "木", "金", "土"},
		am:            "午前",
		pm:            "午後",
	},
	kindZhHans: {
		weekdaysLong:  [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"},
		weekdaysShort: [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"},
		am:            "上午",
		pm:            "下午",
	},
	kindZhHant: {
		weekdaysLong:  [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"},
		weekdaysShort: [7]string{"週日", "週一", "週二", "週三", "週四", "週五", "週六"},
		am:            "上午",
		pm:            "下午",
	},
	kindKo: {
		weekdaysLong:  [7]string{"일요일", "월요일", "화요일", "수요일", "목요일", "금요일", "토요일"},
		weekdaysShort: [7]string{"일", "월", "화", "수", "목", "금", "토"},
		am:            "오전",
		pm:            "오후",
	},
	kindDe: {
		weekdaysLong:  [7]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
		weekdaysShort: [7]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"},
		monthsShort:   [12]string{"Jan", "Feb", "Mär", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"},
		monthsLong:    [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
		am:            "AM",
		pm:            "PM",
	},
	kindFr: {
		weekdaysLong:  [7]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"},
		weekdaysShort: [7]string{"dim.", "lun.", "mar.", "mer.", "jeu.", "ven.", "sam."},
		monthsShort:   [12]string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."},
		monthsLong:    [12]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"},
		am:            "AM",
		pm:            "PM",
	},
	kindEs: {
		weekdaysLong:  [7]string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"},
		weekdaysShort: [7]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"},
		monthsShort:   [12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"},
		monthsLong:    [12]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
		am:            "AM",
		pm:            "PM",
	},
}

func dateKindFor(locale string) localeKind {
	if kind, ok := classifyCanonicalKind(locale); ok {
		return kind
	}
	n := stripExtensions(Normalize(locale))
	if kind, ok := classifyCanonicalKind(n); ok {
		return kind
	}
	return kindEn
}

func classifyCanonicalKind(locale string) (localeKind, bool) {
	switch locale {
	case "", "en", "en-US", "en-GB":
		return kindEn, true
	case "ja", "ja-JP":
		return kindJa, true
	case "zh-Hans", "zh", "zh-CN", "zh-SG", "zh-MY":
		return kindZhHans, true
	case "zh-Hant", "zh-TW", "zh-HK", "zh-MO":
		return kindZhHant, true
	case "ko", "ko-KR":
		return kindKo, true
	case "de", "de-DE":
		return kindDe, true
	case "fr", "fr-FR":
		return kindFr, true
	case "es", "es-ES":
		return kindEs, true
	}
	switch {
	case strings.HasPrefix(locale, "zh-Hant-") ||
		strings.HasPrefix(locale, "zh-TW-") ||
		strings.HasPrefix(locale, "zh-HK-") ||
		strings.HasPrefix(locale, "zh-MO-"):
		return kindZhHant, true
	case strings.HasPrefix(locale, "zh-"):
		return kindZhHans, true
	case strings.HasPrefix(locale, "ja-"):
		return kindJa, true
	case strings.HasPrefix(locale, "ko-"):
		return kindKo, true
	case strings.HasPrefix(locale, "de-"):
		return kindDe, true
	case strings.HasPrefix(locale, "fr-"):
		return kindFr, true
	case strings.HasPrefix(locale, "es-"):
		return kindEs, true
	case strings.HasPrefix(locale, "en-"):
		return kindEn, true
	}
	return kindEn, false
}

func resolveHourCycle(opts DateOptions) int {
	if opts.HourCycle == 12 || opts.HourCycle == 24 {
		return opts.HourCycle
	}
	if hc := syslocale.CurrentRegion().HourCycle; hc == 12 || hc == 24 {
		return hc
	}
	return 0
}

// FormatDate formats t in a deterministic localized representation using opts.
func FormatDate(locale string, t time.Time, opts DateOptions) string {
	kind := dateKindFor(locale)
	d := &dateLocales[kind]
	if opts.Skeleton != "" {
		switch opts.Skeleton {
		case "EEEE":
			return d.weekdaysLong[t.Weekday()]
		case "E":
			return d.weekdaysShort[t.Weekday()]
		}
		var raw [64]byte
		hc := 0
		if opts.Skeleton == "jm" {
			hc = resolveHourCycle(opts)
		}
		b := appendDateSkeleton(raw[:0], kind, d, t, opts.Skeleton, hc)
		return string(b)
	}
	var raw [64]byte
	b := raw[:0]
	hasDate := opts.Date != StyleNone
	hasTime := opts.Time != StyleNone
	switch {
	case hasDate && hasTime:
		b = appendDateStyle(b, kind, d, t, opts.Date)
		if kind == kindJa || kind == kindZhHans || kind == kindZhHant {
			b = append(b, ' ')
		} else {
			b = append(b, ", "...)
		}
		b = appendTimeStyle(b, kind, d, t, opts.Time, resolveHourCycle(opts))
	case hasDate:
		b = appendDateStyle(b, kind, d, t, opts.Date)
	case hasTime:
		b = appendTimeStyle(b, kind, d, t, opts.Time, resolveHourCycle(opts))
	default:
		b = appendDateStyle(b, kind, d, t, StyleMedium)
	}
	return string(b)
}

func appendDateSkeleton(b []byte, kind localeKind, d *dateLocale, t time.Time, skeleton string, hourCycle int) []byte {
	yr := t.Year()
	mo := int(t.Month())
	day := t.Day()
	wd := int(t.Weekday())

	switch skeleton {
	case "Hm":
		return appendHHMM(b, t.Hour(), t.Minute())
	case "jm":
		return appendTimeStyle(b, kind, d, t, StyleShort, hourCycle)
	case "EEEE":
		return append(b, d.weekdaysLong[wd]...)
	case "E":
		return append(b, d.weekdaysShort[wd]...)
	case "MMMd":
		switch kind {
		case kindJa, kindZhHans, kindZhHant:
			b = appendInt(b, mo)
			b = append(b, "月"...)
			b = appendInt(b, day)
			return append(b, "日"...)
		case kindKo:
			b = appendInt(b, mo)
			b = append(b, "월 "...)
			b = appendInt(b, day)
			return append(b, "일"...)
		case kindDe:
			b = appendInt(b, day)
			b = append(b, ". "...)
			return append(b, d.monthsShort[mo-1]...)
		case kindFr, kindEs:
			b = appendInt(b, day)
			b = append(b, ' ')
			return append(b, d.monthsShort[mo-1]...)
		default:
			b = append(b, d.monthsShort[mo-1]...)
			b = append(b, ' ')
			return appendInt(b, day)
		}
	case "Md":
		switch kind {
		case kindJa, kindZhHans, kindZhHant, kindEn:
			b = appendInt(b, mo)
			b = append(b, '/')
			return appendInt(b, day)
		case kindKo:
			b = appendInt(b, mo)
			b = append(b, ". "...)
			b = appendInt(b, day)
			return append(b, '.')
		default:
			b = appendInt(b, day)
			b = append(b, '/')
			return appendInt(b, mo)
		}
	case "yMMMM":
		switch kind {
		case kindJa, kindZhHans, kindZhHant:
			b = appendInt(b, yr)
			b = append(b, "年"...)
			b = appendInt(b, mo)
			return append(b, "月"...)
		case kindKo:
			b = appendInt(b, yr)
			b = append(b, "년 "...)
			b = appendInt(b, mo)
			return append(b, "월"...)
		case kindEs:
			b = append(b, d.monthsLong[mo-1]...)
			b = append(b, " de "...)
			return appendInt(b, yr)
		default:
			b = append(b, d.monthsLong[mo-1]...)
			b = append(b, ' ')
			return appendInt(b, yr)
		}
	case "yMMMEdHm":
		h, m := t.Hour(), t.Minute()
		switch kind {
		case kindJa:
			b = appendCJKDate(b, yr, mo, day)
			b = append(b, '(')
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ") "...)
			return appendHHMM(b, h, m)
		case kindZhHans:
			b = appendCJKDate(b, yr, mo, day)
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ' ')
			return appendHHMM(b, h, m)
		case kindZhHant:
			b = appendCJKDate(b, yr, mo, day)
			b = append(b, ' ')
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ' ')
			return appendHHMM(b, h, m)
		case kindKo:
			b = appendInt(b, yr)
			b = append(b, "년 "...)
			b = appendInt(b, mo)
			b = append(b, "월 "...)
			b = appendInt(b, day)
			b = append(b, "일 ("...)
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ") "...)
			return appendHHMM(b, h, m)
		case kindDe:
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ", "...)
			b = appendInt(b, day)
			b = append(b, ". "...)
			b = append(b, d.monthsShort[mo-1]...)
			b = append(b, ' ')
			b = appendInt(b, yr)
			b = append(b, ", "...)
			return appendHHMM(b, h, m)
		case kindFr:
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ' ')
			b = appendInt(b, day)
			b = append(b, ' ')
			b = append(b, d.monthsShort[mo-1]...)
			b = append(b, ' ')
			b = appendInt(b, yr)
			b = append(b, ", "...)
			return appendHHMM(b, h, m)
		case kindEs:
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ", "...)
			b = appendInt(b, day)
			b = append(b, ' ')
			b = append(b, d.monthsShort[mo-1]...)
			b = append(b, ' ')
			b = appendInt(b, yr)
			b = append(b, ", "...)
			return appendHHMM(b, h, m)
		default:
			b = append(b, d.weekdaysShort[wd]...)
			b = append(b, ", "...)
			b = append(b, d.monthsShort[mo-1]...)
			b = append(b, ' ')
			b = appendInt(b, day)
			b = append(b, ", "...)
			b = appendInt(b, yr)
			b = append(b, ", "...)
			return appendHHMM(b, h, m)
		}
	default:
		return appendDateStyle(b, kind, d, t, StyleMedium)
	}
}

func appendDateStyle(b []byte, kind localeKind, d *dateLocale, t time.Time, style DateStyle) []byte {
	yr := t.Year()
	mo := int(t.Month())
	day := t.Day()
	wd := int(t.Weekday())
	yr2 := yr % 100
	if yr2 < 0 {
		yr2 = -yr2
	}
	switch style {
	case StyleNone:
		return b
	case StyleShort:
		switch kind {
		case kindJa, kindZhHans, kindZhHant:
			b = appendInt(b, yr)
			b = append(b, '/')
			b = appendInt(b, mo)
			b = append(b, '/')
			return appendInt(b, day)
		case kindDe:
			b = appendTwo(b, day)
			b = append(b, '.')
			b = appendTwo(b, mo)
			b = append(b, '.')
			return appendTwo(b, yr2)
		case kindFr, kindEs:
			b = appendTwo(b, day)
			b = append(b, '/')
			b = appendTwo(b, mo)
			b = append(b, '/')
			return appendInt(b, yr)
		case kindKo:
			b = appendInt(b, yr2)
			b = append(b, ". "...)
			b = appendInt(b, mo)
			b = append(b, ". "...)
			b = appendInt(b, day)
			return append(b, '.')
		default:
			b = appendInt(b, mo)
			b = append(b, '/')
			b = appendInt(b, day)
			b = append(b, '/')
			return appendTwo(b, yr2)
		}
	case StyleMedium:
		switch kind {
		case kindJa, kindZhHans, kindZhHant:
			return appendCJKDate(b, yr, mo, day)
		case kindKo:
			b = appendInt(b, yr)
			b = append(b, ". "...)
			b = appendInt(b, mo)
			b = append(b, ". "...)
			b = appendInt(b, day)
			return append(b, '.')
		case kindDe:
			b = appendTwo(b, day)
			b = append(b, '.')
			b = appendTwo(b, mo)
			b = append(b, '.')
			return appendInt(b, yr)
		case kindFr, kindEs:
			b = appendInt(b, day)
			b = append(b, ' ')
			b = append(b, d.monthsShort[mo-1]...)
			b = append(b, ' ')
			return appendInt(b, yr)
		default:
			b = append(b, d.monthsShort[mo-1]...)
			b = append(b, ' ')
			b = appendInt(b, day)
			b = append(b, ", "...)
			return appendInt(b, yr)
		}
	case StyleLong, StyleFull:
		hasFullPrefix := style == StyleFull && kind != kindJa && kind != kindZhHans && kind != kindZhHant && kind != kindKo
		switch kind {
		case kindJa, kindZhHans, kindZhHant:
			b = appendCJKDate(b, yr, mo, day)
			if style == StyleFull {
				b = append(b, d.weekdaysLong[wd]...)
			}
			return b
		case kindKo:
			b = appendInt(b, yr)
			b = append(b, "년 "...)
			b = appendInt(b, mo)
			b = append(b, "월 "...)
			b = appendInt(b, day)
			b = append(b, "일"...)
			if style == StyleFull {
				b = append(b, ' ')
				b = append(b, d.weekdaysLong[wd]...)
			}
			return b
		case kindDe:
			if hasFullPrefix {
				b = append(b, d.weekdaysLong[wd]...)
				b = append(b, ", "...)
			}
			b = appendInt(b, day)
			b = append(b, ". "...)
			b = append(b, d.monthsLong[mo-1]...)
			b = append(b, ' ')
			return appendInt(b, yr)
		case kindFr:
			if hasFullPrefix {
				b = append(b, d.weekdaysLong[wd]...)
				b = append(b, ", "...)
			}
			b = appendInt(b, day)
			b = append(b, ' ')
			b = append(b, d.monthsLong[mo-1]...)
			b = append(b, ' ')
			return appendInt(b, yr)
		case kindEs:
			if hasFullPrefix {
				b = append(b, d.weekdaysLong[wd]...)
				b = append(b, ", "...)
			}
			b = appendInt(b, day)
			b = append(b, " de "...)
			b = append(b, d.monthsLong[mo-1]...)
			b = append(b, " de "...)
			return appendInt(b, yr)
		default:
			if hasFullPrefix {
				b = append(b, d.weekdaysLong[wd]...)
				b = append(b, ", "...)
			}
			b = append(b, d.monthsLong[mo-1]...)
			b = append(b, ' ')
			b = appendInt(b, day)
			b = append(b, ", "...)
			return appendInt(b, yr)
		}
	}
	return b
}

func appendTimeStyle(b []byte, kind localeKind, d *dateLocale, t time.Time, style DateStyle, hourCycle int) []byte {
	if style == StyleNone {
		return b
	}
	h, m, s := t.Hour(), t.Minute(), t.Second()
	use12 := hourCycle == 12 || (hourCycle == 0 && (kind == kindEn || kind == kindKo))
	if !use12 {
		if kind == kindJa {
			b = appendInt(b, h)
			b = append(b, ':')
			b = appendTwo(b, m)
		} else {
			b = appendHHMM(b, h, m)
		}
		if style >= StyleMedium {
			b = append(b, ':')
			b = appendTwo(b, s)
		}
		return b
	}
	ampm := d.am
	if h >= 12 {
		ampm = d.pm
	}
	h12 := h % 12
	if h12 == 0 {
		h12 = 12
	}
	switch kind {
	case kindKo:
		b = append(b, ampm...)
		b = append(b, ' ')
		b = appendInt(b, h12)
		b = append(b, ':')
		b = appendTwo(b, m)
		if style >= StyleMedium {
			b = append(b, ':')
			b = appendTwo(b, s)
		}
		return b
	case kindJa, kindZhHans, kindZhHant:
		b = append(b, ampm...)
		b = appendInt(b, h12)
		b = append(b, ':')
		b = appendTwo(b, m)
		if style >= StyleMedium {
			b = append(b, ':')
			b = appendTwo(b, s)
		}
		return b
	default:
		b = appendInt(b, h12)
		b = append(b, ':')
		b = appendTwo(b, m)
		if style >= StyleMedium {
			b = append(b, ':')
			b = appendTwo(b, s)
		}
		b = append(b, ' ')
		return append(b, ampm...)
	}
}

func appendCJKDate(b []byte, yr, mo, day int) []byte {
	b = appendInt(b, yr)
	b = append(b, "年"...)
	b = appendInt(b, mo)
	b = append(b, "月"...)
	b = appendInt(b, day)
	return append(b, "日"...)
}

func appendInt(b []byte, n int) []byte {
	return strconv.AppendInt(b, int64(n), 10)
}

func appendTwo(b []byte, n int) []byte {
	return append(b, byte('0'+n/10), byte('0'+n%10))
}

func appendHHMM(b []byte, h, m int) []byte {
	return append(b, byte('0'+h/10), byte('0'+h%10), ':', byte('0'+m/10), byte('0'+m%10))
}
