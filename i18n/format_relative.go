package i18n

import (
	"math"
)

// RelativeTimeUnit identifies the unit formatted by FormatRelativeTime.
type RelativeTimeUnit uint8

const (
	RelativeSecond RelativeTimeUnit = iota
	RelativeMinute
	RelativeHour
	RelativeDay
	RelativeWeek
	RelativeMonth
	RelativeYear
)

// RelativeTimeStyle selects verbosity for FormatRelativeTime.
type RelativeTimeStyle uint8

const (
	RelativeLong RelativeTimeStyle = iota
	RelativeShort
	RelativeNarrow
)

// RelativeTimeOptions configures relative time phrasing.
type RelativeTimeOptions struct {
	Auto  bool
	Style RelativeTimeStyle
}

// FormatRelativeTime formats value units relative to now (negative = past,
// positive = future). When Auto is true, values -1, 0, +1 return natural words
// such as "yesterday", "today", "last week", "now", etc.
func FormatRelativeTime(locale string, value float64, unit RelativeTimeUnit, opts RelativeTimeOptions) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		panic("etch/i18n: FormatRelativeTime value must be finite")
	}
	kind := dateKindFor(locale)
	if opts.Auto {
		if word, ok := relativeAutoWord(kind, value, unit); ok {
			return word
		}
	}
	past := math.Signbit(value) || value < 0
	abs := math.Abs(value)
	numStr := formatRelativeQty(locale, abs)
	return formatNumericRelative(kind, locale, abs, numStr, unit, opts.Style, past)
}

func formatRelativeQty(locale string, abs float64) string {
	if abs == math.Trunc(abs) && abs <= float64(math.MaxInt64) {
		return FormatInt(locale, int64(abs))
	}
	return FormatNumber(locale, abs, NumberOptions{MaxFractionDigits: 2})
}

