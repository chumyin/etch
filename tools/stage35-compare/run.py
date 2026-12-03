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
    "ThemeMorph|"
    "DeskPageZoom|"
    "ProgressiveGlassScroll|"
    "MathFormulaCanvas|"
    "CJKAtlasScroll|"
    "CanvasGlassPan|"
    "ScrollChoreography"
    ")"
)

HEAVY_SPECS = [
    ("BenchmarkStage35LongDoc1MEdit", "3", "3x"),
    ("BenchmarkStage35LongDoc1MColdOpen", "3", "1x"),
]

SCENARIOS = [
    ("LongDocEdit", "64 KiB wrapped doc mid-IME edit (`P5` baseline)"),
    ("LongDoc1MEdit", "1 MiB wrapped doc mid-IME edit (`P5` gate)"),
    ("LongDoc1MColdOpen", "1 MiB wrapped doc cold first frame (`P5` cold open)"),
    ("ThemeMorph", "360ms Light/Dark theme transition over 24 rich paras"),
    ("DeskPageZoom", "12 Desk thumbnails + continuous scaled active Page"),
    ("ProgressiveGlassScroll", "120 rich cards scrolling under 2 progressive blur pills"),
    ("MathFormulaCanvas", "48 dense cubic/quad Bezier formula cards scrolling"),
    ("CJKAtlasScroll", "120 high-diversity CJK multi-size/weight cards scrolling"),
    ("CanvasGlassPan", "2,400 interactive cards panning + pointer sweep + glass HUD (`P1` gate)"),
    ("ScrollChoreography", "200 cards + scroll-linked collapsing glass header & progress (`P7` gate)"),
]

BENCH_RE = re.compile(
    r"^(BenchmarkStage35\w+?)(?:/metal)?-\d+\s+\d+\s+([0-9.]+)\s+ns/op"
    r".*?(\d+)\s+B/op\s+(\d+)\s+allocs/op"
)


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


def bench_etch(smoke_only: bool) -> str:
    out_file = RESULTS_DIR / "etch.txt"
    if not smoke_only:
        out_file.unlink(missing_ok=True)
    run_nix_go(ETCH_DIR, ["test", "-count=1", "-run", "^TestStage35(IncipitFairnessAndParity|Wave1ScenariosSmoke)$", "./ui"])
    if smoke_only:
        return ""
    run_nix_go(
        ETCH_DIR,
        [
            "test",
            "-run=^$",
            f"-bench={STEADY_REGEX}/metal$",
            "-count=5",
            "-benchtime=100ms",
            "-benchmem",
            "./ui",
        ],
        out_file,
    )
    for name, count, btime in HEAVY_SPECS:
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


def bench_mygo_repo(name: str, repo: Path, smoke_only: bool) -> str:
    out_file = RESULTS_DIR / f"{name}.txt"
    if not smoke_only:
        out_file.unlink(missing_ok=True)
    hook_dst, bench_dst = overlay_mygo(repo)
    try:
        run_nix_go(repo, ["test", "-count=1", "-run", "^TestStage35CompareSmoke$", "./plugins/glass"])
        if smoke_only:
            return ""
        run_nix_go(
            repo,
            [
                "test",
                "-run=^$",
                f"-bench={STEADY_REGEX}$",
                "-count=5",
                "-benchtime=100ms",
                "-benchmem",
                "./plugins/glass",
            ],
            out_file,
        )
        for bname, count, btime in HEAVY_SPECS:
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


def parse_results(text: str) -> dict[str, tuple[float, int, int]]:
    buckets: dict[str, list[tuple[float, int, int]]] = {}
    for line in text.splitlines():
        m = BENCH_RE.match(line.strip())
        if not m:
            continue
        short = m.group(1).removeprefix("BenchmarkStage35")
        buckets.setdefault(short, []).append((float(m.group(2)), int(m.group(3)), int(m.group(4))))
    return {
        k: (
            statistics.median(v[0] for v in vals),
            int(statistics.median(v[1] for v in vals)),
            int(statistics.median(v[2] for v in vals)),
        )
        for k, vals in buckets.items()
    }


def fmt_lat(ns: float) -> str:
    if ns >= 1e6:
        return f"{ns / 1e6:.3f} ms"
    if ns >= 1e3:
        return f"{ns / 1e3:.1f} us"
    return f"{ns:.1f} ns"


def fmt_ratio(other_ns: float, etch_ns: float) -> str:
    r = other_ns / etch_ns
    return f"{r:.2f}x"


def write_report(etch_res, evil_res, mygo_res):
    lines = [
        "# Stage 3.5 — 3-Way Metal Offscreen Baseline (`Etch` vs. `Evil-MyGo` vs. `MyGo`)\n\n",
        "- **Date:** 2026-12-03\n",
        "- **Host & Mode:** Apple M5 Pro (`darwin/arm64`, automatic power mode on battery), `CGO_ENABLED=0`, `1280×800 @2x` (`2560×1600` Metal offscreen), sequential solo runs (`-count=5 -benchtime=100ms` steady; `-count=3 -benchtime=3x` / `1x` for 1 MiB docs)\n",
        "- **Raw Logs:** [etch.txt](stage35-3way/etch.txt) · [evil-mygo.txt](stage35-3way/evil-mygo.txt) · [mygo.txt](stage35-3way/mygo.txt)\n\n",
        "| Scenario | Etch (`ns` / `allocs`) | Evil-MyGo (`ns` / `allocs`) | MyGo (`ns` / `allocs`) | Etch vs Evil-MyGo | Etch vs MyGo | Purpose |\n",
        "| :--- | ---: | ---: | ---: | :---: | :---: | :--- |\n",
    ]
    for key, desc in SCENARIOS:
        e_ns, e_b, e_a = etch_res[key]
        v_ns, v_b, v_a = evil_res[key]
        m_ns, m_b, m_a = mygo_res[key]
        lines.append(
            f"| `{key}` | `{fmt_lat(e_ns)}` (`{e_b} B`, `{e_a}`) | "
            f"`{fmt_lat(v_ns)}` (`{v_b} B`, `{v_a}`) | "
            f"`{fmt_lat(m_ns)}` (`{m_b} B`, `{m_a}`) | "
            f"**`{fmt_ratio(v_ns, e_ns)}`** | **`{fmt_ratio(m_ns, e_ns)}`** | {desc} |\n"
        )
    REPORT_PATH.write_text("".join(lines), encoding="utf-8")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--smoke-only", action="store_true")
    args = parser.parse_args()

    RESULTS_DIR.mkdir(parents=True, exist_ok=True)
    etch_txt = bench_etch(args.smoke_only)
    evil_txt = bench_mygo_repo("evil-mygo", EVIL_MYGO_DIR, args.smoke_only)
    mygo_txt = bench_mygo_repo("mygo", MYGO_DIR, args.smoke_only)

    if args.smoke_only:
        print("Smoke tests PASSED on etch, evil-mygo, and mygo.")
        return

    etch_res = parse_results(etch_txt)
    evil_res = parse_results(evil_txt)
    mygo_res = parse_results(mygo_txt)
    write_report(etch_res, evil_res, mygo_res)
    print(REPORT_PATH.read_text(encoding="utf-8"))


if __name__ == "__main__":
    main()
