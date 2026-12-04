package main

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

	"github.com/ekesti/etch/rt/probe/ctl"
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
	TokenFiles  []string
	CtlAddr     string
	ProbeMask   string
	Overlay     string
	Interval    time.Duration
	Tags        string
	AppArgs     []string
	ReloadState bool
	Interactive bool

	Stdout io.Writer
	Stderr io.Writer

	OnSwap        func(pid int, buildDur, swapDur time.Duration)
	OnBuildFailed func(errText string)
}

type childProc struct {
	cmd    *exec.Cmd
	pid    int
	doneCh chan error
}

type devSupervisor struct {
	cfg       supervisorConfig
	tmpDir    string
	activeBin string
	nextBin   string
	stateSeq  int
	overlayIx int

	mu    sync.Mutex
	child *childProc

	buildCancelMu sync.Mutex
	buildCancel   context.CancelFunc
}

var overlayCycleOrder = []string{"off", "damage", "clips", "rebuilds", "layout", "hits", "all"}

func runDevCmd(args []string) int {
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
	liveMode := fs.Bool("live", false, "use Always-Live Inverted Control Window host (Phase 2)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *liveMode {
		fmt.Fprintln(os.Stderr, "etch dev --live (Always-Live Inverted Control Window) is planned for Phase 2.")
		fmt.Fprintln(os.Stderr, "Run 'etch dev [pkg]' now for Standard Dev Mode (Build-Before-Swap, state handover, live tokens, and ctl).")
		return 2
	}

	pkg := "."
	if fs.NArg() > 0 {
		pkg = fs.Arg(0)
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch dev: getwd: %v\n", err)
		return 1
	}

	var appArgs []string
	if strings.TrimSpace(*appArgsStr) != "" {
		appArgs = strings.Fields(*appArgsStr)
	}
	if len(watchDirs) == 0 {
		watchDirs = []string{wd}
	}

	cfg := supervisorConfig{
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
		Interactive: isTerminal(os.Stdin),
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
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
		tmpDir:    tmpDir,
		activeBin: filepath.Join(tmpDir, "app"+ext),
		nextBin:   filepath.Join(tmpDir, "app.next"+ext),
	}
	for i, name := range overlayCycleOrder {
		if strings.EqualFold(name, cfg.Overlay) {
			s.overlayIx = i
			break
		}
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

func (s *devSupervisor) writeDiscoveryFiles() func() {
	localAddrFile := filepath.Join(s.cfg.WorkDir, ".etch-dev.addr")
	globalAddrFile := filepath.Join(os.TempDir(), "etch-dev.addr")
	_ = os.WriteFile(localAddrFile, []byte(s.cfg.CtlAddr+"\n"), 0o600)
	_ = os.WriteFile(globalAddrFile, []byte(s.cfg.CtlAddr+"\n"), 0o600)
	return func() {
		_ = os.Remove(localAddrFile)
		if cur, err := os.ReadFile(globalAddrFile); err == nil && strings.TrimSpace(string(cur)) == s.cfg.CtlAddr {
			_ = os.Remove(globalAddrFile)
		}
	}
}

func (s *devSupervisor) Run(ctx context.Context) error {
	defer os.RemoveAll(s.tmpDir)
	cleanAddr := s.writeDiscoveryFiles()
	defer cleanAddr()
	defer s.stopChild()

	buildStart := time.Now()
	if errOut, err := s.compile(ctx, s.activeBin); err != nil {
		if errOut != "" {
			fmt.Fprint(s.cfg.Stderr, errOut)
		}
		return fmt.Errorf("initial build failed: %w", err)
	}
	buildDur := time.Since(buildStart)

	swapStart := time.Now()
	pid, err := s.startChild("")
	if err != nil {
		return err
	}
	swapDur := time.Since(swapStart)
	fmt.Fprintf(s.cfg.Stdout, "[etch dev] ready in %s (pid=%d, ctl=%s)\n", buildDur.Round(time.Millisecond), pid, s.cfg.CtlAddr)
	if s.cfg.OnSwap != nil {
		s.cfg.OnSwap(pid, buildDur, swapDur)
	}

	if s.cfg.Interactive {
		fmt.Fprintln(s.cfg.Stdout, "[etch dev] shortcuts: r+Enter=reload, o+Enter=cycle overlay, p+Enter=probe summary, q+Enter=quit")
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

	keyCh := make(chan string, 8)
	if s.cfg.Interactive {
		go func() {
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				cmd := strings.ToLower(strings.TrimSpace(sc.Text()))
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
				return nil
			case "r", "reload":
				s.rebuildAndSwap(ctx, "manual reload")
			case "o", "overlay":
				s.cycleOverlay()
			case "p", "probe":
				s.printProbeSummary()
			}
		case ev := <-watchCh:
			if ev.Kind&changeToken != 0 && ev.Kind&changeGo == 0 {
				s.applyTokenFiles(ev.TokenFiles)
			}
			if ev.Kind&changeGo != 0 {
				s.rebuildAndSwap(ctx, shortFileList(s.cfg.WorkDir, ev.GoFiles))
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
	args = append(args, "-o", outPath, s.cfg.Pkg)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = s.cfg.WorkDir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s *devSupervisor) rebuildAndSwap(ctx context.Context, reason string) {
	fmt.Fprintf(s.cfg.Stdout, "[etch dev] compiling (%s)...\n", reason)
	buildStart := time.Now()
	errOut, err := s.compile(ctx, s.nextBin)
	buildDur := time.Since(buildStart)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] compile failed in %s (keeping running app alive):\n%s\n", buildDur.Round(time.Millisecond), errOut)
		if s.cfg.OnBuildFailed != nil {
			s.cfg.OnBuildFailed(errOut)
		}
		return
	}

	swapStart := time.Now()
	var stateFile string
	if s.cfg.ReloadState {
		stateFile = s.requestReloadState()
	}

	s.stopChild()
	if err := os.Rename(s.nextBin, s.activeBin); err != nil {
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] binary swap failed: %v\n", err)
		return
	}

	pid, err := s.startChild(stateFile)
	if err != nil {
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] launch failed: %v\n", err)
		return
	}
	swapDur := time.Since(swapStart)
	fmt.Fprintf(s.cfg.Stdout, "[etch dev] rebuilt in %s, swapped in %s (pid=%d)\n",
		buildDur.Round(time.Millisecond), swapDur.Round(time.Millisecond), pid)
	if s.cfg.OnSwap != nil {
		s.cfg.OnSwap(pid, buildDur, swapDur)
	}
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

func (s *devSupervisor) applyTokenFiles(paths []string) {
	merged := make(map[string]any)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			fmt.Fprintf(s.cfg.Stderr, "[etch dev] read token file %s: %v\n", p, err)
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			fmt.Fprintf(s.cfg.Stderr, "[etch dev] invalid token JSON %s: %v\n", p, err)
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
	start := time.Now()
	cl, err := ctl.Dial(s.cfg.CtlAddr)
	if err != nil {
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] token push skipped (ctl unreachable): %v\n", err)
		return
	}
	defer cl.Close()

	resp, err := cl.Command("token apply " + string(payload))
	if err != nil || !resp.OK {
		msg := ""
		if !resp.OK {
			msg = resp.Error
		}
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] token apply failed: %v %s\n", err, msg)
		return
	}
	fmt.Fprintf(s.cfg.Stdout, "[etch dev] tokens hot-patched in %s (0 rebuilds)\n", time.Since(start).Round(100*time.Microsecond))
}

