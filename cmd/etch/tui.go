package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch"
)

type devUIStatus struct {
	Pkg          string
	CtlAddr      string
	PID          int
	LiveMode     bool
	Building     bool
	BuildErr     bool
	Overlay      string
	ProbeMask    string
	Dark         bool
	RTL          bool
	MotionScale  float64
	MotionPaused bool
	Reloads      int
	ReadyDur     time.Duration
}

type devTerminalUI struct {
	mu      sync.Mutex
	out     io.Writer
	errOut  io.Writer
	st      styler
	isTTY   bool
	spinner bool
	spinCh  chan struct{}
	spinWg  sync.WaitGroup
}

func newDevTerminalUI(out, errOut io.Writer, noColor bool) *devTerminalUI {
	if out == nil {
		out = io.Discard
	}
	if errOut == nil {
		errOut = io.Discard
	}
	tty := false
	if f, ok := out.(*os.File); ok {
		tty = isTerminal(f)
	}
	return &devTerminalUI{
		out:    out,
		errOut: errOut,
		st:     newStyler(out, noColor),
		isTTY:  tty,
	}
}

func (u *devTerminalUI) wrappedStdout() io.Writer {
	return &uiLockedWriter{ui: u, w: u.out}
}

func (u *devTerminalUI) wrappedStderr() io.Writer {
	return &uiLockedWriter{ui: u, w: u.errOut}
}

type uiLockedWriter struct {
	ui *devTerminalUI
	w  io.Writer
}

func (lw *uiLockedWriter) Write(p []byte) (int, error) {
	lw.ui.mu.Lock()
	defer lw.ui.mu.Unlock()
	if lw.ui.spinner && lw.ui.isTTY {
		_, _ = io.WriteString(lw.ui.out, "\r\x1b[2K")
	}
	return lw.w.Write(p)
}

func (u *devTerminalUI) formatBanner(st devUIStatus) string {
	s := u.st
	var b strings.Builder

	badge := s.badgeCyan("ETCH v" + etch.Version)
	mode := s.bold("dev mode")
	if st.LiveMode {
		mode = s.boldCyan("live mode")
	}
	ready := ""
	if st.ReadyDur > 0 {
		ready = s.dim("  ready in ") + s.boldGreen(formatDuration(st.ReadyDur))
	}
	fmt.Fprintf(&b, "\n  %s  %s%s\n\n", badge, mode, ready)

	stateBadge := s.green("running")
	if st.Building {
		stateBadge = s.yellow("compiling")
	} else if st.BuildErr {
		stateBadge = s.red("compile error (old build live)")
	}
	pidStr := s.dim(fmt.Sprintf("(pid %d · %s)", st.PID, stateBadge))
	if st.PID == 0 {
		pidStr = s.dim("(" + stateBadge + ")")
	}
	fmt.Fprintf(&b, "  %s  %-9s %s %s\n", s.green("➜"), s.bold("App:"), s.cyan(st.Pkg), pidStr)
	fmt.Fprintf(&b, "  %s  %-9s %s\n", s.green("➜"), s.bold("Control:"), s.dim(st.CtlAddr))
	if u.statusSummaryLine(st) != "" {
		fmt.Fprintf(&b, "  %s  %-9s %s\n", s.cyan("➜"), s.bold("Status:"), u.statusSummaryLine(st))
	}
	fmt.Fprintf(&b, "  %s  %-9s %s\n\n", s.magenta("➜"), s.bold("Keys:"), u.keyHintsLine())
	return b.String()
}

func (u *devTerminalUI) statusSummaryLine(st devUIStatus) string {
	s := u.st
	ovCol := s.dim(st.Overlay)
	if st.Overlay != "" && st.Overlay != "off" {
		ovCol = s.boldYellow(st.Overlay)
	}
	envTheme := "light"
	if st.Dark {
		envTheme = s.magenta("dark")
	} else {
		envTheme = s.dim("light")
	}
	envDir := "ltr"
	if st.RTL {
		envDir = s.cyan("rtl")
	} else {
		envDir = s.dim("ltr")
	}
	motStr := "1.0x"
	if st.MotionPaused {
		motStr = s.yellow("paused")
	} else if st.MotionScale > 0 && st.MotionScale != 1.0 {
		motStr = s.cyan(fmt.Sprintf("%.2gx", st.MotionScale))
	} else {
		motStr = s.dim("1.0x")
	}
	return fmt.Sprintf("overlay %s · probe %s · %s %s · motion %s · reloads %s",
		ovCol, s.dim(st.ProbeMask), envTheme, envDir, motStr, s.bold(fmt.Sprintf("%d", st.Reloads)))
}

func (u *devTerminalUI) keyHintsLine() string {
	s := u.st
	kv := func(k, label string) string {
		return s.boldCyan(k) + " " + s.dim(label)
	}
	return strings.Join([]string{
		kv("r", "reload"),
		kv("R", "cold"),
		kv("o", "overlay"),
		kv("f", "diff"),
		kv("d", "dark"),
		kv("l", "rtl"),
		kv("m", "motion"),
		kv("s", "step"),
		kv("p", "probe"),
		kv("c", "clear"),
		kv("h", "help"),
		kv("q", "quit"),
	}, s.dim(" · "))
}

