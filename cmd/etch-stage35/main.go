package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/probe"
)

func init() { runtime.LockOSThread() }

type stage35Config struct {
	Scenario   string
	Backend    string
	Width      int
	Height     int
	Scale      float64
	Warmup     int
	Frames     int
	Overlay    probe.OverlayMode
	ProbeAddr  string
	IdleCheck  time.Duration
	AutoQuit   bool
	DocKB      int
	Paragraphs int
	Formulas   int
	Pages      int
	AutoDrive  bool
	Tick       time.Duration
}

func main() {
	windowMode := flag.Bool("window", false, "open live OS window running the Incipit Stage 3.5 Workbench")
	scenario := flag.String("scenario", "all", "scenario: all|long-doc-edit|long-doc-1m|theme-morph|desk-page-zoom|progressive-glass-scroll|math-formula-canvas|cjk-atlas-scroll|canvas-glass-pan|scroll-choreography|idle")
	backend := flag.String("backend", "", "backend preference (software, metal, vulkan, d3d11); default tests all available backends")
	frames := flag.Int("frames", 180, "measured frames per scenario in headless mode")
	warmup := flag.Int("warmup", 20, "warmup frames before resetting probe telemetry")
	width := flag.Int("width", 1280, "viewport width in DIPs")
	height := flag.Int("height", 800, "viewport height in DIPs")
	scale := flag.Float64("scale", 2.0, "device scale factor in headless mode")
	overlayStr := flag.String("overlay", "off", "probe overlay mode (off, damage, clips, rebuilds, all)")
	probeAddr := flag.String("probe-addr", os.Getenv("ETCH_PROBE_ADDR"), "optional local probe control endpoint")
	idleCheck := flag.Duration("idle-check", 0, "in -window mode, settle then sample wakeups/s, CPU%%, and phys_footprint")
	autoQuit := flag.Bool("auto-quit", false, "in -window mode with -idle-check, quit automatically after printing report")

	docKB := flag.Int("doc-kb", 64, "long document size in KiB for long-doc-edit")
	paragraphs := flag.Int("paragraphs", 120, "paragraph count for scroll/glass/CJK scenarios")
	formulas := flag.Int("formulas", 48, "vector math formula card count for math-formula-canvas")
	pages := flag.Int("pages", 12, "Desk page thumbnail count for desk-page-zoom")
	autoDrive := flag.Bool("auto-drive", false, "in -window mode, start a 120Hz driver ticker for live stress playback")
	tick := flag.Duration("tick", 8*time.Millisecond, "ticker interval when -auto-drive is enabled")
	flag.Parse()

	cfg := stage35Config{
		Scenario:   strings.ToLower(strings.TrimSpace(*scenario)),
		Backend:    strings.ToLower(strings.TrimSpace(*backend)),
		Width:      max(*width, 640),
		Height:     max(*height, 480),
		Scale:      max(*scale, 1.0),
		Warmup:     max(*warmup, 0),
		Frames:     max(*frames, 1),
		Overlay:    probe.ParseOverlayMode(*overlayStr),
		ProbeAddr:  *probeAddr,
		IdleCheck:  *idleCheck,
		AutoQuit:   *autoQuit,
		DocKB:      max(*docKB, 8),
		Paragraphs: max(*paragraphs, 8),
		Formulas:   max(*formulas, 4),
		Pages:      max(*pages, 4),
		AutoDrive:  *autoDrive,
		Tick:       max(*tick, time.Millisecond),
	}

	if *windowMode {
		runLiveWindow(cfg)
		return
	}
	if err := runHeadless(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "etch-stage35: %v\n", err)
		os.Exit(1)
	}
}

func resolveScenarios(arg string) ([]string, error) {
	all := []string{
		"long-doc-edit",
		"long-doc-1m",
		"theme-morph",
		"desk-page-zoom",
		"progressive-glass-scroll",
		"math-formula-canvas",
		"cjk-atlas-scroll",
		"canvas-glass-pan",
		"scroll-choreography",
	}
	switch arg {
	case "", "all":
		return all, nil
	case "long-doc-edit", "long-doc-1m", "theme-morph", "desk-page-zoom", "progressive-glass-scroll", "math-formula-canvas", "cjk-atlas-scroll", "canvas-glass-pan", "scroll-choreography":
		return []string{arg}, nil
	default:
		return nil, fmt.Errorf("unknown scenario %q", arg)
	}
}

