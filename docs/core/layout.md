[Etch Docs](../README.md) › [Core App & UI](./README.md)

# Layout

Etch's layout engine lives directly inside `ui.View` (L2) and solves Flex (`Row`/`Col`), `Wrap`, CSS-style `Grid`, `ZStack` & floating overlays, `Sticky` pinned headers, intrinsic sizing, custom two-pass containers, responsive container queries, and virtualized viewports—all in a single retained-arena pass with per-node measure caching and zero steady-state allocations.

All lengths and coordinates are in **DIPs** (device-independent pixels, `float32`).

```go
// Imports used on this page
import (
	"fmt"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/ui"
)
```

---

## Box Model and Directionality

Etch uses a **border-box** model: a node's declared `W` and `H` include its padding and inward border thickness.

### Padding and Logical Insets

| Method | Behavior |
| :--- | :--- |
| `Pad(ui.Edge{Top, Right, Bottom, Left})` | Sets physical padding on all four sides. |
| `PadAll(dp)` / `PadXY(x, y)` / `PadTRBL(t, r, b, l)` | Physical padding shorthands. |
| `PadLogical(ui.Edge)` | Treats `Left` as **inline-start** and `Right` as **inline-end** (automatically flipped in RTL). |
| `PadStart(dp)` / `PadEnd(dp)` | Sets inline-start or inline-end padding and marks padding logical for RTL flipping. |

### Border Insets (`BorderPosition`)

When a node has a `Border`, how much it insets child content depends on `Border.Position`:

- **`BorderInside`** (default): `100%` of border width insets content (matches CSS `box-sizing: border-box`).
- **`BorderCenter`**: `50%` of border width insets content, `50%` extends outward.
- **`BorderOutside`**: `0%` insets content (stroke paints purely outside the box).

### Directionality (`Dir`), `Collapsed`, and `RelayoutBoundary`

- **`h.Dir(d ui.Dir)`**: Sets inline direction (`DirAuto` inherits from parent / OS `c.Env().RightToLeft`, `DirLTR`, `DirRTL`). In RTL, `Row` and `Wrap` lay out children right-to-left, `Grid` mirrors columns, `AlignStart`/`AlignEnd` flip horizontally, and logical padding swaps.
- **`h.Collapsed()`**: Removes the node from layout flow (`0×0` size, skipped by flex gaps and focus order) without destroying its retained state.
- **`h.RelayoutBoundary()`**: Marks a container as an incremental relayout root so dirty descendants inside it do not propagate layout invalidation above it. **Contract:** Only safe on containers whose outer size is independent of their descendants (fixed `Px` or parent-stretched `Fill`). Never put `RelayoutBoundary()` on an `Auto`/`Hug` container—suppressing upward invalidation leaves parent and sibling bounds stale when children change size.

---

## Sizing (`ui.Size`, Limits, and Aspect Ratio)

`ui.Size` is a pointer-free 8-byte packed value encoding a `SizeKind` and a `float32` parameter.

| Constructor / Constant | `SizeKind` | Meaning |
| :--- | :--- | :--- |
| `ui.Auto` (zero value) | `SizeAuto` | Container default: hugs content unless stretched by parent (`AlignStretch`). |
| `ui.Hug` | `SizeHug` | Explicitly shrinks to fit content (resists parent cross-axis `AlignStretch`). |
| `ui.Fill` | `SizeFill` (weight `1`) | Expands to fill available space along the axis (flex weight `1` in `Row`/`Col`/`Wrap`). |
| `ui.Flex(weight)` | `SizeFill` | Expands proportionally to `weight` among sibling `Fill`/`Flex` children (`<= 0` defaults to `1`). |
| `ui.Px(dp)` | `SizeFixed` | Exact length in DIPs. |
| `ui.Pct(frac)` | `SizePercent` | Fraction of parent's inner extent (`0.5` = 50% — **not** `50`). |

### Choosing `Auto` vs. `Hug` vs. `Fill` vs. `Flex(w)` vs. `Pct(f)`

