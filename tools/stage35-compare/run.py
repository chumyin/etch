#!/usr/bin/env python3
"""Run 3-way Stage 3.5 Metal offscreen comparison sequentially across Etch, Evil-MyGo, and MyGo."""

from __future__ import annotations

import argparse
import re
import shutil
import statistics
import subprocess
from pathlib import Path

HERE = Path(__file__).resolve().parent
ETCH_DIR = HERE.parent.parent
TIDEBOOK_DIR = ETCH_DIR.parent
EVIL_MYGO_DIR = TIDEBOOK_DIR / "evil-mygo"
MYGO_DIR = TIDEBOOK_DIR / "mygo"
RESULTS_DIR = ETCH_DIR / "references" / "stage35-3way"
REPORT_PATH = ETCH_DIR / "references" / "STAGE_35_3WAY_BASELINE_2026-12-03.md"

HOOK_TMPL = HERE / "mygo_stage35_hook.go.tmpl"
BENCH_TMPL = HERE / "mygo_stage35_bench_test.go.tmpl"

STEADY_REGEX = (
    "^BenchmarkStage35("
    "LongDocEdit|"
    "CustomEditor1MEdit|"
    "ThemeMorph|"
    "DeskPageZoom|"
    "ProgressiveGlassScroll|"
    "MathFormulaCanvas|"
    "CJKAtlasScroll|"
    "CanvasGlassPan|"
    "ScrollChoreography|"
    "ZoomRotateGlyphCanvas"
    ")"
)

HEAVY_SPECS = [
    ("BenchmarkStage35LongDoc1MEdit", "3", "3x"),
    ("BenchmarkStage35LongDoc1MColdOpen", "3", "1x"),
    ("BenchmarkStage35VectorZoomCurves", "3", "5x"),
    ("BenchmarkStage35ParallelGridReflow", "3", "5x"),
    ("BenchmarkStage35StallMotionIsolation", "3", "2x"),
]

WAVE3_STEADY_REGEX = "^BenchmarkStage35(ZoomRotateGlyphCanvas)"
WAVE3_HEAVY_SPECS = [
    ("BenchmarkStage35VectorZoomCurves", "3", "5x"),
    ("BenchmarkStage35ParallelGridReflow", "3", "5x"),
    ("BenchmarkStage35StallMotionIsolation", "3", "2x"),
]

SCENARIOS = [
    ("LongDocEdit", "64 KiB wrapped doc mid-IME edit (`P5` baseline)"),
    ("LongDoc1MEdit", "1 MiB wrapped doc mid-IME edit (`P5` gate)"),
    ("LongDoc1MColdOpen", "1 MiB wrapped doc cold first frame (`P5` cold open)"),
    ("CustomEditor1MEdit", "1 MiB mixed-block custom editor (NodeAnchor/DocLayout SubChunks vs block-virtualized Draw)"),
    ("ThemeMorph", "360ms Light/Dark theme transition over 24 rich paras"),
    ("DeskPageZoom", "12 Desk thumbnails + continuous scaled active Page"),
    ("ProgressiveGlassScroll", "120 rich cards scrolling under 2 progressive blur pills"),
    ("MathFormulaCanvas", "48 dense cubic/quad Bezier formula cards scrolling"),
    ("CJKAtlasScroll", "120 high-diversity CJK multi-size/weight cards scrolling"),
    ("CanvasGlassPan", "2,400 interactive cards panning + pointer sweep + glass HUD (`P1` gate)"),
    ("ScrollChoreography", "200 cards + scroll-linked collapsing glass header & progress (`P7` gate)"),
    ("VectorZoomCurves", "120 distinct 24-seg cubic/quad emblems panning under live `0.55x–2.8x` zoom+rotate (`P3.1` gate)"),
    ("ZoomRotateGlyphCanvas", "24 floating CJK/math glyph cards under live `0.45x–3.2x` scale+rotate motion (`P3.2` gate)"),
    ("ParallelGridReflow", "240 multi-line rich cards reflowing & re-wrapping across width `1220 ↔ 960` (`P6.2` gate)"),
    ("StallMotionIsolation", "12-frame 120Hz scroll burst across deterministic 15ms L2 rebuild stall (`P6.1` gate)"),
]

BENCH_RE = re.compile(
    r"^(BenchmarkStage35\w+?)(?:/metal)?-\d+\s+\d+\s+([0-9.]+)\s+ns/op"
    r"(?:.*?\s([0-9.]+)\s+dropped-vsyncs/op)?(?:.*?\s([0-9.]+)\s+max-frame-ms)?"
    r".*?(\d+)\s+B/op\s+(\d+)\s+allocs/op"
)
DROPPED_RE = re.compile(r"\s([0-9.]+)\s+dropped-vsyncs/op")
MAX_FRAME_RE = re.compile(r"\s([0-9.]+)\s+max-frame-ms")


