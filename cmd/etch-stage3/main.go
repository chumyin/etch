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

type stage3Config struct {
	Scenario  string
	Backend   string
	Width     int
	Height    int
	Scale     float64
	Warmup    int
	Frames    int
	Overlay   probe.OverlayMode
	ProbeAddr string
	IdleCheck time.Duration
	AutoQuit  bool

	// Controllable item-count parameters for both headless & live window modes.
	Rows      int
	Cards     int
	ListItems int
	GridRows  int
	GridCols  int
	Blocks    int
	Badges    int
	AutoDrive bool
	Tick      time.Duration
}

type labelPool struct {
	sidebar []string
	list    []string
	cards   []string
	morph   []string
	tasks   []string
	outline []string
	grid    [][4]string
}

func makeLabelPool(cfg stage3Config) *labelPool {
	rowMax := max(cfg.Rows, 3000)
	sidebar := make([]string, rowMax)
	list := make([]string, rowMax)
	for i := range rowMax {
		sidebar[i] = fmt.Sprintf("src/pkg_%02d/mod_%04d.go", i/100, i)
		list[i] = fmt.Sprintf("Item %04d — Etch Stage 3 Retained List", i)
	}

	cardMax := max(cfg.Cards, 120)
	cards := make([]string, cardMax)
	morph := make([]string, cardMax)
	for i := range cardMax {
		cards[i] = fmt.Sprintf("Card %03d", i+1)
		morph[i] = fmt.Sprintf("Workspace %02d", i+1)
	}

	taskMax := max(cfg.ListItems, 200)
	tasks := make([]string, taskMax)
	for i := range taskMax {
		tasks[i] = fmt.Sprintf("Task #%03d — Render & Layout Pipeline", i)
	}

	outline := make([]string, 16)
	for i := range outline {
		outline[i] = fmt.Sprintf("§ %d. Section Heading", i+1)
	}

	grid := make([][4]string, cfg.GridRows)
	for i := range grid {
		grid[i][0] = fmt.Sprintf("svc-%04d", i)
		grid[i][1] = fmt.Sprintf("%.2f ms", 0.35+float64(i%40)*0.04)
		grid[i][2] = "healthy"
		grid[i][3] = fmt.Sprintf("r%d-c%d", i, i%max(cfg.GridCols, 1))
	}

	return &labelPool{
		sidebar: sidebar,
		list:    list,
		cards:   cards,
		morph:   morph,
		tasks:   tasks,
		outline: outline,
		grid:    grid,
	}
}

func main() {
	windowMode := flag.Bool("window", false, "open the redesigned live OS window running Stage 3 workbench")
	scenario := flag.String("scenario", "all", "scenario: all|core|complex|hover|field|typing|list-edit|list3000-edit|list-scroll|list3000-scroll|glass|page|studio-workspace|morph-gallery|animated-list|live-data-grid|incipit-canvas|idle")
	backend := flag.String("backend", "", "backend preference (software, metal, vulkan, d3d11); default tests all available backends")
	frames := flag.Int("frames", 180, "measured frames per scenario in headless mode")
	warmup := flag.Int("warmup", 20, "warmup frames before resetting probe telemetry")
	width := flag.Int("width", 1280, "viewport width in DIPs")
	height := flag.Int("height", 800, "viewport height in DIPs")
	scale := flag.Float64("scale", 2.0, "device scale factor in headless mode")
	overlayStr := flag.String("overlay", "off", "probe overlay mode (off, damage, clips, rebuilds, all)")
	probeAddr := flag.String("probe-addr", os.Getenv("ETCH_PROBE_ADDR"), "optional local probe control endpoint")
	idleCheck := flag.Duration("idle-check", 0, "in -window mode, settle then sample wakeups/s, CPU%%, and memory over this duration")
	autoQuit := flag.Bool("auto-quit", false, "in -window mode with -idle-check, quit automatically after printing report")

	rows := flag.Int("rows", 2000, "sidebar/list row count (studio-workspace, list-edit, list-scroll)")
	cards := flag.Int("cards", 48, "card count (morph-gallery, hover)")
	listItems := flag.Int("list-items", 200, "keyed animated row count (animated-list)")
	gridRows := flag.Int("grid-rows", 1500, "data grid row count (live-data-grid)")
	gridCols := flag.Int("grid-cols", 4, "data grid column count (live-data-grid, min 3)")
	blocks := flag.Int("blocks", 64, "retained canvas block count (incipit-canvas, page)")
	badges := flag.Int("badges", 12, "reactive inspector metric card count (studio-workspace)")
	autoDrive := flag.Bool("auto-drive", false, "in -window mode, start a 120Hz driver ticker for live stress playback")
	tick := flag.Duration("tick", 8*time.Millisecond, "ticker interval when -auto-drive is enabled")
	flag.Parse()

	cfg := stage3Config{
		Scenario:  strings.ToLower(strings.TrimSpace(*scenario)),
		Backend:   strings.ToLower(strings.TrimSpace(*backend)),
		Width:     max(*width, 640),
		Height:    max(*height, 480),
		Scale:     max(*scale, 1.0),
		Warmup:    max(*warmup, 0),
		Frames:    max(*frames, 1),
		Overlay:   probe.ParseOverlayMode(*overlayStr),
		ProbeAddr: *probeAddr,
		IdleCheck: *idleCheck,
		AutoQuit:  *autoQuit,
		Rows:      max(*rows, 1),
		Cards:     max(*cards, 1),
		ListItems: max(*listItems, 1),
		GridRows:  max(*gridRows, 1),
		GridCols:  max(*gridCols, 3),
		Blocks:    max(*blocks, 1),
		Badges:    max(*badges, 1),
		AutoDrive: *autoDrive,
		Tick:      max(*tick, time.Millisecond),
	}

	if *windowMode {
		runLiveWindow(cfg)
		return
	}
	if err := runHeadless(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "etch-stage3: %v\n", err)
		os.Exit(1)
	}
}

