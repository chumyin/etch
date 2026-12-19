+++
title = "Benchmarks"
nav_title = "Benchmark"
description = "Etch measured beside NSH, MyGo, zgui, GPUI and egui under real input in GUI Bench on DGX Spark (ARM64, Vulkan 1.4.341, 144 Hz)."
layout = "landing"
+++

# Etch Benchmarks

The same dashboard built in Etch and seven other frameworks, driven by real input in [GUI Bench](https://github.com/huacnlee/gui-bench).

Run on DGX Spark (`ARM64` · `Vulkan 1.4.341` · `fakeland` 1280×800 @ 144 Hz · `iterations: 1`, `launches: 3`). [Test conditions & notes ↓](#conditions)

::benchmark
+++
source = "benchmarks/gui-bench.json"
highlight = ["etch", "nsh", "mygo"]
colors = { etch = "orange", mygo = "blue", nsh = "green" }
details = "#conditions"
default_size = "3000"
default_scale = "linear"
+++
::

## All numbers

Medians at the selected size. Best value in each column is green, worst is red; ↓ lower is better, ↑ higher is better.

::benchmark-table
+++
source = "benchmarks/gui-bench.json"
section = "metrics"
colors = { etch = "orange", mygo = "blue", nsh = "green" }
default_size = "3000"
+++
::

## Frame headroom & budget

Per-frame CPU cost, vblank slack, GPU fence latency, and partial damage inside the 144 Hz (6.94 ms) ceiling at the selected size.

::benchmark-table
+++
source = "benchmarks/gui-bench.json"
section = "headroom"
colors = { etch = "orange", mygo = "blue", nsh = "green" }
default_size = "3000"
+++
::

## Test conditions & run notes {#conditions}

::benchmark-meta
+++
source = "benchmarks/gui-bench.json"
colors = { etch = "orange", mygo = "blue", nsh = "green" }
+++
::

- **2026-12-19 run:** `iterations: 1`, `launches: 3` on DGX Spark (`fakeland`, 1280×800 at 144 Hz, Vulkan 1.4.341). Compare numbers within this run rather than across hosts or with the [original article](https://blog.zortax.de/posts/benchmarking-gui-frameworks).
- **etch** (`ekesti.dev/etch @ 6327b7bd`) is pure Go (`CGO_ENABLED=0`) on native Wayland + Vulkan 1.3 with explicit sync. In *app* it sets `ForVirtualizeNever` to build every order row and message card eagerly; in *list* it uses `ui.Viewport`.
- **NSH culling in *app*:** `nsh` (`0.10.1`, prebuilt runner) and `nsh-rs` (`v0.10.1`, built without `js`/`updater`) only instantiate rows near the viewport by default (about 32 rows at 3,000, not switchable on Linux at v0.8.1), so they are excluded from full-tree *app* rankings. The *list* sizes (`List 10K`, `List 1M`) use each framework's virtual list for like-for-like comparison. Details: [NSH-CULLING.md](https://github.com/huacnlee/gui-bench/blob/main/NSH-CULLING.md).
- **mygo** (`v1.0.0-beta.14`) was rebuilt with `GOARCH=arm64` and reported `0/147` explicit-sync frames.
- **gpui** and **gpui-fast** use [gpui-kit](https://github.com/longbridge/gpui-component) (`apps/gpui-kit`). `gpui-fast` timed out 6/6 on `app/30` `click-menu`, so `app` 300/1000/3000 did not run.
- **Response time** is the median from input event to finished frame (commit plus GPU), excluding the wait for the next refresh. **"skipped"** means the runner's budget rule (any response over 1 s, or hover over 250 ms) aborted the rest of the cell, or the step did not measure.
