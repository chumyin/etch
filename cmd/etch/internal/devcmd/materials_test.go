package devcmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func TestWatcherAndTierMaterialChanges(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	matDir := filepath.Join(dir, "materials")
	if err := os.MkdirAll(matDir, 0o755); err != nil {
		t.Fatal(err)
	}
	matFile := filepath.Join(matDir, "fx.etch.mat")
	if err := os.WriteFile(matFile, []byte("// etch:material name=fx\nreturn frag.color;\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	w := newWatcher(watcherConfig{
		Roots:    []string{dir},
		Poll:     25 * time.Millisecond,
		Debounce: 40 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	evCh := make(chan watchEvent, 4)
	go w.run(ctx, evCh)

	if err := os.WriteFile(matFile, []byte("// etch:material name=fx blend=add\nreturn frag.color;\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var ev watchEvent
	select {
	case ev = <-evCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for .etch.mat watch event")
	}
	if ev.Kind != changeMaterial || len(ev.MaterialFiles) != 1 || ev.MaterialFiles[0] != filepath.Clean(matFile) {
		t.Fatalf("unexpected material watch event: %+v", ev)
	}
	dec := classifyReloadEvent(ev, dir, nil)
	if dec.Tier != tier1ProcessSwap {
		t.Fatalf("classifyReloadEvent(.etch.mat) tier = %s, want tier1-swap", dec.Tier)
	}
}

func TestSupervisorMaterialInitialBuildAndHotReload(t *testing.T) {
	if _, err := exec.LookPath("glslc"); err != nil {
		t.Fatalf("glslc must be available on PATH for devcmd material AOT test: %v", err)
	}

	dir := t.TempDir()
	writeTestModule(t, dir)

	matDir := filepath.Join(dir, "materials")
	if err := os.MkdirAll(matDir, 0o755); err != nil {
		t.Fatal(err)
	}
	matFile := filepath.Join(matDir, "tint.etch.mat")
	if err := os.WriteFile(matFile, []byte(`// etch:material name=tint blend=premul textures=1
return etch_sample(0, frag.uv) * frag.color;
`), 0o644); err != nil {
		t.Fatal(err)
	}

	mainSrc := `package main

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/ekesti/etch/devharness/materials"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

type matStatus struct {
	Name    string ` + "`json:\"name\"`" + `
	Blend   string ` + "`json:\"blend\"`" + `
	SPIRV   int    ` + "`json:\"spirv\"`" + `
}

func main() {
	if _, err := ctl.StartEnv(probe.Default()); err != nil {
		os.Exit(3)
	}
	defer func() { _ = ctl.CloseActive() }()

	done := make(chan struct{})
	var once sync.Once
	quit := func() { once.Do(func() { close(done) }) }

	ctl.RegisterCommand("mat", func(_ []string) (any, error) {
		return matStatus{
			Name:  materials.Tint.Name,
			Blend: materials.Tint.BlendMode.String(),
			SPIRV: len(materials.Tint.SPIRV),
		}, nil
	})
	ctl.RegisterCommand(ctl.CmdSession, func(args []string) (any, error) {
		if len(args) > 0 && args[0] == "quit" {
			time.AfterFunc(10*time.Millisecond, quit)
			return map[string]bool{"quitting": true}, nil
		}
		return map[string]bool{"ok": true}, nil
	})

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-done:
	case <-sig:
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	swapCh := make(chan int, 8)
	failCh := make(chan string, 8)
	ctlAddr := defaultControlAddr(dir)
	if runtime.GOOS != "windows" {
		t.Cleanup(func() { _ = os.Remove(ctlAddr) })
	}

	var outBuf, errBuf safeBuffer
	sup, err := newDevSupervisor(supervisorConfig{
		WorkDir:     dir,
		Pkg:         ".",
		WatchDirs:   []string{dir},
		CtlAddr:     ctlAddr,
		Interval:    30 * time.Millisecond,
		ReloadState: false,
		Stdout:      &outBuf,
		Stderr:      &errBuf,
		OnSwap: func(pid int, _, _ time.Duration) {
			swapCh <- pid
		},
		OnBuildFailed: func(errText string) {
			failCh <- errText
		},
	})
	if err != nil {
		t.Fatalf("newDevSupervisor: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- sup.Run(ctx)
		close(runDone)
	}()
	defer func() {
		cancel()
		for range runDone {
		}
	}()

	var pid1 int
	select {
	case pid1 = <-swapCh:
	case rerr := <-runDone:
		t.Fatalf("supervisor exited early: %v\nstdout:\n%s\nstderr:\n%s", rerr, outBuf.String(), errBuf.String())
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for initial child\nstdout:\n%s\nstderr:\n%s", outBuf.String(), errBuf.String())
	}

	queryMat := func() (name, blend string, spirvLen int, ok bool) {
		cl, err := ctl.Dial(ctlAddr)
		if err != nil {
			return "", "", 0, false
		}
		defer cl.Close()
		resp, cerr := cl.Command("mat")
		if cerr != nil || !resp.OK {
			return "", "", 0, false
		}
		var st struct {
			Name  string `json:"name"`
			Blend string `json:"blend"`
			SPIRV int    `json:"spirv"`
		}
		if json.Unmarshal(resp.Data, &st) != nil {
			return "", "", 0, false
		}
		return st.Name, st.Blend, st.SPIRV, true
	}

	var name, blend string
	var spirvLen int
	for range 40 {
		var ok bool
		name, blend, spirvLen, ok = queryMat()
		if ok {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if name != "tint" || blend != "premul" || spirvLen < 20 {
		t.Fatalf("initial mat status = (name=%q blend=%q spirv=%d), want (tint, premul, >=20)", name, blend, spirvLen)
	}

	// Broken shader edit keeps pid1 alive and triggers OnBuildFailed.
	if err := os.WriteFile(matFile, []byte("// etch:material name=tint blend=add\nreturn nonexistent_fn();\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-failCh:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for material compile failure")
	}
	if sup.ChildPID() != pid1 {
		t.Fatalf("child PID changed during broken material edit: %d -> %d", pid1, sup.ChildPID())
	}

	// Fix shader with blend=add -> regenerates materials_gen.go, rebuilds, and swaps to pid2!
	if err := os.WriteFile(matFile, []byte(`// etch:material name=tint blend=add textures=2
return etch_sample_nv12(frag.uv, true, false) * frag.color;
`), 0o644); err != nil {
		t.Fatal(err)
	}
	var pid2 int
	select {
	case pid2 = <-swapCh:
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for material hot reload\nstdout:\n%s\nstderr:\n%s", outBuf.String(), errBuf.String())
	}
	if pid2 <= 0 || pid2 == pid1 {
		t.Fatalf("expected new PID after material reload, got pid2=%d (pid1=%d)", pid2, pid1)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		name, blend, spirvLen, ok = queryMat()
		if ok && blend == "add" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if name != "tint" || blend != "add" || spirvLen < 20 {
		t.Fatalf("reloaded mat status = (name=%q blend=%q spirv=%d), want (tint, add, >=20)", name, blend, spirvLen)
	}
}
