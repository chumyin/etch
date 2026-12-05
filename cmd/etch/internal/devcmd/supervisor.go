package devcmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/cmd/etch/internal/ctlcmd"
	"github.com/ekesti/etch/cmd/etch/internal/term"
	"github.com/ekesti/etch/cmd/etch/internal/tier0"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			*s = append(*s, p)
		}
	}
	return nil
}

type supervisorConfig struct {
	WorkDir     string
	Pkg         string
	WatchDirs   []string
	TokenFiles    []string
	CtlAddr       string
	PublicCtlAddr string
	ProbeMask     string
	Overlay     string
	Interval    time.Duration
	Tags        string
	AppArgs     []string
	ReloadState bool
	Interactive bool
	NoColor     bool

	Stdout io.Writer
	Stderr io.Writer

	LiveMode      bool
	LiveDiff      bool
	NoTier0       bool
	LiveHostAddr     string
	OnBuilding       func(reason string)
	OnBuildError     func(title, errText string)
	OnSynced         func(totalDur time.Duration)
	OnChildCrash     func(stderrTail string)
	OnToggleDiff     func() bool
	OnClearVault     func()
	OnHostRestart    func(reason string)
	OnBeginHotPatch  func()
	OnCancelHotPatch func()
	OnTier0Patch     func(count int, dur time.Duration)

	OnSwap        func(pid int, buildDur, swapDur time.Duration)
	OnBuildFailed func(errText string)
}

type childProc struct {
	cmd          *exec.Cmd
	pid          int
	doneCh       chan error
	expectedStop bool
}

