package i18n

import (
	"bytes"
	"math"
	"strconv"
	"strings"
)

// NumberOptions configures decimal and compact formatting in FormatNumber.
type NumberOptions struct {
	MinFractionDigits int
	MaxFractionDigits int
	// HasMaxFractionDigits forces MaxFractionDigits to be honored even when
	// it is zero (so 0 fractional digits can be expressed distinctly from the
	// default).
	HasMaxFractionDigits bool
	UseGrouping          *bool
	Compact              bool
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
	if n >= 0 && n < 100 {
		return strconv.Itoa(int(n))
	}
	groupSep := ""
	if n >= 1000 || n <= -1000 {
		groupSep = symbolsForLocale(locale).group
	}
	var raw [40]byte
	b := appendGroupedInt(raw[:0], n, groupSep)
	return string(b)
}

func appendGroupedInt(dst []byte, n int64, groupSep string) []byte {
	var digitBuf [20]byte
	var digits []byte
	neg := n < 0
	if neg {
		if n == math.MinInt64 {
			digits = []byte("9223372036854775808")
		} else {
			digits = strconv.AppendInt(digitBuf[:0], -n, 10)
		}
		dst = append(dst, '-')
	} else {
		digits = strconv.AppendInt(digitBuf[:0], n, 10)
	}
	return appendGroupedDigitBytes(dst, digits, groupSep)
}

func appendGroupedDigitBytes(dst, digits []byte, groupSep string) []byte {
	if len(digits) <= 3 || groupSep == "" {
		return append(dst, digits...)
	}
	rem := len(digits) % 3
	if rem > 0 {
		dst = append(dst, digits[:rem]...)
		if rem < len(digits) {
			dst = append(dst, groupSep...)
		}
	}
	for i := rem; i < len(digits); i += 3 {
		dst = append(dst, digits[i:i+3]...)
		if i+3 < len(digits) {
			dst = append(dst, groupSep...)
		}
	}
	return dst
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
	var raw [96]byte
	b := appendFormattedNumber(raw[:0], locale, v, opts)
	return string(b)
}

func appendFormattedNumber(dst []byte, locale string, v float64, opts NumberOptions) []byte {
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
	if !opts.HasMaxFractionDigits && maxFrac <= 0 && minFrac == 0 {
		maxFrac = 3
	}
	if maxFrac < minFrac {
		maxFrac = minFrac
	}

	neg := math.Signbit(v) && v != 0
	abs := math.Abs(v)

	var fraw [64]byte
	fbuf := strconv.AppendFloat(fraw[:0], abs, 'f', maxFrac, 64)
	intPart, fracPart, hasDot := bytes.Cut(fbuf, []byte{'.'})
	if hasDot {
		trimTo := maxFrac
		for trimTo > minFrac && trimTo > 0 && fracPart[trimTo-1] == '0' {
			trimTo--
		}
		fracPart = fracPart[:trimTo]
	}

	if neg {
		dst = append(dst, '-')
	}
	dst = appendGroupedDigitBytes(dst, intPart, groupSep)
	if len(fracPart) > 0 {
		dst = append(dst, syms.decimal...)
		dst = append(dst, fracPart...)
	}
	return dst
}

func formatCompactNumber(locale string, v float64, opts NumberOptions) string {
	abs := math.Abs(v)
	base := pluralBase(locale)
	switch base {
	case "ja", "zh":
		if abs >= 1e8 {
			opts.Compact = false
			if !opts.HasMaxFractionDigits && opts.MaxFractionDigits == 0 && opts.MinFractionDigits == 0 {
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
			if !opts.HasMaxFractionDigits && opts.MaxFractionDigits == 0 && opts.MinFractionDigits == 0 {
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
				if !opts.HasMaxFractionDigits && opts.MaxFractionDigits == 0 && opts.MinFractionDigits == 0 {
					opts.MaxFractionDigits = 1
				}
				return FormatNumber(locale, v/s.div, opts) + s.suffix
			}
		}
	}
	opts.Compact = false
	return FormatNumber(locale, v, opts)
}
