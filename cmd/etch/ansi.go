package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

type styler struct {
	enabled bool
}

func newStyler(w io.Writer, noColor bool) styler {
	if noColor || strings.TrimSpace(os.Getenv("NO_COLOR")) != "" {
		return styler{enabled: false}
	}
	if strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return styler{enabled: false}
	}
	if f, ok := w.(*os.File); ok {
		return styler{enabled: isTerminal(f)}
	}
	return styler{enabled: false}
}

func (s styler) wrap(code, text string) string {
	if !s.enabled || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s styler) bold(t string) string    { return s.wrap("1", t) }
func (s styler) dim(t string) string     { return s.wrap("2", t) }
func (s styler) red(t string) string     { return s.wrap("31", t) }
func (s styler) green(t string) string   { return s.wrap("32", t) }
func (s styler) yellow(t string) string  { return s.wrap("33", t) }
func (s styler) blue(t string) string    { return s.wrap("34", t) }
func (s styler) magenta(t string) string { return s.wrap("35", t) }
func (s styler) cyan(t string) string    { return s.wrap("36", t) }
func (s styler) gray(t string) string    { return s.wrap("90", t) }
func (s styler) boldCyan(t string) string {
	return s.wrap("1;36", t)
}
func (s styler) boldGreen(t string) string {
	return s.wrap("1;32", t)
}
func (s styler) boldYellow(t string) string {
	return s.wrap("1;33", t)
}
func (s styler) boldRed(t string) string {
	return s.wrap("1;31", t)
}
func (s styler) badgeCyan(t string) string {
	return s.wrap("1;30;46", " "+t+" ")
}
func (s styler) badgeGreen(t string) string {
	return s.wrap("1;30;42", " "+t+" ")
}
func (s styler) badgeYellow(t string) string {
	return s.wrap("1;30;43", " "+t+" ")
}
func (s styler) badgeRed(t string) string {
	return s.wrap("1;97;41", " "+t+" ")
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	if d < time.Microsecond {
		return fmt.Sprintf("%dns", d.Nanoseconds())
	}
	if d < time.Millisecond {
		return fmt.Sprintf("%.1fµs", float64(d.Nanoseconds())/1000.0)
	}
	if d < time.Second {
		return fmt.Sprintf("%.2fms", float64(d.Nanoseconds())/1e6)
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}

func formatBytes(b uint64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case b >= gib:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(gib))
	case b >= mib:
		return fmt.Sprintf("%.1f MiB", float64(b)/float64(mib))
	case b >= kib:
		return fmt.Sprintf("%.1f KiB", float64(b)/float64(kib))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func truncateEnd(s string, maxCols int) string {
	s = strings.ReplaceAll(s, "\n", "↵")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\t", " ")
	if maxCols <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	var b strings.Builder
	b.Grow(maxCols + 4)
	n := 0
	for _, r := range s {
		if n >= maxCols-1 {
			break
		}
		b.WriteRune(r)
		n++
	}
	b.WriteRune('…')
	return b.String()
}