type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if b.max > 0 && len(b.buf) > b.max {
		b.buf = append(b.buf[:0], b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}

type devSupervisor struct {
	cfg       supervisorConfig
	ui        *devTerminalUI
	tmpDir    string
	activeBin string
	nextBin   string
	stateSeq  int
	overlayIx int
	tier0     *tier0.Engine
	keyCh     chan string

	darkOverride bool
	rtlOverride  bool
	motionMode   int // 0=1.0x, 1=0.25x, 2=paused
	reloads      int
	readyDur     time.Duration
	buildErr     bool

	mu    sync.Mutex
	child *childProc

	buildCancelMu sync.Mutex
	buildCancel   context.CancelFunc
}

var overlayCycleOrder = []string{"off", "damage", "clips", "rebuilds", "layout", "hits", "all"}

var devValueFlags = map[string]bool{
	"watch":        true,
	"watch-tokens": true,
	"addr":         true,
	"probe":        true,
	"overlay":      true,
	"interval":     true,
	"tags":         true,
	"args":         true,
}

func reorderDevArgs(args []string) (flagArgs, posArgs, dashArgs []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			dashArgs = append(dashArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flagArgs = append(flagArgs, a)
			raw := strings.TrimPrefix(a, "--")
			if len(raw) == len(a) {
				raw = strings.TrimPrefix(a, "-")
			}
			name, _, hasEq := strings.Cut(raw, "=")
			if !hasEq && devValueFlags[name] && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		posArgs = append(posArgs, a)
	}
	return flagArgs, posArgs, dashArgs
}

func parseDevConfig(args []string, wd string) (supervisorConfig, error) {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	var watchDirs stringSliceFlag
	var tokenFiles stringSliceFlag
	fs.Var(&watchDirs, "watch", "directory to watch (repeatable)")
	fs.Var(&tokenFiles, "watch-tokens", "JSON token file to hot-patch without recompiling (repeatable)")
	ctlAddr := fs.String("addr", "", "control socket/address (default auto-managed local socket/port)")
	probeMask := fs.String("probe", "default", "probe telemetry mask (off, default, all, or comma list)")
	overlay := fs.String("overlay", "off", "initial probe overlay (off, damage, clips, rebuilds, layout, hits, all)")
	interval := fs.Duration("interval", 120*time.Millisecond, "file watcher poll interval")
	tags := fs.String("tags", "", "additional go build -tags")
	appArgsStr := fs.String("args", "", "space-separated arguments forwarded to child app")
	noReloadState := fs.Bool("no-reload-state", false, "disable automatic state handover across restarts")
	noColor := fs.Bool("no-color", false, "disable ANSI colors in terminal UI")
	liveMode := fs.Bool("live", false, "use Always-Live Scene Host window (Process A + B)")
	liveDiff := fs.Bool("live-diff", false, "flash changed UI regions across --live reloads")
	noTier0 := fs.Bool("no-tier0", false, "disable Tier 0 instant literal hot-patching under --live")

	flagArgs, posArgs, dashArgs := reorderDevArgs(args)
	if err := fs.Parse(flagArgs); err != nil {
		return supervisorConfig{}, err
	}

	pkg := "."
	if fs.NArg() > 0 {
		pkg = fs.Arg(0)
	} else if len(posArgs) > 0 {
		pkg = posArgs[0]
	}

	var appArgs []string
	if strings.TrimSpace(*appArgsStr) != "" {
		appArgs = strings.Fields(*appArgsStr)
	}
	appArgs = append(appArgs, dashArgs...)
	if len(watchDirs) == 0 {
		watchDirs = []string{wd}
	}

	return supervisorConfig{
		WorkDir:     wd,
		Pkg:         pkg,
		WatchDirs:   watchDirs,
		TokenFiles:  tokenFiles,
		CtlAddr:     strings.TrimSpace(*ctlAddr),
		ProbeMask:   strings.TrimSpace(*probeMask),
		Overlay:     strings.TrimSpace(*overlay),
		Interval:    *interval,
		Tags:        strings.TrimSpace(*tags),
		AppArgs:     appArgs,
		ReloadState: !*noReloadState,
		Interactive: term.IsTerminal(os.Stdin),
		NoColor:     *noColor,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		LiveMode:    *liveMode,
		LiveDiff:    *liveDiff,
		NoTier0:     *noTier0,
	}, nil
}

func Run(args []string) int {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch dev: getwd: %v\n", err)
		return 1
	}
	cfg, err := parseDevConfig(args, wd)
	if err != nil {
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.LiveMode {
		return runLiveDevCmd(ctx, stop, cfg)
	}

	sup, err := newDevSupervisor(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch dev: %v\n", err)
		return 1
	}
	if err := sup.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "etch dev: %v\n", err)
		return 1
	}
	return 0
}

func newDevSupervisor(cfg supervisorConfig) (*devSupervisor, error) {
	if cfg.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		cfg.WorkDir = wd
	}
	if cfg.Pkg == "" {
		cfg.Pkg = "."
	}
	if cfg.CtlAddr == "" {
		cfg.CtlAddr = defaultControlAddr(cfg.WorkDir)
	}
	if cfg.ProbeMask == "" {
		cfg.ProbeMask = "default"
	}
	if cfg.Overlay == "" {
		cfg.Overlay = "off"
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 120 * time.Millisecond
	}
	if cfg.Stdout == nil {
		cfg.Stdout = io.Discard
	}
	if cfg.Stderr == nil {
		cfg.Stderr = io.Discard
	}
	tmpDir, err := os.MkdirTemp("", "etch-dev-*")
	if err != nil {
		return nil, err
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	s := &devSupervisor{
		cfg:       cfg,
		ui:        newDevTerminalUI(cfg.Stdout, cfg.Stderr, cfg.NoColor),
		tmpDir:    tmpDir,
		activeBin: filepath.Join(tmpDir, "app"+ext),
		nextBin:   filepath.Join(tmpDir, "app.next"+ext),
		keyCh:     make(chan string, 8),
	}
	for i, name := range overlayCycleOrder {
		if strings.EqualFold(name, cfg.Overlay) {
			s.overlayIx = i
			break
		}
	}
	if cfg.LiveMode && !cfg.NoTier0 {
		s.tier0 = tier0.NewEngine(cfg.WorkDir, cfg.Pkg, cfg.Tags, filepath.Join(tmpDir, "overlay"))
	}
	return s, nil
}