func resolveScenarios(arg string) ([]string, error) {
	core := []string{"hover", "field", "typing", "list-edit", "list-scroll", "glass", "page"}
	complex := []string{"studio-workspace", "morph-gallery", "animated-list", "live-data-grid", "incipit-canvas"}
	switch arg {
	case "", "all":
		return append(core, complex...), nil
	case "core":
		return core, nil
	case "complex":
		return complex, nil
	case "hover", "field", "typing", "list-edit", "list3000-edit", "list-scroll", "list3000-scroll",
		"glass", "page", "studio-workspace", "morph-gallery", "animated-list", "live-data-grid", "incipit-canvas":
		return []string{arg}, nil
	default:
		return nil, fmt.Errorf("unknown scenario %q", arg)
	}
}

func runHeadless(cfg stage3Config) error {
	backends := enginetest.AvailableBackends()
	if cfg.Backend != "" {
		backends = []string{cfg.Backend}
	}
	scenarios, err := resolveScenarios(cfg.Scenario)
	if err != nil {
		return err
	}
	pool := makeLabelPool(cfg)

	fmt.Printf("CONFIG    rows=%d cards=%d list_items=%d grid=%dx%d blocks=%d badges=%d viewport=%dx%d@%.1fx frames=%d warmup=%d\n",
		cfg.Rows, cfg.Cards, cfg.ListItems, cfg.GridRows, cfg.GridCols, cfg.Blocks, cfg.Badges, cfg.Width, cfg.Height, cfg.Scale, cfg.Frames, cfg.Warmup)
	fmt.Printf("%-9s %-17s %6s %9s %9s %9s %9s %7s %6s %9s %4s %8s %7s\n",
		"BACKEND", "SCENARIO", "CHUNKS", "P50", "P95", "P99", "MAX", "<=120Hz", "CPU%", "ALLOC/F", "GC", "REBUILDS", "PHYS_MB")

	recBuf := make([]probe.FrameRecord, 0, 256)
	totals := make([]time.Duration, 0, 256)

	for _, bk := range backends {
		for _, scName := range scenarios {
			runner, err := buildHeadlessScenario(scName, bk, cfg, pool)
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
			recBuf = runner.rec.Recent(recBuf)
			totals = totals[:0]
			under120 := 0
			const budget120Hz = 8333333 * time.Nanosecond
			for i := range recBuf {
				totals = append(totals, recBuf[i].Total)
				if recBuf[i].Total <= budget120Hz {
					under120++
				}
			}
			var p50, p95, p99, maxT time.Duration
			var hit120Pct float64
			if n := len(totals); n > 0 {
				slices.Sort(totals)
				p50 = totals[(n-1)/2]
				p95 = totals[min(max(((n*95+99)/100)-1, 0), n-1)]
				p99 = totals[min(max(((n*99+99)/100)-1, 0), n-1)]
				maxT = totals[n-1]
				hit120Pct = float64(under120) * 100.0 / float64(n)
			} else {
				sum := runner.rec.Summary()
				p50, p95, p99, maxT = sum.TotalP50, sum.TotalP95, sum.TotalMax, sum.TotalMax
			}

			cpuPct := 0.0
			if wall > 0 && cpu1 >= cpu0 {
				cpuPct = float64(cpu1-cpu0) * 100.0 / float64(wall)
			}
			allocPerFrameKB := float64(ms1.TotalAlloc-ms0.TotalAlloc) / float64(cfg.Frames) / 1024.0
			gcDelta := ms1.NumGC - ms0.NumGC
			physMB := float64(processFootprintBytes()) / (1024 * 1024)

			fmt.Printf("%-9s %-17s %6d %9v %9v %9v %9v %6.1f%% %5.1f%% %7.1fKB %4d %8d %7.1f\n",
				bk, runner.name, runner.chunks, p50, p95, p99, maxT,
				hit120Pct, cpuPct, allocPerFrameKB, gcDelta, deltaRebuilds, physMB)

			runner.close()
			if runner.strictSteady && deltaRebuilds != 0 {
				return fmt.Errorf("%s/%s fairness failure: %d root rebuilds during steady loop", bk, scName, deltaRebuilds)
			}
		}
	}
	return nil
}