def run_nix_go(cwd: Path, args: list[str], capture_to: Path | None = None) -> str:
    cmd = [
        "nix",
        "develop",
        str(ETCH_DIR),
        "-c",
        "env",
        "CGO_ENABLED=0",
        "GOWORK=off",
        "go",
        *args,
    ]
    res = subprocess.run(cmd, cwd=str(cwd), text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    if res.returncode != 0:
        raise RuntimeError(f"Command {' '.join(cmd)} in {cwd} failed ({res.returncode}):\n{res.stdout}")
    if capture_to is not None:
        capture_to.parent.mkdir(parents=True, exist_ok=True)
        with capture_to.open("a", encoding="utf-8") as fh:
            fh.write(res.stdout)
    return res.stdout


def overlay_mygo(repo: Path):
    hook_dst = repo / "ui" / "stage35_metal_hook.go"
    bench_dst = repo / "plugins" / "glass" / "stage35_compare_bench_test.go"
    shutil.copyfile(HOOK_TMPL, hook_dst)
    shutil.copyfile(BENCH_TMPL, bench_dst)
    return hook_dst, bench_dst


def bench_etch(smoke_only: bool, wave3_only: bool = False) -> str:
    out_file = RESULTS_DIR / "etch.txt"
    if not smoke_only:
        out_file.unlink(missing_ok=True)
    run_nix_go(
        ETCH_DIR,
        ["test", "-count=1", "-run", "^TestStage35(IncipitFairnessAndParity|Wave1ScenariosSmoke|Wave3ScenariosSmoke|CustomEditorSmoke)$", "./ui"],
    )
    if smoke_only:
        return ""
    steady = WAVE3_STEADY_REGEX if wave3_only else STEADY_REGEX
    heavies = WAVE3_HEAVY_SPECS if wave3_only else HEAVY_SPECS
    run_nix_go(
        ETCH_DIR,
        [
            "test",
            "-run=^$",
            f"-bench={steady}/metal$",
            "-count=5",
            "-benchtime=100ms",
            "-benchmem",
            "./ui",
        ],
        out_file,
    )
    for name, count, btime in heavies:
        run_nix_go(
            ETCH_DIR,
            [
                "test",
                "-run=^$",
                f"-bench=^{name}/metal$",
                f"-count={count}",
                f"-benchtime={btime}",
                "-benchmem",
                "./ui",
            ],
            out_file,
        )
    return out_file.read_text(encoding="utf-8")


def bench_mygo_repo(name: str, repo: Path, smoke_only: bool, wave3_only: bool = False) -> str:
    out_file = RESULTS_DIR / f"{name}.txt"
    if not smoke_only:
        out_file.unlink(missing_ok=True)
    hook_dst, bench_dst = overlay_mygo(repo)
    try:
        run_nix_go(repo, ["test", "-count=1", "-run", "^TestStage35CompareSmoke$", "./plugins/glass"])
        if smoke_only:
            return ""
        steady = WAVE3_STEADY_REGEX if wave3_only else STEADY_REGEX
        heavies = WAVE3_HEAVY_SPECS if wave3_only else HEAVY_SPECS
        run_nix_go(
            repo,
            [
                "test",
                "-run=^$",
                f"-bench={steady}$",
                "-count=5",
                "-benchtime=100ms",
                "-benchmem",
                "./plugins/glass",
            ],
            out_file,
        )
        for bname, count, btime in heavies:
            run_nix_go(
                repo,
                [
                    "test",
                    "-run=^$",
                    f"-bench=^{bname}$",
                    f"-count={count}",
                    f"-benchtime={btime}",
                    "-benchmem",
                    "./plugins/glass",
                ],
                out_file,
            )
        return out_file.read_text(encoding="utf-8")
    finally:
        hook_dst.unlink(missing_ok=True)
        bench_dst.unlink(missing_ok=True)


def parse_results(text: str) -> dict[str, tuple[float, int, int, float | None, float | None]]:
    buckets: dict[str, list[tuple[float, int, int, float | None, float | None]]] = {}
    for line in text.splitlines():
        s = line.strip()
        m = re.match(r"^(BenchmarkStage35\w+?)(?:/metal)?-\d+\s+\d+\s+([0-9.]+)\s+ns/op.*?(\d+)\s+B/op\s+(\d+)\s+allocs/op", s)
        if not m:
            continue
        short = m.group(1).removeprefix("BenchmarkStage35")
        dm = DROPPED_RE.search(s)
        mm = MAX_FRAME_RE.search(s)
        dropped = float(dm.group(1)) if dm else None
        max_ms = float(mm.group(1)) if mm else None
        buckets.setdefault(short, []).append((float(m.group(2)), int(m.group(3)), int(m.group(4)), dropped, max_ms))
    out: dict[str, tuple[float, int, int, float | None, float | None]] = {}
    for k, vals in buckets.items():
        d_vals = [v[3] for v in vals if v[3] is not None]
        m_vals = [v[4] for v in vals if v[4] is not None]
        out[k] = (
            statistics.median(v[0] for v in vals),
            int(statistics.median(v[1] for v in vals)),
            int(statistics.median(v[2] for v in vals)),
            statistics.median(d_vals) if d_vals else None,
            statistics.median(m_vals) if m_vals else None,
        )
    return out


def fmt_lat(ns: float) -> str:
    if ns >= 1e6:
        return f"{ns / 1e6:.3f} ms"
    if ns >= 1e3:
        return f"{ns / 1e3:.1f} us"
    return f"{ns:.1f} ns"


def fmt_cell(entry: tuple[float, int, int, float | None, float | None]) -> str:
    ns, b, a, dropped, max_ms = entry
    extra = ""
    if max_ms is not None and dropped is not None:
        extra = f", `max {max_ms:.1f}ms`, `{dropped:.1f} drop`"
    return f"`{fmt_lat(ns)}` (`{b} B`, `{a}`{extra})"


def fmt_ratio(other_ns: float, etch_ns: float) -> str:
    r = other_ns / etch_ns
    return f"{r:.2f}x"


def write_report(etch_res, evil_res, mygo_res, wave3_only: bool = False):
    scenarios = [s for s in SCENARIOS if s[0] in etch_res]
    lines = [
        "# Stage 3.5 — 3-Way Metal Offscreen Baseline (`Etch` vs. `Evil-MyGo` vs. `MyGo`)\n\n",
        "- **Date:** 2026-12-03\n",
        "- **Host & Mode:** Apple M5 Pro (`darwin/arm64`, automatic power mode on battery), `CGO_ENABLED=0`, `1280×800 @2x` (`2560×1600` Metal offscreen), sequential solo runs (`-count=5 -benchtime=100ms` steady; `-count=3` finite-N for 1 MiB docs & Wave 3 heavy gates)\n",
        "- **Raw Logs:** [etch.txt](stage35-3way/etch.txt) · [evil-mygo.txt](stage35-3way/evil-mygo.txt) · [mygo.txt](stage35-3way/mygo.txt)\n\n",
        "| Scenario | Etch (`ns` / `allocs`) | Evil-MyGo (`ns` / `allocs`) | MyGo (`ns` / `allocs`) | Etch vs Evil-MyGo | Etch vs MyGo | Purpose |\n",
        "| :--- | ---: | ---: | ---: | :---: | :---: | :--- |\n",
    ]
    for key, desc in scenarios:
        e = etch_res[key]
        v = evil_res[key]
        m = mygo_res[key]
        lines.append(
            f"| `{key}` | {fmt_cell(e)} | "
            f"{fmt_cell(v)} | "
            f"{fmt_cell(m)} | "
            f"**`{fmt_ratio(v[0], e[0])}`** | **`{fmt_ratio(m[0], e[0])}`** | {desc} |\n"
        )
    out = "".join(lines)
    if not wave3_only:
        REPORT_PATH.write_text(out, encoding="utf-8")
    else:
        print(out)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--smoke-only", action="store_true")
    parser.add_argument("--wave3-only", action="store_true")
    args = parser.parse_args()

    RESULTS_DIR.mkdir(parents=True, exist_ok=True)
    etch_txt = bench_etch(args.smoke_only, args.wave3_only)
    evil_txt = bench_mygo_repo("evil-mygo", EVIL_MYGO_DIR, args.smoke_only, args.wave3_only)
    mygo_txt = bench_mygo_repo("mygo", MYGO_DIR, args.smoke_only, args.wave3_only)

    if args.smoke_only:
        print("Smoke tests PASSED on etch, evil-mygo, and mygo.")
        return

    etch_res = parse_results(etch_txt)
    evil_res = parse_results(evil_txt)
    mygo_res = parse_results(mygo_txt)
    write_report(etch_res, evil_res, mygo_res, args.wave3_only)
    if not args.wave3_only:
        print(REPORT_PATH.read_text(encoding="utf-8"))


if __name__ == "__main__":
    main()