func (s *devSupervisor) ChildPID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.child == nil {
		return 0
	}
	return s.child.pid
}

func (s *devSupervisor) statusSnapshot(building bool) devUIStatus {
	scale := 1.0
	paused := false
	switch s.motionMode {
	case 1:
		scale = 0.25
	case 2:
		paused = true
	}
	return devUIStatus{
		Pkg:          s.cfg.Pkg,
		CtlAddr:      s.cfg.CtlAddr,
		PID:          s.ChildPID(),
		LiveMode:     s.cfg.LiveMode,
		Building:     building,
		BuildErr:     s.buildErr,
		Overlay:      s.cfg.Overlay,
		ProbeMask:    s.cfg.ProbeMask,
		Dark:         s.darkOverride,
		RTL:          s.rtlOverride,
		MotionScale:  scale,
		MotionPaused: paused,
		Reloads:      s.reloads,
		ReadyDur:     s.readyDur,
	}
}

func (s *devSupervisor) writeDiscoveryFiles() func() {
	addr := s.cfg.PublicCtlAddr
	if addr == "" {
		addr = s.cfg.CtlAddr
	}
	localAddrFile := filepath.Join(s.cfg.WorkDir, ".etch-dev.addr")
	globalAddrFile := filepath.Join(os.TempDir(), "etch-dev.addr")
	_ = os.WriteFile(localAddrFile, []byte(addr+"\n"), 0o600)
	_ = os.WriteFile(globalAddrFile, []byte(addr+"\n"), 0o600)
	return func() {
		_ = os.Remove(localAddrFile)
		if cur, err := os.ReadFile(globalAddrFile); err == nil && strings.TrimSpace(string(cur)) == addr {
			_ = os.Remove(globalAddrFile)
		}
	}
}