func relativeAutoWord(kind string, value float64, unit RelativeTimeUnit) (string, bool) {
	if math.Abs(value-math.Round(value)) > 1e-6 {
		return "", false
	}
	iv := int(math.Round(value))
	if iv < -1 || iv > 1 {
		return "", false
	}
	switch kind {
	case "ja":
		switch unit {
		case RelativeSecond:
			if iv == 0 {
				return "今", true
			}
		case RelativeDay:
			switch iv {
			case -1:
				return "昨日", true
			case 0:
				return "今日", true
			case 1:
				return "明日", true
			}
		case RelativeWeek:
			switch iv {
			case -1:
				return "先週", true
			case 0:
				return "今週", true
			case 1:
				return "来週", true
			}
		case RelativeMonth:
			switch iv {
			case -1:
				return "先月", true
			case 0:
				return "今月", true
			case 1:
				return "来月", true
			}
		case RelativeYear:
			switch iv {
			case -1:
				return "昨年", true
			case 0:
				return "今年", true
			case 1:
				return "来年", true
			}
		}
	case "zh-Hans":
		switch unit {
		case RelativeSecond:
			if iv == 0 {
				return "现在", true
			}
		case RelativeDay:
			switch iv {
			case -1:
				return "昨天", true
			case 0:
				return "今天", true
			case 1:
				return "明天", true
			}
		case RelativeWeek:
			switch iv {
			case -1:
				return "上周", true
			case 0:
				return "本周", true
			case 1:
				return "下周", true
			}
		case RelativeMonth:
			switch iv {
			case -1:
				return "上个月", true
			case 0:
				return "本月", true
			case 1:
				return "下个月", true
			}
		case RelativeYear:
			switch iv {
			case -1:
				return "去年", true
			case 0:
				return "今年", true
			case 1:
				return "明年", true
			}
		}
	case "zh-Hant":
		switch unit {
		case RelativeSecond:
			if iv == 0 {
				return "現在", true
			}
		case RelativeDay:
			switch iv {
			case -1:
				return "昨天", true
			case 0:
				return "今天", true
			case 1:
				return "明天", true
			}
		case RelativeWeek:
			switch iv {
			case -1:
				return "上週", true
			case 0:
				return "本週", true
			case 1:
				return "下週", true
			}
		case RelativeMonth:
			switch iv {
			case -1:
				return "上個月", true
			case 0:
				return "本月", true
			case 1:
				return "下個月", true
			}
		case RelativeYear:
			switch iv {
			case -1:
				return "去年", true
			case 0:
				return "今年", true
			case 1:
				return "明年", true
			}
		}
	case "de":
		switch unit {
		case RelativeSecond:
			if iv == 0 {
				return "jetzt", true
			}
		case RelativeDay:
			switch iv {
			case -1:
				return "gestern", true
			case 0:
				return "heute", true
			case 1:
				return "morgen", true
			}
		case RelativeWeek:
			switch iv {
			case -1:
				return "letzte Woche", true
			case 0:
				return "diese Woche", true
			case 1:
				return "nächste Woche", true
			}
		case RelativeMonth:
			switch iv {
			case -1:
				return "letzten Monat", true
			case 0:
				return "diesen Monat", true
			case 1:
				return "nächsten Monat", true
			}
		case RelativeYear:
			switch iv {
			case -1:
				return "letztes Jahr", true
			case 0:
				return "dieses Jahr", true
			case 1:
				return "nächstes Jahr", true
			}
		}
	case "fr":
		switch unit {
		case RelativeSecond:
			if iv == 0 {
				return "maintenant", true
			}
		case RelativeDay:
			switch iv {
			case -1:
				return "hier", true
			case 0:
				return "aujourd’hui", true
			case 1:
				return "demain", true
			}
		case RelativeWeek:
			switch iv {
			case -1:
				return "la semaine dernière", true
			case 0:
				return "cette semaine", true
			case 1:
				return "la semaine prochaine", true
			}
		case RelativeMonth:
			switch iv {
			case -1:
				return "le mois dernier", true
			case 0:
				return "ce mois-ci", true
			case 1:
				return "le mois prochain", true
			}
		case RelativeYear:
			switch iv {
			case -1:
				return "l’année dernière", true
			case 0:
				return "cette année", true
			case 1:
				return "l’année prochaine", true
			}
		}
	case "es":
		switch unit {
		case RelativeSecond:
			if iv == 0 {
				return "ahora", true
			}
		case RelativeDay:
			switch iv {
			case -1:
				return "ayer", true
			case 0:
				return "hoy", true
			case 1:
				return "mañana", true
			}
		case RelativeWeek:
			switch iv {
			case -1:
				return "la semana pasada", true
			case 0:
				return "esta semana", true
			case 1:
				return "la próxima semana", true
			}
		case RelativeMonth:
			switch iv {
			case -1:
				return "el mes pasado", true
			case 0:
				return "este mes", true
			case 1:
				return "el próximo mes", true
			}
		case RelativeYear:
			switch iv {
			case -1:
				return "el año pasado", true
			case 0:
				return "este año", true
			case 1:
				return "el próximo año", true
			}
		}
	default:
		switch unit {
		case RelativeSecond:
			if iv == 0 {
				return "now", true
			}
		case RelativeDay:
			switch iv {
			case -1:
				return "yesterday", true
			case 0:
				return "today", true
			case 1:
				return "tomorrow", true
			}
		case RelativeWeek:
			switch iv {
			case -1:
				return "last week", true
			case 0:
				return "this week", true
			case 1:
				return "next week", true
			}
		case RelativeMonth:
			switch iv {
			case -1:
				return "last month", true
			case 0:
				return "this month", true
			case 1:
				return "next month", true
			}
		case RelativeYear:
			switch iv {
			case -1:
				return "last year", true
			case 0:
				return "this year", true
			case 1:
				return "next year", true
			}
		}
	}
	return "", false
}

