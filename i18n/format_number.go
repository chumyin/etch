package i18n

import (
	"math"
	"strconv"
	"strings"
)

// NumberOptions configures decimal and compact formatting in FormatNumber.
type NumberOptions struct {
	MinFractionDigits int
	MaxFractionDigits int
	UseGrouping       *bool
	Compact           bool
}

type numberSymbols struct {
	group   string
	decimal string
}

func symbolsForLocale(locale string) numberSymbols {
	base := pluralBase(locale)
	switch base {
	case "de", "es", "it", "pt", "nl", "tr", "da", "el", "ro", "vi", "id":
		return numberSymbols{group: ".", decimal: ","}
	case "fr", "ru", "uk", "pl", "cs", "sk", "fi", "sv", "nb", "nn", "no", "hu":
		return numberSymbols{group: "\u202f", decimal: ","}
	case "ar":
		return numberSymbols{group: ",", decimal: "."}
	default:
		return numberSymbols{group: ",", decimal: "."}
	}
}

// FormatInt formats an integer using locale-appropriate digit grouping.
func FormatInt(locale string, n int64) string {
	return formatGroupedInt(n, symbolsForLocale(locale).group)
}

func formatGroupedInt(n int64, groupSep string) string {
	neg := n < 0
	var digits string
	if neg {
		if n == math.MinInt64 {
			digits = "9223372036854775808"
		} else {
			var buf [20]byte
			b := strconv.AppendInt(buf[:0], -n, 10)
			digits = string(b)
		}
	} else {
		var buf [20]byte
		b := strconv.AppendInt(buf[:0], n, 10)
		digits = string(b)
	}
	if len(digits) <= 3 || groupSep == "" {
		if !neg {
			return digits
		}
		return "-" + digits
	}
	var out [40]byte
	pos := 0
	if neg {
		out[pos] = '-'
		pos++
	}
	rem := len(digits) % 3
	if rem > 0 {
		pos += copy(out[pos:], digits[:rem])
		if rem < len(digits) {
			pos += copy(out[pos:], groupSep)
		}
	}
	for i := rem; i < len(digits); i += 3 {
		pos += copy(out[pos:], digits[i:i+3])
		if i+3 < len(digits) {
			pos += copy(out[pos:], groupSep)
		}
	}
	return string(out[:pos])
}

// FormatNumber formats v according to opts and locale symbols.
func FormatNumber(locale string, v float64, opts NumberOptions) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "∞"
	}
	if math.IsInf(v, -1) {
		return "-∞"
	}
	if opts.Compact {
		return formatCompactNumber(locale, v, opts)
	}
	syms := symbolsForLocale(locale)
	useGroup := true
	if opts.UseGrouping != nil {
		useGroup = *opts.UseGrouping
	}
	groupSep := syms.group
	if !useGroup {
		groupSep = ""
	}

	minFrac := max(opts.MinFractionDigits, 0)
	maxFrac := opts.MaxFractionDigits
	if maxFrac <= 0 && opts.MaxFractionDigits == 0 && minFrac == 0 {
		maxFrac = 3
	}
	if maxFrac < minFrac {
		maxFrac = minFrac
	}

	neg := math.Signbit(v) && v != 0
	abs := math.Abs(v)
	raw := strconv.FormatFloat(abs, 'f', maxFrac, 64)
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	if hasDot {
		trimTo := maxFrac
		for trimTo > minFrac && trimTo > 0 && fracPart[trimTo-1] == '0' {
			trimTo--
		}
		fracPart = fracPart[:trimTo]
	}

	var b strings.Builder
	b.Grow(len(intPart) + len(fracPart) + 8)
	if neg {
		b.WriteByte('-')
	}
	writeGroupedDigits(&b, intPart, groupSep)
	if len(fracPart) > 0 {
		b.WriteString(syms.decimal)
		b.WriteString(fracPart)
	}
	return b.String()
}

func writeGroupedDigits(b *strings.Builder, digits, groupSep string) {
	if len(digits) <= 3 || groupSep == "" {
		b.WriteString(digits)
		return
	}
	rem := len(digits) % 3
	if rem > 0 {
		b.WriteString(digits[:rem])
		if rem < len(digits) {
			b.WriteString(groupSep)
		}
	}
	for i := rem; i < len(digits); i += 3 {
		b.WriteString(digits[i : i+3])
		if i+3 < len(digits) {
			b.WriteString(groupSep)
		}
	}
}

func formatCompactNumber(locale string, v float64, opts NumberOptions) string {
	abs := math.Abs(v)
	base := pluralBase(locale)
	switch base {
	case "ja", "zh":
		if abs >= 1e8 {
			opts.Compact = false
			if opts.MaxFractionDigits == 0 && opts.MinFractionDigits == 0 {
				opts.MaxFractionDigits = 1
			}
			unit := "億"
			if base == "zh" {
				unit = "亿"
				if strings.Contains(strings.ToLower(locale), "hant") || strings.Contains(strings.ToUpper(locale), "TW") || strings.Contains(strings.ToUpper(locale), "HK") {
					unit = "億"
				}
			}
			return FormatNumber(locale, v/1e8, opts) + unit
		}
		if abs >= 1e4 {
			opts.Compact = false
			if opts.MaxFractionDigits == 0 && opts.MinFractionDigits == 0 {
				opts.MaxFractionDigits = 1
			}
			unit := "万"
			if base == "zh" && (strings.Contains(strings.ToLower(locale), "hant") || strings.Contains(strings.ToUpper(locale), "TW") || strings.Contains(strings.ToUpper(locale), "HK")) {
				unit = "萬"
			}
			return FormatNumber(locale, v/1e4, opts) + unit
		}
	default:
		type scale struct {
			div    float64
			suffix string
		}
		for _, s := range []scale{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
			if abs >= s.div {
				opts.Compact = false
				if opts.MaxFractionDigits == 0 && opts.MinFractionDigits == 0 {
					opts.MaxFractionDigits = 1
				}
				return FormatNumber(locale, v/s.div, opts) + s.suffix
			}
		}
	}
	opts.Compact = false
	return FormatNumber(locale, v, opts)
}