| Mode | Follows Parent `AlignStretch`? | Splits Remaining Flex Space? | Behavior Inside Unconstrained / `.Scroll()` Axis | Typical Use |
| :--- | :--- | :--- | :--- | :--- |
| **`ui.Auto`** | **Yes** (stretches on cross axis if parent is `AlignStretch`) | No | Hugs content (`0` if empty leaf) | Default for containers, cards, buttons, and scrollable content columns. |
| **`ui.Hug`** | **No** (always shrinks to content) | No | Hugs content | Badges, chips, and inline pills that must never stretch even in an `AlignStretch` parent. |
| **`ui.Fill`** | — (fills axis) | **Yes** (weight `1`) | **Danger on scroll axis:** resolves to `1,000,000 DIP` (`scrollUnbounded`)! | Main pane in a `Row`/`Col`, full-size root (`Size(ui.Fill, ui.Fill)`), or cross-axis full width inside a vertical scroll. |
| **`ui.Flex(w)`** | — (fills proportionally) | **Yes** (weight `w`) | **Danger on scroll axis:** resolves to `1,000,000 DIP`! | Proportional split columns/rows (e.g., `Flex(1)` sidebar + `Flex(3)` editor). |
| **`ui.Pct(f)`** | No | No (fixed fraction `[0, 1]` of parent inner size) | **Danger on scroll axis:** fraction of `1,000,000 DIP`! | Responsive fractional widths/heights (`Pct(0.5)` = 50%, **not** `Pct(50)`). |

### Size Modifiers on `Handle`

```go
ui.Box(c).
	Size(ui.Px(320), ui.Auto).     // Sets both W and H (shorthands: .W(...), .H(...), .Fill())
	MinSize(ui.Px(200), ui.Px(80)). // Also .MinW(...), .MinH(...) — accepts Px or Pct
	MaxSize(ui.Pct(0.8), ui.Px(480)). // Also .MaxW(...), .MaxH(...) — accepts Px or Pct
	Aspect(16.0 / 9.0)             // width / height ratio (derives the unconstrained axis)
```

> **Note on `Pct`:** `ui.Pct` takes a **0..1 fraction** (`ui.Pct(0.5)` is 50%, `ui.Pct(1.0)` is 100%), not `0..100`.
> **Constraint conflict warnings:** In dev builds, setting `MaxW < MinW` or non-finite bounds emits a `constraint_conflict` warning and clamps `max = max(max, min)`.

---

## Flex Layout (`Row`, `Col`, and `Spacer`)

- **`ui.Row(c)`** lays out children horizontally along the main axis; **`ui.Col(c)`** lays out children vertically. You can also flip direction dynamically on any `Box` via `.Row()` or `.Col()`.
- **`ui.Spacer(c)`** is a convenience leaf preconfigured with `W(ui.Fill)` and `H(ui.Fill)` to push siblings apart.

```text
Row (main = horizontal ->, cross = vertical v)    Col (main = vertical v, cross = horizontal ->)
+--------------------------------------------+    +---------------+
|  [A]   [B]           [C]                   |    | [A]           |  Cross(AlignStart/Center/End/Stretch)
+--------------------------------------------+    | [B]           |
   <---- Justify(main) along horizontal ---->     | [C]           |
                                                  +---------------+

Spacer vs. Justify(AlignSpaceBetween) in a W(ui.Fill) Row:
  [Left] [Spacer] [Right1] [Right2]          -> pushes Right1+Right2 together to the end
  Justify(AlignSpaceBetween): [A]   [B]   [C] -> spreads equal gaps between every sibling
```

### Alignment and Spacing