func (s *devSupervisor) cycleOverlay() {
	s.overlayIx = (s.overlayIx + 1) % len(overlayCycleOrder)
	next := overlayCycleOrder[s.overlayIx]
	cl, err := ctl.Dial(s.cfg.CtlAddr)
	if err != nil {
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] overlay switch failed: %v\n", err)
		return
	}
	defer cl.Close()
	if resp, err := cl.Command("overlay set " + next); err != nil || !resp.OK {
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] overlay set %s failed: %v %s\n", next, err, resp.Error)
		return
	}
	s.cfg.Overlay = next
	fmt.Fprintf(s.cfg.Stdout, "[etch dev] overlay = %s\n", next)
}

func (s *devSupervisor) printProbeSummary() {
	cl, err := ctl.Dial(s.cfg.CtlAddr)
	if err != nil {
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] probe summary failed: %v\n", err)
		return
	}
	defer cl.Close()
	resp, err := cl.Command("summary")
	if err != nil || !resp.OK {
		fmt.Fprintf(s.cfg.Stderr, "[etch dev] probe summary failed: %v %s\n", err, resp.Error)
		return
	}
	fmt.Fprintf(s.cfg.Stdout, "[etch dev] summary: %s\n", string(resp.Data))
}

func (s *devSupervisor) startChild(statePath string) (int, error) {
	cmd := exec.Command(s.activeBin, s.cfg.AppArgs...)
	cmd.Dir = s.cfg.WorkDir
	cmd.Stdout = s.cfg.Stdout
	cmd.Stderr = s.cfg.Stderr
	configureChildCmd(cmd)

	env := os.Environ()
	env = append(env,
		"ETCH_DEV=1",
		"ETCH_DEV_CTL="+s.cfg.CtlAddr,
		"ETCH_PROBE_ADDR="+s.cfg.CtlAddr,
		"ETCH_PROBE="+s.cfg.ProbeMask,
		"ETCH_PROBE_OVERLAY="+s.cfg.Overlay,
	)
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
		cp.doneCh <- cmd.Wait()
	}()
	s.mu.Lock()
	s.child = cp
	s.mu.Unlock()
	return cp.pid, nil
}

func (s *devSupervisor) stopChild() {
	s.mu.Lock()
	cp := s.child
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