func (u *devTerminalUI) printBanner(st devUIStatus) {
	u.mu.Lock()
	if u.spinner && u.isTTY {
		_, _ = io.WriteString(u.out, "\r\x1b[2K")
	}
	_, _ = io.WriteString(u.out, u.formatBanner(st))
	u.mu.Unlock()
}

func (u *devTerminalUI) clearAndBanner(st devUIStatus) {
	u.stopSpinner()
	u.mu.Lock()
	if u.isTTY {
		_, _ = io.WriteString(u.out, "\x1b[2J\x1b[H")
	}
	_, _ = io.WriteString(u.out, u.formatBanner(st))
	u.mu.Unlock()
}

func (u *devTerminalUI) startSpinner(label string) {
	u.stopSpinner()
	u.mu.Lock()
	if !u.isTTY {
		_, _ = fmt.Fprintf(u.out, "%s %s\n", u.timeStamp(), u.st.yellow("compiling ")+u.st.dim(label))
		u.mu.Unlock()
		return
	}
	u.spinner = true
	stopCh := make(chan struct{})
	u.spinCh = stopCh
	u.spinWg.Add(1)
	u.mu.Unlock()

	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	go func() {
		defer u.spinWg.Done()
		tk := time.NewTicker(80 * time.Millisecond)
		defer tk.Stop()
		idx := 0
		for {
			u.mu.Lock()
			if !u.spinner {
				u.mu.Unlock()
				return
			}
			_, _ = fmt.Fprintf(u.out, "\r\x1b[2K  %s %s %s", u.st.cyan(frames[idx%len(frames)]), u.st.yellow("compiling"), u.st.dim(label))
			u.mu.Unlock()
			idx++
			select {
			case <-stopCh:
				return
			case <-tk.C:
			}
		}
	}()
}

func (u *devTerminalUI) stopSpinner() {
	u.mu.Lock()
	ch := u.spinCh
	wasSpin := u.spinner
	u.spinCh = nil
	u.spinner = false
	if wasSpin && u.isTTY {
		_, _ = io.WriteString(u.out, "\r\x1b[2K")
	}
	u.mu.Unlock()
	if ch != nil {
		close(ch)
		u.spinWg.Wait()
	}
}

func (u *devTerminalUI) timeStamp() string {
	return u.st.dim(time.Now().Format("15:04:05"))
}

func (u *devTerminalUI) logSuccess(msg string) {
	u.stopSpinner()
	u.mu.Lock()
	_, _ = fmt.Fprintf(u.out, "  %s %s %s\n", u.timeStamp(), u.st.boldGreen("✓"), msg)
	u.mu.Unlock()
}

func (u *devTerminalUI) logAction(tag, msg string) {
	u.stopSpinner()
	u.mu.Lock()
	_, _ = fmt.Fprintf(u.out, "  %s %s %s %s\n", u.timeStamp(), u.st.cyan("◆"), u.st.bold(tag), msg)
	u.mu.Unlock()
}

func (u *devTerminalUI) logWarn(msg string) {
	u.stopSpinner()
	u.mu.Lock()
	_, _ = fmt.Fprintf(u.errOut, "  %s %s %s\n", u.timeStamp(), u.st.boldYellow("!"), msg)
	u.mu.Unlock()
}

func (u *devTerminalUI) logError(title, detail string) {
	u.stopSpinner()
	u.mu.Lock()
	_, _ = fmt.Fprintf(u.errOut, "  %s %s %s\n", u.timeStamp(), u.st.boldRed("✗"), u.st.red(title))
	if strings.TrimSpace(detail) != "" {
		for _, ln := range strings.Split(strings.TrimRight(detail, "\n"), "\n") {
			_, _ = fmt.Fprintf(u.errOut, "    %s\n", u.st.dim(ln))
		}
	}
	u.mu.Unlock()
}

func (u *devTerminalUI) printHelp() {
	s := u.st
	u.stopSpinner()
	u.mu.Lock()
	defer u.mu.Unlock()
	fmt.Fprintf(u.out, "\n  %s\n", s.bold("Etch Dev Mode Shortcuts"))
	rows := [][2]string{
		{"r", "State-preserving Build-Before-Swap reload"},
		{"R", "Cold reset (clear session state vault and rebuild clean)"},
		{"o", "Cycle GPU overlay (off → damage → clips → rebuilds → layout → hits → all)"},
		{"f", "Toggle live reload changed-area flash overlay (--live)"},
		{"d", "Toggle Light / Dark appearance override (env set)"},
		{"l", "Toggle LTR / RTL layout direction override (env set)"},
		{"m", "Cycle motion speed (1.0x → 0.25x → paused → 1.0x)"},
		{"s", "Single-step paused motion +16.67ms frame"},
		{"p", "Print live 9-phase probe & memory summary"},
		{"c", "Clear terminal and reprint status header"},
		{"h", "Show this shortcut reference"},
		{"q", "Stop child cleanly and exit dev mode"},
	}
	for _, rw := range rows {
		fmt.Fprintf(u.out, "    %s  %s\n", s.boldCyan(fmt.Sprintf("%-3s", rw[0])), rw[1])
	}
	fmt.Fprintln(u.out)
}