| Method | Axis | Notes |
| :--- | :--- | :--- |
| `.Gap(dp)` / `.RowColGap(row, col)` | Between visible flow children | Collapsed and floating children never consume gap space. |
| `.Align(main, cross)` | Both | Sets main-axis distribution and cross-axis alignment simultaneously. |
| `.Justify(main)` | Main axis | `AlignStart`, `AlignCenter`, `AlignEnd`, `AlignSpaceBetween`, `AlignSpaceAround`, `AlignSpaceEvenly`. |
| `.Cross(cross)` | Cross axis | `AlignStart`, `AlignCenter`, `AlignEnd`, `AlignStretch`, `AlignBaseline`. |
| `.Center()` | Both | Shorthand for `.Align(ui.AlignCenter, ui.AlignCenter)`. |
| `.AlignSelf(a)` | Child cross axis | Overrides parent's `Cross` alignment for a single child. |

### Grow, Shrink, and Collapse Rules

- **Grow:** Children with `ui.Fill` (weight 1) or `ui.Flex(w)` along the main axis split remaining space proportionally, clamped by `Min`/`Max` bounds (iteratively redistributing when a child hits its limit).
- **Shrink (important difference from CSS!):** Unlike CSS Flexbox where `flex-shrink: 1` is the default, Etch defaults shrink weight to **`0`**—children keep their natural size unless you opt in with **`.Shrink(weight)`**.
  - **Automatic exception:** Horizontal [`ui.Text`](text-and-rich-text.md) nodes with truncation/ellipsis enabled (`.Ellipsis()`, `.Truncate(...)`, or `MaxLines > 0` with `Ellipsis != ""`) automatically default to shrink weight **`1`**, so truncated labels in a `Row` shrink smoothly instead of overflowing.
- **`Fill`/`Flex` 0px collapse trap:** Unlike CSS's automatic `min-width: auto`, a `ui.Fill` or `ui.Flex(w)` child starts at its declared `MinW`/`MinH` (`0` by default) and automatically inherits `shrink = flexWeight`. If fixed-size siblings consume all available space on the main axis, the `Fill`/`Flex` child **collapses to `0px`** unless you set `.MinW(...)` / `.MinH(...)`!

```go
ui.Row(c).W(ui.Fill).PadXY(16, 10).Gap(12).Cross(ui.AlignCenter).Body(func() {
	ui.Box(c).Size(ui.Px(32), ui.Px(32)).Radius(16).Bg(ui.Hex(0x6366F1))
	ui.Text(c, "A very long document title that ellipsizes gracefully").
		Ellipsis() // Auto-shrinks horizontally inside Row!
	ui.Spacer(c)
	ui.Box(c).PadXY(10, 6).Radius(6).Bg(ui.Hex(0x334155)).Body(func() {
		ui.Text(c, "Share").NoWrap()
	})
})
```

---

## Wrap Layout (`ui.Wrap`)

`ui.Wrap(c)` arranges children left-to-right (or right-to-left in RTL) and wraps onto new horizontal lines whenever the next child would exceed the container's inner width (or `MaxW` when hugging).

- **Gaps:** `.Gap(dp)` or `.RowColGap(rowGap, colGap)` controls vertical line spacing and horizontal item spacing independently.
- **Line & Cross Alignment:**
  - `.Justify(main)` distributes items along each line.
  - `.Cross(cross)` (and child `.AlignSelf`) aligns items vertically within each line, including `AlignBaseline`.
  - `.AlignContent(a)` distributes the wrapped lines vertically when the `Wrap` container has extra height (`AlignStart`, `AlignCenter`, `AlignEnd`, `AlignSpaceBetween`, `AlignSpaceAround`, `AlignSpaceEvenly`).
- **Flex on wrapped lines:** Children with `W(ui.Fill)` or `W(ui.Flex(w))` expand to fill leftover space on their respective wrapped line when the container width is constrained.

```go
ui.Wrap(c).W(ui.Fill).RowColGap(8, 6).Cross(ui.AlignCenter).Body(func() {
	for _, tag := range tags {
		ui.Box(c).PadXY(10, 4).Radius(999).Bg(ui.Hex(0x1E293B)).Body(func() {
			ui.Text(c, tag).FontSize(12).NoWrap()
		})
	}
})
```