func runHeadless(cfg stage35Config) error {
	backends := enginetest.AvailableBackends()
	if cfg.Backend != "" {
		backends = []string{cfg.Backend}
	}
	scenarios, err := resolveScenarios(cfg.Scenario)
	if err != nil {
		return err
	}

	fmt.Printf("CONFIG    doc_kb=%d paragraphs=%d formulas=%d pages=%d viewport=%dx%d@%.1fx frames=%d warmup=%d\n",
		cfg.DocKB, cfg.Paragraphs, cfg.Formulas, cfg.Pages, cfg.Width, cfg.Height, cfg.Scale, cfg.Frames, cfg.Warmup)
	fmt.Printf("%-8s %-25s %6s %9s %9s %9s %9s %6s %6s %5s %8s %3s %5s %7s | phases_p95(lay/cmt/cmp/gpu/ax)\n",
		"BACKEND", "SCENARIO", "CHUNKS", "P50", "P95", "P99", "MAX", "<120Hz", "<=60Hz", "CPU%", "ALLOC/F", "GC", "REBLD", "PHYS_MB")

	recBuf := make([]probe.FrameRecord, 0, 256)
	totals := make([]time.Duration, 0, 256)

	for _, bk := range backends {
		for _, scName := range scenarios {
			runner, err := buildHeadlessStage35(scName, bk, cfg)
			if err != nil {
				return fmt.Errorf("%s/%s: %w", bk, scName, err)
			}

			for i := 0; i < cfg.Warmup; i++ {
				runner.step(i)
			}
			beforeRebuilds := *runner.rebuilds
			runner.rec.Reset()
			runner.rec.SetOverlay(cfg.Overlay)

			var ms0, ms1 runtime.MemStats
			runtime.ReadMemStats(&ms0)
			cpu0 := processCPUTime()
			wall0 := time.Now()

			for i := 0; i < cfg.Frames; i++ {
				runner.step(cfg.Warmup + i)
			}

			wall := time.Since(wall0)
			cpu1 := processCPUTime()
			runtime.ReadMemStats(&ms1)

			deltaRebuilds := *runner.rebuilds - beforeRebuilds
			sum := runner.rec.Summary()
			recBuf = runner.rec.Recent(recBuf)
			totals = totals[:0]
			under120, under60 := 0, 0
			const budget120Hz = 8333333 * time.Nanosecond
			const budget60Hz = 16666667 * time.Nanosecond
			for i := range recBuf {
				totals = append(totals, recBuf[i].Total)
				if recBuf[i].Total <= budget120Hz {
					under120++
				}
				if recBuf[i].Total <= budget60Hz {
					under60++
				}
			}
			p50, p95, p99, maxT := sum.TotalP50, sum.TotalP95, sum.TotalMax, sum.TotalMax
			hit120Pct, hit60Pct := 0.0, 0.0
			if n := len(totals); n > 0 {
				slices.Sort(totals)
				p50 = totals[(n-1)/2]
				p95 = totals[min(max(((n*95+99)/100)-1, 0), n-1)]
				p99 = totals[min(max(((n*99+99)/100)-1, 0), n-1)]
				maxT = totals[n-1]
				hit120Pct = float64(under120) * 100.0 / float64(n)
				hit60Pct = float64(under60) * 100.0 / float64(n)
			}

			cpuPct := 0.0
			if wall > 0 && cpu1 >= cpu0 {
				cpuPct = float64(cpu1-cpu0) * 100.0 / float64(wall)
			}
			allocPerFrameKB := float64(ms1.TotalAlloc-ms0.TotalAlloc) / float64(cfg.Frames) / 1024.0
			gcDelta := ms1.NumGC - ms0.NumGC
			physMB := float64(processFootprintBytes()) / (1024 * 1024)

			fmt.Printf("%-8s %-25s %6d %9v %9v %9v %9v %5.1f%% %5.1f%% %4.1f%% %6.1fKB %3d %5d %7.1f | %v / %v / %v / %v / %v\n",
				bk, runner.name, runner.chunks, p50, p95, p99, maxT,
				hit120Pct, hit60Pct, cpuPct, allocPerFrameKB, gcDelta, deltaRebuilds, physMB,
				sum.PhaseP95[probe.PhaseLayout], sum.PhaseP95[probe.PhaseCommit], sum.PhaseP95[probe.PhaseCompile],
				sum.PhaseP95[probe.PhaseGPUEncode], sum.PhaseP95[probe.PhaseAccess])

			runner.close()
			if runner.strictSteady && deltaRebuilds != 0 {
				return fmt.Errorf("%s/%s fairness failure: %d root rebuilds during steady loop", bk, scName, deltaRebuilds)
			}
		}
	}
	return nil
}
