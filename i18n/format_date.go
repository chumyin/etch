package i18n

import (
	"strconv"
	"strings"
	"time"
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
}

type dateLocale struct {
	weekdaysLong  [7]string
	weekdaysShort [7]string
	monthsShort   [12]string
	monthsLong    [12]string
	am, pm        string
}

var (
	enDates = dateLocale{
		weekdaysLong:  [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
		weekdaysShort: [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
		monthsShort:   [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
		monthsLong:    [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
		am:            "AM",
		pm:            "PM",
	}
	jaDates = dateLocale{
		weekdaysLong:  [7]string{"日曜日", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日"},
		weekdaysShort: [7]string{"日", "月", "火", "水", "木", "金", "土"},
		am:            "午前",
		pm:            "午後",
	}
	zhHansDates = dateLocale{
		weekdaysLong:  [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"},
		weekdaysShort: [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"},
		am:            "上午",
		pm:            "下午",
	}
	zhHantDates = dateLocale{
		weekdaysLong:  [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"},
		weekdaysShort: [7]string{"週日", "週一", "週二", "週三", "週四", "週五", "週六"},
		am:            "上午",
		pm:            "下午",
	}
	deDates = dateLocale{
		weekdaysLong:  [7]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
		weekdaysShort: [7]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"},
		monthsShort:   [12]string{"Jan", "Feb", "Mär", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"},
		monthsLong:    [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
	}
	frDates = dateLocale{
		weekdaysLong:  [7]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"},
		weekdaysShort: [7]string{"dim.", "lun.", "mar.", "mer.", "jeu.", "ven.", "sam."},
		monthsShort:   [12]string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."},
		monthsLong:    [12]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"},
	}
	esDates = dateLocale{
		weekdaysLong:  [7]string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"},
		weekdaysShort: [7]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"},
		monthsShort:   [12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"},
		monthsLong:    [12]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
	}
	koDates = dateLocale{
		weekdaysLong:  [7]string{"일요일", "월요일", "화요일", "수요일", "목요일", "금요일", "토요일"},
		weekdaysShort: [7]string{"일", "월", "화", "수", "목", "금", "토"},
		am:            "오전",
		pm:            "오후",
	}
)

func dateKindFor(locale string) string {
	n := stripExtensions(Normalize(locale))
	switch {
	case n == "zh-Hant" || strings.HasPrefix(n, "zh-Hant-") || n == "zh-TW" || n == "zh-HK" || n == "zh-MO":
		return "zh-Hant"
	case strings.HasPrefix(n, "zh"):
		return "zh-Hans"
	case strings.HasPrefix(n, "ja"):
		return "ja"
	case strings.HasPrefix(n, "ko"):
		return "ko"
	case strings.HasPrefix(n, "de"):
		return "de"
	case strings.HasPrefix(n, "fr"):
		return "fr"
	case strings.HasPrefix(n, "es"):
		return "es"
	default:
		return "en"
	}
}

func dateLocaleData(kind string) *dateLocale {
	switch kind {
	case "ja":
		return &jaDates
	case "zh-Hans":
		return &zhHansDates
	case "zh-Hant":
		return &zhHantDates
	case "ko":
		return &koDates
	case "de":
		return &deDates
	case "fr":
		return &frDates
	case "es":
		return &esDates
	default:
		return &enDates
	}
}

// FormatDate formats t in a deterministic localized representation using opts.
func FormatDate(locale string, t time.Time, opts DateOptions) string {
	kind := dateKindFor(locale)
	d := dateLocaleData(kind)
	if opts.Skeleton != "" {
		return formatDateSkeleton(kind, d, t, opts.Skeleton)
	}
	dateStr := formatDateStyle(kind, d, t, opts.Date)
	timeStr := formatTimeStyle(kind, d, t, opts.Time)
	switch {
	case dateStr != "" && timeStr != "":
		if kind == "ja" || kind == "zh-Hans" || kind == "zh-Hant" {
			return dateStr + " " + timeStr
		}
		return dateStr + ", " + timeStr
	case dateStr != "":
		return dateStr
	case timeStr != "":
		return timeStr
	default:
		return formatDateStyle(kind, d, t, StyleMedium)
	}
}

func formatDateSkeleton(kind string, d *dateLocale, t time.Time, skeleton string) string {
	yr := t.Year()
	mo := int(t.Month())
	day := t.Day()
	wd := int(t.Weekday())

	switch skeleton {
	case "Hm":
		return writeHHMM(t.Hour(), t.Minute())
	case "jm":
		return formatTimeStyle(kind, d, t, StyleShort)
	case "EEEE":
		return d.weekdaysLong[wd]
	case "E":
		return d.weekdaysShort[wd]
	case "MMMd":
		switch kind {
		case "ja", "zh-Hans", "zh-Hant":
			return strconv.Itoa(mo) + "月" + strconv.Itoa(day) + "日"
		case "ko":
			return strconv.Itoa(mo) + "월 " + strconv.Itoa(day) + "일"
		case "de":
			return strconv.Itoa(day) + ". " + d.monthsShort[mo-1]
		case "fr":
			return strconv.Itoa(day) + " " + d.monthsShort[mo-1]
		case "es":
			return strconv.Itoa(day) + " " + d.monthsShort[mo-1]
		default:
			return d.monthsShort[mo-1] + " " + strconv.Itoa(day)
		}
	case "Md":
		switch kind {
		case "ja", "zh-Hans", "zh-Hant", "en":
			return strconv.Itoa(mo) + "/" + strconv.Itoa(day)
		case "ko":
			return strconv.Itoa(mo) + ". " + strconv.Itoa(day) + "."
		default:
			return strconv.Itoa(day) + "/" + strconv.Itoa(mo)
		}
	case "yMMMM":
		switch kind {
		case "ja", "zh-Hans", "zh-Hant":
			return strconv.Itoa(yr) + "年" + strconv.Itoa(mo) + "月"
		case "ko":
			return strconv.Itoa(yr) + "년 " + strconv.Itoa(mo) + "월"
		case "es":
			return d.monthsLong[mo-1] + " de " + strconv.Itoa(yr)
		default:
			return d.monthsLong[mo-1] + " " + strconv.Itoa(yr)
		}
	case "yMMMEdHm":
		hm := writeHHMM(t.Hour(), t.Minute())
		switch kind {
		case "ja":
			return strconv.Itoa(yr) + "年" + strconv.Itoa(mo) + "月" + strconv.Itoa(day) + "日(" + d.weekdaysShort[wd] + ") " + hm
		case "zh-Hans":
			return strconv.Itoa(yr) + "年" + strconv.Itoa(mo) + "月" + strconv.Itoa(day) + "日" + d.weekdaysShort[wd] + " " + hm
		case "zh-Hant":
			return strconv.Itoa(yr) + "年" + strconv.Itoa(mo) + "月" + strconv.Itoa(day) + "日 " + d.weekdaysShort[wd] + " " + hm
		case "ko":
			return strconv.Itoa(yr) + "년 " + strconv.Itoa(mo) + "월 " + strconv.Itoa(day) + "일 (" + d.weekdaysShort[wd] + ") " + hm
		case "de":
			return d.weekdaysShort[wd] + ", " + strconv.Itoa(day) + ". " + d.monthsShort[mo-1] + " " + strconv.Itoa(yr) + ", " + hm
		case "fr":
			return d.weekdaysShort[wd] + " " + strconv.Itoa(day) + " " + d.monthsShort[mo-1] + " " + strconv.Itoa(yr) + ", " + hm
		case "es":
			return d.weekdaysShort[wd] + ", " + strconv.Itoa(day) + " " + d.monthsShort[mo-1] + " " + strconv.Itoa(yr) + ", " + hm
		default:
			return d.weekdaysShort[wd] + ", " + d.monthsShort[mo-1] + " " + strconv.Itoa(day) + ", " + strconv.Itoa(yr) + ", " + hm
		}
	case "yMMMd":
		return formatDateStyle(kind, d, t, StyleMedium)
	default:
		return formatDateStyle(kind, d, t, StyleMedium)
	}
}

func formatDateStyle(kind string, d *dateLocale, t time.Time, style DateStyle) string {
	yr := t.Year()
	mo := int(t.Month())
	day := t.Day()
	wd := int(t.Weekday())
	switch style {
	case StyleNone:
		return ""
	case StyleShort:
		switch kind {
		case "ja", "zh-Hans", "zh-Hant":
			return strconv.Itoa(yr) + "/" + strconv.Itoa(mo) + "/" + strconv.Itoa(day)
		case "de":
			return writeTwo(day) + "." + writeTwo(mo) + "." + writeTwo(yr%100)
		case "fr", "es":
			return writeTwo(day) + "/" + writeTwo(mo) + "/" + strconv.Itoa(yr)
		case "ko":
			return strconv.Itoa(yr%100) + ". " + strconv.Itoa(mo) + ". " + strconv.Itoa(day) + "."
		default:
			return strconv.Itoa(mo) + "/" + strconv.Itoa(day) + "/" + writeTwo(yr%100)
		}
	case StyleMedium:
		switch kind {
		case "ja", "zh-Hans", "zh-Hant":
			return strconv.Itoa(yr) + "年" + strconv.Itoa(mo) + "月" + strconv.Itoa(day) + "日"
		case "ko":
			return strconv.Itoa(yr) + ". " + strconv.Itoa(mo) + ". " + strconv.Itoa(day) + "."
		case "de":
			return writeTwo(day) + "." + writeTwo(mo) + "." + strconv.Itoa(yr)
		case "fr":
			return strconv.Itoa(day) + " " + d.monthsShort[mo-1] + " " + strconv.Itoa(yr)
		case "es":
			return strconv.Itoa(day) + " " + d.monthsShort[mo-1] + " " + strconv.Itoa(yr)
		default:
			return d.monthsShort[mo-1] + " " + strconv.Itoa(day) + ", " + strconv.Itoa(yr)
		}
	case StyleLong, StyleFull:
		prefix := ""
		if style == StyleFull {
			switch kind {
			case "ja":
				prefix = ""
			case "zh-Hans", "zh-Hant":
				prefix = ""
			case "ko":
				prefix = ""
			default:
				prefix = d.weekdaysLong[wd] + ", "
			}
		}
		switch kind {
		case "ja":
			base := strconv.Itoa(yr) + "年" + strconv.Itoa(mo) + "月" + strconv.Itoa(day) + "日"
			if style == StyleFull {
				return base + d.weekdaysLong[wd]
			}
			return base
		case "zh-Hans", "zh-Hant":
			base := strconv.Itoa(yr) + "年" + strconv.Itoa(mo) + "月" + strconv.Itoa(day) + "日"
			if style == StyleFull {
				return base + d.weekdaysLong[wd]
			}
			return base
		case "ko":
			base := strconv.Itoa(yr) + "년 " + strconv.Itoa(mo) + "월 " + strconv.Itoa(day) + "일"
			if style == StyleFull {
				return base + " " + d.weekdaysLong[wd]
			}
			return base
		case "de":
			return prefix + strconv.Itoa(day) + ". " + d.monthsLong[mo-1] + " " + strconv.Itoa(yr)
		case "fr":
			return prefix + strconv.Itoa(day) + " " + d.monthsLong[mo-1] + " " + strconv.Itoa(yr)
		case "es":
			return prefix + strconv.Itoa(day) + " de " + d.monthsLong[mo-1] + " de " + strconv.Itoa(yr)
		default:
			return prefix + d.monthsLong[mo-1] + " " + strconv.Itoa(day) + ", " + strconv.Itoa(yr)
		}
	}
	return ""
}

func formatTimeStyle(kind string, d *dateLocale, t time.Time, style DateStyle) string {
	if style == StyleNone {
		return ""
	}
	h, m, s := t.Hour(), t.Minute(), t.Second()
	switch kind {
	case "ja", "zh-Hans", "zh-Hant":
		base := strconv.Itoa(h) + ":" + writeTwo(m)
		if kind == "zh-Hans" || kind == "zh-Hant" {
			base = writeTwo(h) + ":" + writeTwo(m)
		}
		if style >= StyleMedium {
			base += ":" + writeTwo(s)
		}
		return base
	case "de", "fr", "es":
		base := writeTwo(h) + ":" + writeTwo(m)
		if style >= StyleMedium {
			base += ":" + writeTwo(s)
		}
		return base
	case "ko":
		ampm := d.am
		h12 := h % 12
		if h >= 12 {
			ampm = d.pm
		}
		if h12 == 0 {
			h12 = 12
		}
		base := ampm + " " + strconv.Itoa(h12) + ":" + writeTwo(m)
		if style >= StyleMedium {
			base += ":" + writeTwo(s)
		}
		return base
	default:
		ampm := d.am
		if h >= 12 {
			ampm = d.pm
		}
		h12 := h % 12
		if h12 == 0 {
			h12 = 12
		}
		base := strconv.Itoa(h12) + ":" + writeTwo(m)
		if style >= StyleMedium {
			base += ":" + writeTwo(s)
		}
		return base + " " + ampm
	}
}

func writeHHMM(h, m int) string {
	var buf [5]byte
	buf[0] = byte('0' + h/10)
	buf[1] = byte('0' + h%10)
	buf[2] = ':'
	buf[3] = byte('0' + m/10)
	buf[4] = byte('0' + m%10)
	return string(buf[:])
}

func writeTwo(n int) string {
	var buf [2]byte
	buf[0] = byte('0' + n/10)
	buf[1] = byte('0' + n%10)
	return string(buf[:])
}