---

## Grid Layout (`ui.Grid`)

`ui.Grid(c)` implements a 2D CSS-Grid-style track solver with explicit tracks, implicit auto-tracks, spanning cells, dense packing, and baseline alignment.

### Track Sizing Constructors (`ui.Track`)

| Constructor | Behavior |
| :--- | :--- |
| `ui.TrackAuto()` | Sizes to content and participates in free-space distribution. |
| `ui.TrackFixed(dp)` | Exact track size in DIPs. |
| `ui.TrackFr(fr)` | Fractional share of remaining grid space after fixed/intrinsic tracks. |
| `ui.TrackMinContent()` | Shrinks to the narrowest non-overflowing intrinsic content size. |
| `ui.TrackMaxContent()` | Expands to the widest natural content size without wrapping. |
| `ui.TrackFitContent(max)` | Sizes to content up to `max` DIPs. |
| `ui.TrackMinMax(min, max)` | Clamps track between `min` and `max` DIPs. |

### Grid Container & Child Modifiers

- **Container tracks:** `.GridCols(tracks...)`, `.GridRows(tracks...)`, `.GridAutoCols(t)`, `.GridAutoRows(t)`, `.Gap(dp)` / `.RowColGap(row, col)`.
- **Auto-placement flow (`.GridAutoFlow`):**
  - `ui.GridFlowRow` (default) — fills row by row.
  - `ui.GridFlowColumn` — fills column by column.
  - `ui.GridFlowRowDense` / `ui.GridFlowColumnDense` — backfills earlier empty holes left by multi-cell spans.
- **Child placement:**
  - `.GridPlacement(colStart, rowStart, colSpan, rowSpan)` — **1-based** start track indices (`0` = auto-placed; `1` = first column/row, matching CSS Grid). Spans default to `1`.
  - `.Span(cols, rows)` — Shorthand to set column/row span while keeping auto-placement (or existing start tracks).

```go
ui.Grid(c).W(ui.Fill).
	GridCols(ui.TrackFixed(220), ui.TrackFr(1), ui.TrackMinMax(180, 320)).
	GridAutoRows(ui.TrackAuto()).
	RowColGap(12, 16).
	Body(func() {
		ui.Box(c).Span(3, 1).H(ui.Px(48)).Bg(ui.Hex(0x1E293B)) // Full-width header
		ui.Box(c).Bg(ui.Hex(0x0F172A))                         // Col 1: 220px
		ui.Box(c).Bg(ui.Hex(0x111827))                         // Col 2: 1fr
		ui.Box(c).Bg(ui.Hex(0x0F172A))                         // Col 3: 180..320px
	})
```

---

## Absolute Positioning and Overlays (`ZStack`, `Float`, `Pos`, `Inset`)

### `ui.ZStack`

`ui.ZStack(c)` stacks all flow children on top of one another within the same box, sizing itself to the maximum child width/height when hugging, and aligning children via `.Align(horiz, vert)` / `.Center()` / child `.AlignSelf(...)`.

### Floating & Edge Insets

Any child inside *any* container (`Box`, `Row`, `Col`, `Grid`, `ZStack`) can be pulled out of normal flow so it does not affect sibling positions or parent hugging size:

- **`.Float()`**: Removes the node from normal flow and aligns it inside the parent using the parent's alignment (or child `.AlignSelf`).
- **`.Pos(x, y)`**: Implicitly sets `Float()` and pins the node's top-left corner to `(x, y)` DIPs inside the parent.
- **`.Inset(ui.Edge)`** / **`.InsetTop(dp)`** / **`.InsetRight(dp)`** / **`.InsetBottom(dp)`** / **`.InsetLeft(dp)`**: Implicitly sets `Float()` and anchors the specified edges to the parent's box (or to the **entire window viewport** when combined with `.Portal(...)`). Setting both opposite edges (e.g., `InsetLeft(12).InsetRight(12)`) stretches the node across the span between them.

