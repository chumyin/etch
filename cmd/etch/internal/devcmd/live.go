package devcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/ekesti/etch/internal/devhost/host"
	"github.com/ekesti/etch/internal/os/bootstrap"
)

func runLiveDevCmd(ctx context.Context, stop context.CancelFunc, cfg supervisorConfig) int {
	runtime.LockOSThread()

	shmDir, err := os.MkdirTemp("", "etch-live-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch dev --live: mkdirtemp: %v\n", err)
		return 1
	}
	defer os.RemoveAll(shmDir)

	sockAddr := defaultLiveHostAddr()
	appName := filepath.Base(cfg.WorkDir)
	if cfg.Pkg != "" && cfg.Pkg != "." {
		base := filepath.Base(cfg.Pkg)
		if base != "" && base != "." {
			appName = base
		}
	}

	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()

	liveHost, err := host.New(host.Config{
		Backend:        bootstrap.NewBackend(),
		Addr:           sockAddr,
		SHMDir:         shmDir,
		AppName:        appName,
		ShowDiff:       cfg.LiveDiff,
		AlwaysShowPill: true,
		OnQuit: func() {
			runCancel()
			if stop != nil {
				stop()
			}
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch dev --live: init host: %v\n", err)
		return 1
	}

	cfg.LiveHostAddr = liveHost.Addr()
	cfg.OnBuilding = func(reason string) {
		liveHost.SetBuilding(reason)
	}
	cfg.OnBuildError = func(title, errText string) {
		liveHost.SetError(title, errText)
	}
	cfg.OnSynced = func(totalDur time.Duration) {
		liveHost.SetSynced(totalDur)
	}
	cfg.OnChildCrash = func(stderrTail string) {
		liveHost.SetError("App Crashed", stderrTail)
	}
	cfg.OnToggleDiff = func() bool {
		next := !liveHost.DiffEnabled()
		liveHost.SetDiffEnabled(next)
		return next
	}
	cfg.OnClearVault = liveHost.ClearStateVault
	cfg.OnHostRestart = func(reason string) {
		liveHost.ClearStateVault()
		liveHost.SetBuilding("Tier 3 · " + reason)
	}
	cfg.OnBeginHotPatch = liveHost.BeginHotPatch
	cfg.OnCancelHotPatch = liveHost.CancelHotPatch

	sup, err := newDevSupervisor(cfg)
	if err != nil {
		liveHost.Quit()
		fmt.Fprintf(os.Stderr, "etch dev --live: %v\n", err)
		return 1
	}

	supErrCh := make(chan error, 1)
	go func() {
		serr := sup.Run(runCtx)
		supErrCh <- serr
		liveHost.Quit()
	}()

	hostErr := liveHost.Run()
	runCancel()
	supErr := <-supErrCh

	if hostErr != nil && !errors.Is(hostErr, context.Canceled) {
		fmt.Fprintf(os.Stderr, "etch dev --live: host error: %v\n", hostErr)
		return 1
	}
	if supErr != nil && !errors.Is(supErr, context.Canceled) {
		fmt.Fprintf(os.Stderr, "etch dev --live: %v\n", supErr)
		return 1
	}
	return 0
}

func defaultLiveHostAddr() string {
	if runtime.GOOS == "windows" {
		return "127.0.0.1:0"
	}
	// Keep socket path well under macOS sun_path 104-byte limit.
	return fmt.Sprintf("/tmp/etch-live-%d.sock", os.Getpid())
}