func formatNumericRelative(kind, locale string, abs float64, numStr string, unit RelativeTimeUnit, style RelativeTimeStyle, past bool) string {
	switch kind {
	case "ja":
		u := [7]string{"秒", "分", "時間", "日", "週間", "か月", "年"}[unit]
		if past {
			return numStr + u + "前"
		}
		return numStr + u + "後"
	case "zh-Hans":
		u := [7]string{"秒钟", "分钟", "小时", "天", "周", "个月", "年"}[unit]
		if past {
			return numStr + u + "前"
		}
		return numStr + u + "后"
	case "zh-Hant":
		u := [7]string{"秒", "分鐘", "小時", "天", "週", "個月", "年"}[unit]
		if past {
			return numStr + u + "前"
		}
		return numStr + u + "後"
	case "ko":
		u := [7]string{"초", "분", "시간", "일", "주", "개월", "년"}[unit]
		if past {
			return numStr + u + " 전"
		}
		return numStr + u + " 후"
	case "de":
		isOne := PluralCategory(locale, abs) == PluralOne
		u := [7][2]string{
			{"Sekunde", "Sekunden"}, {"Minute", "Minuten"}, {"Stunde", "Stunden"},
			{"Tag", "Tagen"}, {"Woche", "Wochen"}, {"Monat", "Monaten"}, {"Jahr", "Jahren"},
		}[unit]
		if !past {
			u = [7][2]string{
				{"Sekunde", "Sekunden"}, {"Minute", "Minuten"}, {"Stunde", "Stunden"},
				{"Tag", "Tage"}, {"Woche", "Wochen"}, {"Monat", "Monate"}, {"Jahr", "Jahre"},
			}[unit]
		}
		word := u[1]
		if isOne {
			word = u[0]
		}
		if past {
			return "vor " + numStr + " " + word
		}
		return "in " + numStr + " " + word
	case "fr":
		isOne := PluralCategory(locale, abs) == PluralOne
		u := [7][2]string{
			{"seconde", "secondes"}, {"minute", "minutes"}, {"heure", "heures"},
			{"jour", "jours"}, {"semaine", "semaines"}, {"mois", "mois"}, {"an", "ans"},
		}[unit]
		word := u[1]
		if isOne {
			word = u[0]
		}
		if past {
			return "il y a " + numStr + " " + word
		}
		return "dans " + numStr + " " + word
	case "es":
		isOne := PluralCategory(locale, abs) == PluralOne
		u := [7][2]string{
			{"segundo", "segundos"}, {"minuto", "minutos"}, {"hora", "horas"},
			{"día", "días"}, {"semana", "semanas"}, {"mes", "meses"}, {"año", "años"},
		}[unit]
		word := u[1]
		if isOne {
			word = u[0]
		}
		if past {
			return "hace " + numStr + " " + word
		}
		return "dentro de " + numStr + " " + word
	default:
		isOne := PluralCategory(locale, abs) == PluralOne
		var word string
		switch style {
		case RelativeShort:
			word = [7][2]string{
				{"sec.", "sec."}, {"min.", "min."}, {"hr.", "hr."},
				{"day", "days"}, {"wk.", "wk."}, {"mo.", "mo."}, {"yr.", "yr."},
			}[unit][boolIdx(!isOne)]
		case RelativeNarrow:
			if past {
				return numStr + [7]string{"s", "m", "h", "d", "w", "mo", "y"}[unit] + " ago"
			}
			return "in " + numStr + [7]string{"s", "m", "h", "d", "w", "mo", "y"}[unit]
		default:
			word = [7][2]string{
				{"second", "seconds"}, {"minute", "minutes"}, {"hour", "hours"},
				{"day", "days"}, {"week", "weeks"}, {"month", "months"}, {"year", "years"},
			}[unit][boolIdx(!isOne)]
		}
		if past {
			return numStr + " " + word + " ago"
		}
		return "in " + numStr + " " + word
	}
}

func boolIdx(b bool) int {
	if b {
		return 1
	}
	return 0
}