```go
// Badge pinned 8 DIPs from the top-right corner of a card:
ui.Box(c).Size(ui.Px(240), ui.Px(140)).Radius(12).Bg(ui.Hex(0x1E293B)).Body(func() {
	ui.Text(c, "Primary Content").PadAll(16)
	ui.Box(c).InsetTop(8).InsetRight(8).PadXY(8, 3).Radius(999).Bg(ui.Hex(0x22C55E)).Body(func() {
		ui.Text(c, "LIVE").FontSize(11)
	})
})
```

### Observing Resolved Layout (`Handle.OnLayout`)

Attach `.OnLayout(func(bounds, visible geom.RectF))` to be notified whenever a node's resolved layout `bounds` or clipped `visible` rectangle changes (deduplicated per frame via `onLayoutMemo`). Multiple `OnLayout` calls on the same handle chain cleanly.

> **3-pass cycle limit (`layout_cycle`):** If an `OnLayout` callback mutates `ui.State` unconditionally, Etch reruns layout up to **3 passes per frame** and then aborts with a `layout_cycle` dev warning. Always guard state writes inside `OnLayout` against unchanged bounds (or use a hysteresis threshold like `ui.Responsive`'s `0.5 DIP`).

---

## Scroll Containers & Sticky Positioning

### Scrollport Constraints and Implicit Clipping

A scrollable container (`.Scroll(...)`) follows two critical layout rules:

- **Bounded container required:** Give the scroll container a constrained extent on its scroll axis (`H(ui.Px(...))`, `H(ui.Flex(1))` inside a `Fill()` parent, or `MaxH(...)`). An unconstrained `H(ui.Auto)` / `H(ui.Hug)` scroll container expands to hug its full content (`maxScroll == 0`), **never scrolls**, and disables `ui.For` deferred virtualization.
- **The `1e6` DIP scrollport trap:** Inside `.Scroll()`, children receive `scrollUnbounded = 1,000,000 DIP` as available space along the scroll axis. Placing `H(ui.Fill)`, `H(ui.Pct(...))`, or `ui.Spacer` inside a vertical `.Scroll()` blows content height up to **`1,000,000 DIP`**! Use `H(ui.Auto)` / `H(ui.Hug)` or fixed `Px` sizes along the scroll axis (`W(ui.Fill)` is fine on the *cross* axis of a vertical scroll).
- **Implicit clipping:** `.Scroll()` automatically clips descendants to its rectangular bounds (`ClipRect`) when `ClipMode == ClipNone`—you do **not** need `.Clip(ui.ClipRect)` alongside `.Scroll()`. Only add `.Clip(ui.ClipRounded)` when the scrollport has rounded corners.

## Sticky Positioning (`Handle.Sticky`)

`.Sticky(opts ui.StickyOpts)` pins a node (via `ui.StickyTop`, `StickyBottom`, `StickyLeft`, `StickyRight`, or multi-edge `ui.StickyOpts`) against the viewport edge of its nearest ancestor `.Scroll()` container while clamping it inside its immediate parent section—driven purely on L1 scroll offsets with zero L2 rebuilds. Wrap each section in its own `Col` and set a positive `.ZOrder(...)` on sticky headers.

See [Sticky Headers in Scroll and Pan](../motion-and-kit/scroll-and-pan.md#sticky-headers) for full constructors, multi-edge table pinning, and runnable examples.

---

## Intrinsic Sizing and Layout Caching

Every arena node owns a compact `measureCacheSlot` (`layout_cache.go` / `layout_intrinsic.go`):

- **Fast-path single-pass layout:** LTR `Row`/`Col` containers with `AlignStart` and fixed/leaf children skip intermediate scratch allocation completely.
- **Constraint-independent memoization:** When `measureNodeIndep` discovers a subtree's width or height does not depend on available parent space (for example, fixed-size boxes or `NoWrap` text), subsequent probes at different `availW`/`availH` reuse the cached dimensions in O(1) without descending into the subtree.
- **Width-fit text caching:** Wrapping text caches both its natural width and the probed available width; re-probing with any `availW` between `outW` and the cached `availW` hits the cache without re-shaping.
- **Use `.RelayoutBoundary()`** on large **fixed-size or parent-stretched (`Px`/`Fill`)** panes (such as a code editor or inspector sidebar) to stop dirty-layout propagation from re-measuring sibling panes. Never place it on `Auto`/`Hug` containers whose outer size depends on children.

---

## Custom Layout (`ui.Custom` and `CustomLayout`)

When Flex, Wrap, and Grid are not enough (e.g., radial menus, masonry grids, timeline Gantt tracks, node-graph canvases), implement `ui.CustomLayout` and mount it with `ui.Custom(c, myLayout)`:

```go
type CustomLayout interface {
	Measure(lc *LayoutCtx, avail Constraints) Size2D
	Arrange(lc *LayoutCtx, final Size2D)
}
```

During `Measure` and `Arrange`, `*ui.LayoutCtx` gives allocation-free indexed access to all non-collapsed, non-floating children:

- `lc.ChildCount() int`
- `lc.MeasureChild(i int, c ui.Constraints) ui.Size2D`
- `lc.PlaceChild(i int, x, y, w, h float32)` — positions child `i` in content-relative DIPs (padding/border insets are added automatically)
- `lc.VisibleRect() geom.RectF` — container's local clipped visible rect against ancestor scroll/clip boxes

```go
type DiagonalLayout struct{ Step float32 }

func (d DiagonalLayout) Measure(lc *ui.LayoutCtx, avail ui.Constraints) ui.Size2D {
	var maxW, maxH float32
	for i := range lc.ChildCount() {
		sz := lc.MeasureChild(i, ui.Constraints{MaxW: avail.MaxW, MaxH: avail.MaxH})
		off := float32(i) * d.Step
		maxW = max(maxW, off+sz.W)
		maxH = max(maxH, off+sz.H)
	}
	return ui.Size2D{W: maxW, H: maxH}
}

func (d DiagonalLayout) Arrange(lc *ui.LayoutCtx, final ui.Size2D) {
	for i := range lc.ChildCount() {
		sz := lc.MeasureChild(i, ui.Constraints{MaxW: final.W, MaxH: final.H})
		off := float32(i) * d.Step
		lc.PlaceChild(i, off, off, sz.W, sz.H)
	}
}

// Usage:
ui.Custom(c, DiagonalLayout{Step: 20}).Body(func() {
	Card(c, "One")
	Card(c, "Two")
	Card(c, "Three")
})
```

---

## Responsive Breakpoints (`c.Viewport` and `ui.Responsive`)

Etch supports both **window-level** and **container-level** responsive layouts:

### Window Queries on `*ui.Ctx`

Notice the distinction between **scope-subscribing** metrics and **root-only** environment reads:

- **Subscribes the active child `ui.Scope` or `ui.Boundary` automatically:**
  - **`c.Viewport() geom.RectF`** — Current window surface dimensions in DIPs.
  - **`c.Scale() float32`** — Current display DPI scale factor (e.g., `1.0`, `2.0`).
- **Root-only (does *not* subscribe clean child `ui.Scope`s):**
  - **`c.TextScale() float32`** — Effective OS accessibility text scale (`1.0` if `ViewOptions.RespectTextScale` is false).
  - **`c.HighContrast() bool`** — Whether OS high-contrast mode is active.
  - **`c.Env() ui.Env`** — Full desktop environment snapshot (`Dark`, `RightToLeft`, `Active`, `ShowsMaterial`, etc.).

> **Scope Invalidation Warning:** Changing `TextScale`, `HighContrast`, or any `c.Env()` field marks **only root scope 1** dirty (`onEnvChanged`). If a clean child `ui.Scope` calls `c.TextScale()`, `c.HighContrast()`, or `c.Env()` directly, that child scope is skipped and stays stale. Read those metrics at the root and pass derived values down via **`ui.Provide`** / **`ui.ProvideState`**, or wrap the subtree in **`ui.Boundary`** (see [Silent Stale-`ui.Scope` Trap](views-scopes-and-state.md#fine-grained-invalidation-scope-boundary-and-scopewhen)).

### Container Queries (`ui.Responsive`)

`ui.Responsive(c, func(c *ui.Ctx, w, h float32))` mounts a `Fill()` container that observes its own laid-out dimensions via `OnLayout` (with a `0.5 DIP` hysteresis threshold to avoid subpixel oscillation) and rebuilds its inner `Boundary` whenever the container crosses a breakpoint—ideal for split-pane widgets that adapt to their own pane width rather than the whole window:

```go
ui.Responsive(c, func(c *ui.Ctx, w, h float32) {
	if w < 640 {
		ui.Col(c).Fill().Gap(12).Body(func() {
			NavDrawer(c)
			MainContent(c)
		})
	} else {
		ui.Row(c).Fill().Gap(16).Body(func() {
			NavSidebar(c).W(ui.Px(240))
			MainContent(c).W(ui.Fill)
		})
	}
})
```

---

## Pull-Based Virtualization (`ui.Viewport`)

For massive datasets (100,000+ rows, database tables, log streams) where you do not even want to pass a Go slice of all items to [`ui.For`](views-scopes-and-state.md), use **`ui.Viewport`** (`viewport.go`):

```go
type ViewportSource interface {
	Count() int
	EstimateExtent(index int) float32
	Build(c *Ctx, index int)
}

// Optional fast-path interface for O(1) window indexing:
type UniformViewportSource interface {
	ViewportSource
	UniformExtent() float32
}
```

For uniform-height lists, `ui.FixedViewportSource(count, itemHeight, buildFn)` constructs a zero-boilerplate `UniformViewportSource` in one line:

```go
scroll := ui.UseScrollState(c)
src := ui.FixedViewportSource(1_000_000, 28, func(c *ui.Ctx, idx int) {
	ui.Row(c).W(ui.Fill).H(ui.Px(28)).PadXY(12, 0).Cross(ui.AlignCenter).Body(func() {
		ui.Text(c, fmt.Sprintf("Log line #%d", idx)).NoWrap()
	})
})

ui.Viewport(c, scroll, src, ui.ViewportOpts{
	Overscan:      240, // Extra DIPs realized above & below viewport
	UniformExtent: 28,
})
```

### How `ui.Viewport` Stays 120 Hz

1. **O(visible) arena nodes:** Only indices `[start, end)` inside the visible viewport plus overscan are materialized as live nodes, bracketed by prefix and suffix spacer boxes.
2. **Zero-rebuild scrolling within overscan:** While scrolling stays inside the realized overscan buffer, scrolling executes purely on L1 GPU transforms (`0` L2 rebuilds, `0` allocations).
3. **Scoped prefetch:** When scroll crosses the prefetch trigger margin (`25%` of effective overscan), L1 sends a `ViewportNeed` signal that marks **only the `Viewport`'s inner scope** dirty to shift the realized window.

### `ui.Viewport` vs. `ui.For` / `ui.ForUniform`

Choose carefully—`ui.Viewport` and `ui.For` have distinct performance and identity contracts:

| Dimension | `ui.Viewport` (`ViewportSource` / `UniformViewportSource`) | `ui.For` / `ui.ForUniform` |
| :--- | :--- | :--- |
| **Scroll direction** | **Vertical-only** (`ScrollVertical`), forces `Size(ui.Fill, ui.Fill)`. | Vertical or horizontal inside any bounded `.Scroll()` `Col`/`Row`. |
| **Item identity & updates** | Keyed by **integer index** with `dirty = false`. Mutating data at an already-visible index will **not** rebuild that row unless `ViewportOpts.KeyPrefix` changes or the row reads `ui.State`. | Keyed by **stable domain key** (`keyFn`); preserves focus, `UseState`, and animations across inserts/reorders. |
| **Variable-height scaling** | Non-uniform `ViewportSource` scans **all `N` items in O(N)** via `EstimateExtent(i)` on every overscan shift and does **not** feed back measured heights. | Backed by a **Fenwick prefix tree** with **O(log N)** indexing and incremental measured variable heights. |
| **Best for** | **100k–1M+ fixed-height rows** using `UniformViewportSource` / `ui.FixedViewportSource` (O(1) window calculation, zero slice allocation). | In-memory slices, **variable-height rows**, or lists with insertions, deletions, drag-reorder, and per-row state. |

---

## Common Pitfalls

1. **Passing `Pct(50)` instead of `Pct(0.5)`:** `ui.Pct` expects a fraction in `[0, 1]`. `ui.Pct(50)` asks for 5000% of the parent!
2. **Expecting flex children to shrink automatically (or `Fill` to preserve content width):** Unlike CSS, Etch defaults shrink to `0` (add `.Shrink(1)` to compress fixed/auto children), while `Fill`/`Flex` children start at `MinW = 0` and inherit `shrink = flexWeight`, collapsing to `0px` unless `.MinW`/`.MinH` is set.
3. **Putting `Fill`, `Pct`, or `Spacer` on the scroll axis inside `.Scroll()`:** Available scroll-axis extent is `1,000,000 DIP` (`scrollUnbounded`), so `H(ui.Fill)` inside a vertical scroll blows content height to `1,000,000 DIP`. Conversely, leaving the scroll container itself `H(ui.Auto)` makes it hug its children and never scroll.
4. **Using 0-based indices in `GridPlacement`:** `GridPlacement(colStart, rowStart, colSpan, rowSpan)` is **1-based** (`0` means auto-place, `1` is the first column/row).
5. **Putting `RelayoutBoundary()` on an `Auto`/`Hug` container:** `RelayoutBoundary()` stops upward layout invalidation; only use it on containers with fixed `Px` or parent-stretched `Fill` bounds.
6. **Using non-uniform `ui.Viewport` for 100k variable-height items:** Non-uniform `ViewportSource` scans all `N` estimates in O(N) on every overscan shift. Use `UniformViewportSource`/`FixedViewportSource` for huge fixed-height lists, or `ui.For` (O(log N) Fenwick tree) for variable heights.
7. **Forgetting `W(ui.Fill)` on a `Row` containing `ui.Spacer(c)`:** If a `Row` hugs its content width (`W(ui.Auto)`), there is no extra space for `Spacer` or `AlignSpaceBetween` to distribute—give the `Row` `W(ui.Fill)` or a fixed width.

---

## See Also

- [Views, Scopes, and State](views-scopes-and-state.md) — `ui.For` keyed virtualization and scope invalidation.
- [Flyouts and Portals](flyouts-and-portals.md) — `ui.Portal` viewport insets and `Handle.AnchorTo`.
- [Styling and Chrome](styling-and-chrome.md) — Borders, rounded corners, clipping, and RTL environment cascade.
- [Scroll and Pan](../motion-and-kit/scroll-and-pan.md) — `ScrollOpts`, `ScrollState`, snap points, and `OnPan`.
- [Kit Collections and Nav](../motion-and-kit/kit-collections-and-nav.md) — High-level `List`, `Table`, `Tree`, and `Split` panes in `kit`.
- [API Reference: `ui` Layout, Sizing, Grid & Viewport](../reference/etch-and-ui-api.md#layout-sizing-grid-sticky-portals--viewport) — Complete layout constructor and modifier signatures.
- [Notes App Tutorial (Step 3)](../getting-started/tutorial-notes-app.md#step-3-multi-pane-ui-lists-editors-motion-presence--flip-notesviewgo) — Multi-pane Flex, `SplitPane`, and `ScrollArea` layout in practice.