func (s *devSupervisor) Run(ctx context.Context) error {
	defer os.RemoveAll(s.tmpDir)
	cleanAddr := s.writeDiscoveryFiles()
	defer cleanAddr()
	defer s.stopChild()
	defer s.ui.stopSpinner()

	s.ui.startSpinner(s.cfg.Pkg)
	if s.cfg.OnBuilding != nil {
		s.cfg.OnBuilding(s.cfg.Pkg)
	}
	buildStart := time.Now()
	if errOut, err := s.compile(ctx, s.activeBin); err != nil {
		s.ui.stopSpinner()
		s.ui.logError("initial build failed", errOut)
		if !s.cfg.LiveMode {
			return fmt.Errorf("initial build failed: %w", err)
		}
		s.buildErr = true
		if s.cfg.OnBuildError != nil {
			s.cfg.OnBuildError("Compile Error", errOut)
		}
		s.ui.printBanner(s.statusSnapshot(false))
	} else {
		buildDur := time.Since(buildStart)
		s.readyDur = buildDur

		swapStart := time.Now()
		pid, err := s.startChild("")
		if err != nil {
			s.ui.stopSpinner()
			return err
		}
		swapDur := time.Since(swapStart)
		s.ui.stopSpinner()
		s.ui.printBanner(s.statusSnapshot(false))
		if s.cfg.OnSynced != nil {
			s.cfg.OnSynced(buildDur + swapDur)
		}
		if s.cfg.OnSwap != nil {
			s.cfg.OnSwap(pid, buildDur, swapDur)
		}
	}

	watchCh := make(chan watchEvent, 16)
	w := newWatcher(watcherConfig{
		Roots:       s.cfg.WatchDirs,
		TokenFiles:  s.cfg.TokenFiles,
		ExcludeDirs: []string{s.tmpDir},
		Poll:        s.cfg.Interval,
		Debounce:    120 * time.Millisecond,
	})
	go w.run(ctx, watchCh)

	keyCh := s.keyCh
	if keyCh == nil {
		keyCh = make(chan string, 8)
	}
	if s.cfg.Interactive {
		restoreTerm, rawOK := term.EnterRawMode(int(os.Stdin.Fd()))
		defer restoreTerm()
		go func() {
			if rawOK {
				for {
					ev, rerr := term.ReadKey(os.Stdin)
					if rerr != nil {
						return
					}
					cmd := ""
					switch ev.Kind {
					case term.KeyCtrlC:
						cmd = "q"
					case term.KeyRune:
						if ev.Rune == 'R' {
							cmd = "R"
						} else {
							cmd = strings.ToLower(string(ev.Rune))
						}
					}
					if cmd == "" {
						continue
					}
					select {
					case keyCh <- cmd:
					case <-ctx.Done():
						return
					}
				}
			}
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				raw := strings.TrimSpace(sc.Text())
				cmd := strings.ToLower(raw)
				if raw == "R" {
					cmd = "R"
				}
				select {
				case keyCh <- cmd:
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case cmd := <-keyCh:
			switch cmd {
			case "q", "quit":
				s.ui.logAction("quit", "shutting down cleanly...")
				return nil
			case "r", "reload":
				s.rebuildAndSwap(ctx, "manual reload", false)
			case "R", "reset", "cold":
				s.ui.logAction("cold reset", "clearing state vault & rebuilding...")
				s.rebuildAndSwap(ctx, "cold reset", true)
			case "o", "overlay":
				s.cycleOverlay()
			case "f", "flash", "diff":
				if s.cfg.OnToggleDiff != nil {
					if s.cfg.OnToggleDiff() {
						s.ui.logAction("reload diff", s.ui.st.BoldYellow("on"))
					} else {
						s.ui.logAction("reload diff", s.ui.st.Dim("off"))
					}
				} else {
					s.ui.logWarn("reload diff requires --live mode")
				}
			case "d", "dark":
				s.toggleDark()
			case "l", "rtl":
				s.toggleRTL()
			case "m", "motion":
				s.cycleMotion()
			case "s", "step":
				s.stepMotion()
			case "p", "probe":
				s.printProbeSummary()
			case "c", "clear":
				s.ui.clearAndBanner(s.statusSnapshot(false))
			case "h", "?", "help":
				s.ui.printHelp()
			}
		case ev := <-watchCh:
			dec := classifyReloadEvent(ev, s.cfg.WorkDir, s.tier0)
			switch dec.Tier {
			case tier0Noop:
				s.ui.logAction("tier 0", s.ui.st.Dim("no-op ("+dec.Reason+")"))
			case tier0ParamPatch:
				if len(dec.TokenFiles) > 0 {
					s.applyTokenFiles(dec.TokenFiles)
				}
				if len(dec.Patches) > 0 {
					if ok, promoteReason := s.applyTier0Patches(dec.Patches); !ok {
						reason := shortFileList(s.cfg.WorkDir, ev.GoFiles)
						if promoteReason != "" {
							reason += " (tier 1: " + promoteReason + ")"
						}
						s.rebuildAndSwap(ctx, reason, false)
					}
				}
			case tier3HostRestart:
				if s.tier0 != nil {
					s.tier0.InvalidateCache()
				}
				if len(dec.TokenFiles) > 0 {
					s.applyTokenFiles(dec.TokenFiles)
				}
				s.ui.logAction("tier 3", s.ui.st.BoldYellow("host/shell change · "+dec.Reason))
				if s.cfg.OnHostRestart != nil {
					s.cfg.OnHostRestart(dec.Reason)
				}
				files := append(append([]string(nil), ev.GoFiles...), ev.NativeFiles...)
				s.rebuildAndSwap(ctx, "tier 3 · "+shortFileList(s.cfg.WorkDir, files), true)
			default:
				if len(dec.TokenFiles) > 0 {
					s.applyTokenFiles(dec.TokenFiles)
				}
				s.rebuildAndSwap(ctx, shortFileList(s.cfg.WorkDir, ev.GoFiles), false)
			}
		}
	}
}

func shortFileList(base string, files []string) string {
	if len(files) == 0 {
		return "go source"
	}
	parts := make([]string, 0, min(len(files), 3))
	for _, f := range files {
		if len(parts) == 3 {
			parts = append(parts, "...")
			break
		}
		if rel, err := filepath.Rel(base, f); err == nil {
			parts = append(parts, rel)
		} else {
			parts = append(parts, filepath.Base(f))
		}
	}
	return strings.Join(parts, ", ")
}

func (s *devSupervisor) cancelInFlightBuild() {
	s.buildCancelMu.Lock()
	cancel := s.buildCancel
	s.buildCancel = nil
	s.buildCancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *devSupervisor) compile(parent context.Context, outPath string) (string, error) {
	s.cancelInFlightBuild()
	ctx, cancel := context.WithCancel(parent)
	s.buildCancelMu.Lock()
	s.buildCancel = cancel
	s.buildCancelMu.Unlock()
	defer cancel()

	args := []string{"build"}
	if s.cfg.Tags != "" {
		args = append(args, "-tags", s.cfg.Tags)
	}
	if s.tier0 != nil {
		if ovPath, _, oerr := s.tier0.PrepareOverlay(ctx); oerr == nil && ovPath != "" {
			args = append(args, "-overlay", ovPath)
		}
	}
	args = append(args, "-o", outPath, s.cfg.Pkg)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = s.cfg.WorkDir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s *devSupervisor) rebuildAndSwap(ctx context.Context, reason string, coldReset bool) {
	s.ui.startSpinner(reason)
	if s.cfg.OnBuilding != nil {
		s.cfg.OnBuilding(reason)
	}
	buildStart := time.Now()
	errOut, err := s.compile(ctx, s.nextBin)
	buildDur := time.Since(buildStart)
	if err != nil {
		if ctx.Err() != nil {
			s.ui.stopSpinner()
			return
		}
		s.buildErr = true
		s.ui.logError(fmt.Sprintf("compile failed in %s (keeping pid %d alive)", term.FormatDuration(buildDur), s.ChildPID()), errOut)
		if s.cfg.OnBuildError != nil {
			s.cfg.OnBuildError("Compile Error", errOut)
		}
		if s.cfg.OnBuildFailed != nil {
			s.cfg.OnBuildFailed(errOut)
		}
		return
	}
	s.buildErr = false

	swapStart := time.Now()
	var stateFile string
	if coldReset {
		s.clearReloadState()
	} else if s.cfg.ReloadState {
		stateFile = s.requestReloadState()
	}

	s.stopChild()
	if err := os.Rename(s.nextBin, s.activeBin); err != nil {
		s.ui.logError("binary swap failed", err.Error())
		if s.cfg.OnBuildError != nil {
			s.cfg.OnBuildError("Swap Failed", err.Error())
		}
		return
	}

	pid, err := s.startChild(stateFile)
	if err != nil {
		s.ui.logError("launch failed", err.Error())
		if s.cfg.OnBuildError != nil {
			s.cfg.OnBuildError("Launch Failed", err.Error())
		}
		return
	}
	s.reloads++
	s.reapplyDevOverrides()
	swapDur := time.Since(swapStart)
	if s.cfg.OnSynced != nil {
		s.cfg.OnSynced(buildDur + swapDur)
	}
	s.ui.logSuccess(fmt.Sprintf("rebuilt in %s · swapped in %s %s",
		s.ui.st.BoldGreen(term.FormatDuration(buildDur)),
		s.ui.st.Cyan(term.FormatDuration(swapDur)),
		s.ui.st.Dim(fmt.Sprintf("(pid %d · #%d)", pid, s.reloads))))
	if s.cfg.OnSwap != nil {
		s.cfg.OnSwap(pid, buildDur, swapDur)
	}
}

func (s *devSupervisor) reapplyDevOverrides() {
	if !s.darkOverride && !s.rtlOverride && s.motionMode == 0 {
		return
	}
	// Child listens on ctl slightly asynchronously after App.WhenReady; retry briefly.
	go func(dark, rtl bool, mode int, addr string) {
		var cl *ctl.Client
		for range 20 {
			c, err := ctl.Dial(addr)
			if err == nil {
				cl = c
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if cl == nil {
			return
		}
		defer cl.Close()
		if dark || rtl {
			_, _ = cl.Command(fmt.Sprintf("env set dark=%t rtl=%t", dark, rtl))
		}
		switch mode {
		case 1:
			_, _ = cl.Command("motion scale 0.25")
		case 2:
			_, _ = cl.Command("motion pause")
		}
	}(s.darkOverride, s.rtlOverride, s.motionMode, s.cfg.CtlAddr)
}

func (s *devSupervisor) requestReloadState() string {
	cl, err := ctl.Dial(s.cfg.CtlAddr)
	if err != nil {
		return ""
	}
	defer cl.Close()

	resp, err := cl.Command("reload_prepare")
	if err != nil || !resp.OK || len(resp.Data) == 0 || string(resp.Data) == "null" {
		return ""
	}
	s.stateSeq++
	statePath := filepath.Join(s.tmpDir, fmt.Sprintf("reload-state-%d.json", s.stateSeq))
	if err := os.WriteFile(statePath, resp.Data, 0o600); err != nil {
		return ""
	}
	return statePath
}

func (s *devSupervisor) clearReloadState() {
	if cl, err := ctl.Dial(s.cfg.CtlAddr); err == nil {
		_, _ = cl.Command("reload_clear")
		cl.Close()
	}
	if s.cfg.OnClearVault != nil {
		s.cfg.OnClearVault()
	}
}

func (s *devSupervisor) startHotPatch() func(ok bool, dur time.Duration) {
	if s.cfg.OnBeginHotPatch != nil {
		s.cfg.OnBeginHotPatch()
	}
	return func(ok bool, dur time.Duration) {
		if ok {
			if s.cfg.OnSynced != nil {
				s.cfg.OnSynced(dur)
			}
		} else if s.cfg.OnCancelHotPatch != nil {
			s.cfg.OnCancelHotPatch()
		}
	}
}

func (s *devSupervisor) applyTier0Patches(patches []etch.DevParamPatch) (bool, string) {
	payload, err := json.Marshal(patches)
	if err != nil {
		return false, err.Error()
	}
	finish := s.startHotPatch()
	applied := false
	var dur time.Duration
	defer func() { finish(applied, dur) }()

	start := time.Now()
	cl, err := ctl.Dial(s.cfg.CtlAddr)
	if err != nil {
		return false, "ctl unreachable"
	}
	defer cl.Close()

	resp, err := cl.Command("devparam patch " + string(payload))
	if err != nil || !resp.OK {
		msg := ""
		if err != nil {
			msg = err.Error()
		} else {
			msg = resp.Error
		}
		return false, msg
	}
	var out struct {
		Applied int    `json:"applied"`
		Stale   bool   `json:"stale"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return false, err.Error()
	}
	if out.Stale || out.Applied <= 0 {
		return false, out.Reason
	}
	if s.tier0 != nil {
		s.tier0.CommitPatches(patches)
	}
	dur = time.Since(start)
	applied = true
	s.reloads++
	if s.cfg.OnTier0Patch != nil {
		s.cfg.OnTier0Patch(out.Applied, dur)
	}
	s.ui.logAction("tier 0", fmt.Sprintf("hot-patched %d literal(s) in %s %s",
		out.Applied, s.ui.st.BoldCyan(term.FormatDuration(dur)), s.ui.st.Dim("(0 rebuilds)")))
	return true, ""
}

func (s *devSupervisor) applyTokenFiles(paths []string) {
	merged := make(map[string]any)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			s.ui.logWarn(fmt.Sprintf("read token file %s: %v", p, err))
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			s.ui.logWarn(fmt.Sprintf("invalid token JSON %s: %v", p, err))
			continue
		}
		for k, v := range m {
			merged[k] = v
		}
	}
	if len(merged) == 0 {
		return
	}
	payload, err := json.Marshal(merged)
	if err != nil {
		return
	}
	finish := s.startHotPatch()
	applied := false
	var dur time.Duration
	defer func() { finish(applied, dur) }()

	start := time.Now()
	cl, err := ctl.Dial(s.cfg.CtlAddr)
	if err != nil {
		s.ui.logWarn(fmt.Sprintf("token push skipped (ctl unreachable): %v", err))
		return
	}
	defer cl.Close()

	resp, err := cl.Command("token apply " + string(payload))
	if err != nil || !resp.OK {
		msg := ""
		if !resp.OK {
			msg = resp.Error
		}
		s.ui.logError("token apply failed", fmt.Sprintf("%v %s", err, msg))
		return
	}
	dur = time.Since(start)
	applied = true
	s.ui.logAction("tokens", fmt.Sprintf("hot-patched %d key(s) in %s %s",
		len(merged), s.ui.st.BoldCyan(term.FormatDuration(dur)), s.ui.st.Dim("(0 rebuilds)")))
}

func (s *devSupervisor) ctlSimple(cmdLine string) (ctl.Response, error) {
	cl, err := ctl.Dial(s.cfg.CtlAddr)
	if err != nil {
		return ctl.Response{}, err
	}
	defer cl.Close()
	return cl.Command(cmdLine)
}

func (s *devSupervisor) cycleOverlay() {
	s.overlayIx = (s.overlayIx + 1) % len(overlayCycleOrder)
	next := overlayCycleOrder[s.overlayIx]
	resp, err := s.ctlSimple("overlay set " + next)
	if err != nil || !resp.OK {
		s.ui.logWarn(fmt.Sprintf("overlay %s failed: %v %s", next, err, resp.Error))
		return
	}
	s.cfg.Overlay = next
	s.ui.logAction("overlay", s.ui.st.BoldYellow(next))
}

func (s *devSupervisor) toggleDark() {
	s.darkOverride = !s.darkOverride
	resp, err := s.ctlSimple(fmt.Sprintf("env set dark=%t", s.darkOverride))
	if err != nil || !resp.OK {
		s.ui.logWarn(fmt.Sprintf("env dark toggle failed: %v %s", err, resp.Error))
		return
	}
	label := "light"
	if s.darkOverride {
		label = "dark"
	}
	s.ui.logAction("theme", s.ui.st.Magenta(label))
}

func (s *devSupervisor) toggleRTL() {
	s.rtlOverride = !s.rtlOverride
	resp, err := s.ctlSimple(fmt.Sprintf("env set rtl=%t", s.rtlOverride))
	if err != nil || !resp.OK {
		s.ui.logWarn(fmt.Sprintf("env rtl toggle failed: %v %s", err, resp.Error))
		return
	}
	label := "ltr"
	if s.rtlOverride {
		label = "rtl"
	}
	s.ui.logAction("direction", s.ui.st.Cyan(label))
}

func (s *devSupervisor) cycleMotion() {
	s.motionMode = (s.motionMode + 1) % 3
	var cmd, label string
	switch s.motionMode {
	case 0:
		cmd, label = "motion resume", "1.0x (resumed)"
		if resp, err := s.ctlSimple("motion scale 1.0"); err != nil || !resp.OK {
			s.ui.logWarn(fmt.Sprintf("motion scale failed: %v %s", err, resp.Error))
			return
		}
	case 1:
		cmd, label = "motion scale 0.25", "0.25x slow-mo"
		_, _ = s.ctlSimple("motion resume")
	case 2:
		cmd, label = "motion pause", "paused (press s to step)"
	}
	resp, err := s.ctlSimple(cmd)
	if err != nil || !resp.OK {
		s.ui.logWarn(fmt.Sprintf("motion update failed: %v %s", err, resp.Error))
		return
	}
	s.ui.logAction("motion", s.ui.st.Yellow(label))
}

func (s *devSupervisor) stepMotion() {
	if s.motionMode != 2 {
		s.motionMode = 2
		_, _ = s.ctlSimple("motion pause")
	}
	resp, err := s.ctlSimple("motion step 16.67")
	if err != nil || !resp.OK {
		s.ui.logWarn(fmt.Sprintf("motion step failed: %v %s", err, resp.Error))
		return
	}
	s.ui.logAction("motion", s.ui.st.Cyan("step +16.67ms"))
}

func (s *devSupervisor) printProbeSummary() {
	resp, err := s.ctlSimple("summary")
	if err != nil || !resp.OK {
		s.ui.logWarn(fmt.Sprintf("probe summary failed: %v %s", err, resp.Error))
		return
	}
	memResp, memErr := s.ctlSimple("memory gc")
	s.ui.stopSpinner()
	out := ctlcmd.FormatSummaryHuman(resp.Data, s.ui.st)
	if memErr == nil && memResp.OK {
		out += ctlcmd.FormatMemoryHuman(memResp.Data, s.ui.st)
	}
	s.ui.mu.Lock()
	_, _ = io.WriteString(s.ui.out, "\n"+out+"\n")
	s.ui.mu.Unlock()
}

func (s *devSupervisor) startChild(statePath string) (int, error) {
	cmd := exec.Command(s.activeBin, s.cfg.AppArgs...)
	cmd.Dir = s.cfg.WorkDir
	cmd.Stdout = s.ui.wrappedStdout()
	stderrTail := &tailBuffer{max: 8192}
	cmd.Stderr = io.MultiWriter(s.ui.wrappedStderr(), stderrTail)
	configureChildCmd(cmd)

	env := os.Environ()
	env = append(env,
		"ETCH_DEV=1",
		"ETCH_DEV_CTL="+s.cfg.CtlAddr,
		"ETCH_PROBE_ADDR="+s.cfg.CtlAddr,
		"ETCH_PROBE="+s.cfg.ProbeMask,
		"ETCH_PROBE_OVERLAY="+s.cfg.Overlay,
	)
	if s.cfg.LiveHostAddr != "" {
		env = append(env, "ETCH_DEV_HOST="+s.cfg.LiveHostAddr)
	}
	if statePath != "" {
		env = append(env, "ETCH_DEV_STATE="+statePath)
	}
	cmd.Env = env

	if err := cmd.Start(); err != nil {
		return 0, err
	}
	cp := &childProc{
		cmd:    cmd,
		pid:    cmd.Process.Pid,
		doneCh: make(chan error, 1),
	}
	go func() {
		werr := cmd.Wait()
		cp.doneCh <- werr
		if werr != nil && s.cfg.OnChildCrash != nil {
			s.mu.Lock()
			stopped := cp.expectedStop
			s.mu.Unlock()
			if !stopped {
				msg := stderrTail.String()
				if msg == "" {
					msg = werr.Error()
				}
				s.cfg.OnChildCrash(msg)
			}
		}
	}()
	s.mu.Lock()
	s.child = cp
	s.mu.Unlock()
	return cp.pid, nil
}

func (s *devSupervisor) stopChild() {
	s.mu.Lock()
	cp := s.child
	if cp != nil {
		cp.expectedStop = true
	}
	s.child = nil
	s.mu.Unlock()
	if cp == nil {
		return
	}
	waitExit := func(d time.Duration) bool {
		select {
		case <-cp.doneCh:
			return true
		case <-time.After(d):
			return false
		}
	}
	if waitExit(50 * time.Millisecond) {
		return
	}
	terminateProcess(cp.cmd, waitExit, 1500*time.Millisecond)
}
