+++
title = "Scroll, Pan, Sticky & Panes"
nav_title = "Scroll, Pan & Panes"
description = "GPU-bound inertial scrolling, scroll-linked channels, sticky headers, pointer pan gestures, and headless ScrollArea and SplitPane widgets."
badge = "L1 + L3"
+++

# Scroll, Pan, Sticky & Panes

Etch executes scrolling, overscroll rubber-banding, momentum edge capture, discrete wheel smoothing, and sticky clamping directly inside L1 [`ChannelBank`](./motion.md) — delivering 120 Hz scroll smoothness with **zero L2 rebuilds**. On top of those L1 primitives, `ui` provides pointer pan gestures (`Handle.OnPan`) and `kit/pane` provides headless `ScrollArea` (scrollbars) and `SplitPane` (resizable splitters).

```go [imports.go]
// Imports used on this page
import (
	"fmt"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)
```

## GPU-Bound Scrolling (`Handle.Scroll` & `ui.ScrollState`)

Attach `.Scroll(opts...)` to any container handle with a **bounded viewport size** to make it scrollable. `.Scroll()` **automatically clips** its children to the container's rect (`ui.ClipRect`) when no explicit clip mode is set — you only need `.Clip(ui.ClipRounded)` when pairing scrolling with `.Radius(...)` for rounded corners:

```go [scroll_list.go]
scroll := ui.UseScrollState(c)

ui.Col(c).
	Size(ui.Fill, ui.Px(320)). // Bounded height is required for vertical scrolling
	Radius(8).
	Clip(ui.ClipRounded). // Only needed for rounded corners; rectangular clip is automatic
	Scroll(ui.ScrollOpts{
		State: scroll,
		Axes:  ui.ScrollVertical,
	}).
	Body(func() {
		for i := range 100 {
			ui.Text(c, fmt.Sprintf("Row %d", i), ui.TextStyle{Size: 14}).PadAll(8)
		}
	})
```

::callout
+++
type = "warning"
title = "Two critical scrollport layout rules (ui/layout.go)"
+++
1. **Always bound the scroll container's size on its scroll axis.** A vertical `.Scroll()` with `H(ui.Auto)` or `H(ui.Hug)` (or inside an unbounded `Auto`/`Hug` parent) expands to hug all of its children (`h = contentH`), so `maxScroll == 0`, it **never scrolls**, and `ui.For` deferred virtualization is disabled. Give the scroll container a concrete height (`H(ui.Px(...))`, `H(ui.Flex(1))` / `H(ui.Fill)` inside a bounded parent, or `.MaxH(...)`).
2. **Never put `Fill`, `Pct`, or `ui.Spacer` on the scroll axis inside `.Scroll()` (the `1e6` DIP trap).** During layout, `.Scroll()` passes `scrollUnbounded = 1e6` DIPs as the available extent along its scroll axis. Placing `H(ui.Fill)`, `H(ui.Pct(...))`, or `ui.Spacer` inside a vertical `.Scroll()` (or `W(ui.Fill)` / `W(ui.Pct(...))` inside a horizontal `.Scroll()`) inflates the child — and the scrollable content extent — to **1,000,000 DIPs**. Size children along the scroll axis with `ui.Hug`, `ui.Auto`, or `ui.Px(...)`.
::

### Scroll Physics (`motion.ScrollSpec`)

Under the hood, each scroll axis is backed by a `motion.ScrollState` inside L1 `ChannelBank`:

- **Precise trackpad / touch gestures**: 1:1 direct tracking inside `[MinOffset, MaxOffset]`, hyperbolic rubber-band resistance beyond bounds (`OverscrollResist`, default `0.55`; automatic `OverscrollLimit` of `clamp(viewport * 0.30, 32, 180)` DIPs), and momentum edge capture that smoothly hands off velocity into the bounce-back spring.
- **Discrete mouse wheels**: Exponential approach smoothing (`1 - exp(-Friction * dt)`, default `Friction: 18.0`) that accumulates same-direction clicks and resets velocity on direction reversal.
- **Snap points**: Supports uniform intervals (`SnapIntervalX`/`SnapIntervalY`) or arbitrary sorted offsets (`SnapPointsX`/`SnapPointsY`) that engage automatically at gesture end, momentum end, or discrete wheel steps.
- **Reduced motion**: When `ReduceMotion` is active, discrete wheel smoothing and bounce/programmatic springs snap immediately to the clamped target.

### `ui.ScrollOpts` Fields

::param-field
+++
name = "State"
type = '*ui.ScrollState'
+++
External scroll controller (from `ui.UseScrollState(c)` or `ui.NewScrollState()`). Optional; omit for uncontrolled scrolling.
::

::param-field
+++
name = "Axes"
type = 'ui.ScrollAxes'
default = "ScrollVertical"
+++
`ScrollVertical` (default when `0`), `ScrollHorizontal`, `ScrollBoth`, or `ScrollNone`.
::

::param-field
+++
name = "Friction"
type = 'float64'
default = "18.0"
+++
Discrete wheel exponential approach rate in `1/s`.
::

::param-field
+++
name = "BounceStiffness / BounceDamping"
type = 'float64'
default = "280 / 34"
+++
Overscroll/snap return spring parameters.
::

::param-field
+++
name = "Spring"
type = 'ui.SpringSpec'
+++
Full spring override (when `Stiffness > 0`, overrides `BounceStiffness`/`BounceDamping` and also sets default spring for animated `ScrollIntoView`).
::

::param-field
+++
name = "OverscrollResist"
type = 'float64'
default = "0.55"
+++
Rubber-band compression factor.
::

::param-field
+++
name = "OverscrollLimit"
type = 'float64'
default = "0 (auto)"
+++
Maximum overscroll excursion in DIPs (`0` = automatic `clamp(viewport*0.30, 32, 180)`).
::

::param-field
+++
name = "SnapIntervalX / SnapIntervalY"
type = 'float32'
+++
Uniform snap grid interval in DIPs per axis.
::

::param-field
+++
name = "SnapPointsX / SnapPointsY"
type = '[]float32'
+++
Explicit snap target offsets in DIPs per axis (takes precedence over interval when non-empty).
::

::param-field
+++
name = "OnOffset"
type = 'func(x, y float32)'
+++
Callback invoked when scroll offset changes.
::

### Controlling Scroll Programmatically (`*ui.ScrollState`)

`ui.ScrollState` is safe to call from event handlers or background goroutines; commands issued before the container's first layout pass are queued and applied automatically once bounds are measured.

| Method | Description |
| --- | --- |
| `ui.NewScrollState()` / `ui.UseScrollState(c)` | Allocates or retains a scroll controller (automatically releases its L1 channels on unmount). |
| `s.ScrollTo(x, y float32)` | Immediately jumps to clamped `(x, y)` in DIPs. |
| `s.AnimateTo(x, y float32, opts ...SpringSpec)` | Smoothly springs to clamped `(x, y)` using `opts[0]` or the container's default spring. |
| `s.ScrollBy(dx, dy float32)` | Relative jump by `(dx, dy)` DIPs. |
| `s.ApplyScroll(dx, dy float32, phase input.ScrollPhase, precise bool)` | Feeds a synthetic scroll delta through the container's physics pipeline. |
| `s.Offset() (x, y float32)` | Reads the latest live L1 scroll offset in DIPs. |
| `s.ContentSize() (w, h float32)` | Last measured scrollable content extent in DIPs. |
| `s.ViewportSize() (w, h float32)` | Last measured visible viewport extent in DIPs. |
| `s.OffsetX(c)` / `s.OffsetY(c)` | Returns a live L1 `ui.Float` of the scroll offset (drives parallax/headers with **zero L2 rebuilds**). |
| `s.ProgressX(c)` / `s.ProgressY(c)` | Returns a live L1 `ui.Float` clamped to `[0..1]` (`offset / maxOffset`, zero L2 rebuilds). |

### Scroll-Linked Animations (Zero L2 Rebuilds)

Because `OffsetY(c)` and `ProgressY(c)` return L1 `ui.Float` channels, you can drive progress bars, collapsing headers, or parallax banners directly in L1:

```go [scroll_progress.go]
scroll := ui.UseScrollState(c)
prog := scroll.ProgressY(c)
headerShadowOpacity := scroll.OffsetY(c).Smoothstep(c, 0, 24)

// Reading progress bar pinned at top:
ui.Box(c).H(ui.Px(3)).W(ui.Fill).Bg(ui.Hex(0x3B82F6)).
    TransformOrigin(0, 0.5).
    BindScaleX(prog)
```

### Programmatic `ScrollIntoView`

Both `*ui.Ref` and `*ui.View` support scrolling any descendant into view across nested scroll containers (stopping at portal boundaries):

```go [scroll_into_view.go]
targetRef.ScrollIntoView(ui.ScrollIntoOpts{
    Margin:  ui.PadAll(12),
    Animate: true,
    Spring:  ui.SpringSnappy().ForDIP(),
})
```

Calling `targetRef.ScrollIntoView()` with no arguments scrolls immediately with zero margin.

## Sticky Headers

This is the canonical guide for **`Handle.Sticky`** and **`ui.StickyOpts`**. Attach `.Sticky(opts)` to any descendant inside a `.Scroll(...)` container to pin it to one or more viewport edges purely in L1 (with **zero L2 rebuilds** while scrolling).

### Convenience Constructors & `ui.StickyOpts`

| Constructor / Field | Description |
| --- | --- |
| `ui.StickyTop(dp)` | Pins to top edge of enclosing scroll viewport with `dp` inset (`PinTop: true, Top: dp`). |
| `ui.StickyBottom(dp)` | Pins to bottom edge (`PinBottom: true, Bottom: dp`). |
| `ui.StickyLeft(dp)` | Pins to left edge (`PinLeft: true, Left: dp`). |
| `ui.StickyRight(dp)` | Pins to right edge (`PinRight: true, Right: dp`). |
| `ui.StickyOpts` | Combine fields (`PinTop`, `Top`, `PinBottom`, `Bottom`, `PinLeft`, `Left`, `PinRight`, `Right`) to pin on both axes (e.g. a frozen top-left table corner cell). If opposing pins are both set on one axis, `PinTop` takes precedence over `PinBottom` and `PinLeft` takes precedence over `PinRight`. |

**Section clamping**: Just like CSS `position: sticky`, a sticky node is automatically clamped within its direct parent container's bounds! When the parent section scrolls off screen, the sticky header pushes cleanly out of view with its section. If the sticky node is a direct child of the scroll container itself, it stays pinned across the entire scrollable extent.

```go [sticky_sections.go]
ui.Col(c).Size(ui.Fill, ui.Px(400)).Scroll().Body(func() {
	for _, section := range sections {
		ui.Col(c).W(ui.Fill).Body(func() {
			// Stays pinned at top while this section is in view, then scrolls away with it
			ui.Row(c).W(ui.Fill).PadXY(12, 6).
				Bg(ui.Hex(0x0F172A)).
				Sticky(ui.StickyTop(0)).
				ZOrder(10).
				Body(func() {
					ui.Text(c, section.Title, ui.TextStyle{Size: 12, Weight: 600})
				})
			for _, row := range section.Rows {
				renderRow(c, row)
			}
		})
	}
})
```

## Drag-to-Pan Gestures (`Handle.OnPan`)

`Handle.OnPan(opts ui.PanOpts)` provides pointer-captured drag gestures with configurable slop threshold, EMA-smoothed release velocity, automatic cursor switching (`CursorGrab` -> `CursorGrabbing`), and click fallback when the pointer releases before crossing the slop threshold.

### `ui.PanOpts` Fields

::param-field
+++
name = "Button"
type = 'int'
default = "0"
+++
Mouse button index (`0` = primary left button).
::

::param-field
+++
name = "Slop"
type = 'float32'
default = "4"
+++
Movement threshold in DIPs before `PanStart` fires. `0` defaults to `4` DIPs; set `< 0` (e.g. `-1`) for immediate drag start on first move (used by `kit/control.ColorPicker`).
::

::param-field
+++
name = "Disabled"
type = 'bool'
default = "false"
+++
Disables panning (also inherits `ui.EnvDisabled` automatically).
::

::param-field
+++
name = "Cursor"
type = 'input.Cursor'
default = "input.CursorGrab"
+++
Idle cursor shown when hovering the pannable region.
::

::param-field
+++
name = "DragCursor"
type = 'input.Cursor'
default = "input.CursorGrabbing"
+++
Active drag cursor shown while panning.
::

::param-field
+++
name = "OnPan"
type = 'func(*ui.PanEvent)'
+++
Fires for `PanStart`, `PanMove`, `PanEnd`, and `PanCancel`.
::

::param-field
+++
name = "OnClick"
type = 'func(*ui.InputEvent)'
+++
Fires on release if pointer never crossed `Slop` (clean click-vs-drag disambiguation).
::

::param-field
+++
name = "OnHover"
type = 'func(bool)'
+++
Optional hover callback.
::

### `ui.PanEvent` Fields

| Field | Type | Description |
| --- | --- | --- |
| `Phase` | `ui.PanPhase` | `PanStart`, `PanMove`, `PanEnd`, or `PanCancel`. |
| `WindowX`, `WindowY` | `float32` | Current pointer position in window DIPs. |
| `StartX`, `StartY` | `float32` | Pointer-down origin in window DIPs. |
| `DX`, `DY` | `float32` | Cumulative displacement (`Window - Start`) in DIPs. |
| `StepX`, `StepY` | `float32` | Incremental delta since previous event (on `PanStart`, equals `(DX, DY)`). |
| `VelX`, `VelY` | `float32` | Exponentially smoothed velocity (`0.55*prev + 0.45*inst`) in DIPs/second. |
| `Button` | `int` | Pointer button index. |
| `Mods` | `input.Modifiers` | Active keyboard modifiers (e.g. `ModShift`, `ModCtrl`, `ModSuper`). |
| `Timestamp` | `time.Duration` | Monotonic event timestamp. |

### Example: Zero-Rebuild Pan & Zoom Canvas

Combine `Handle.OnPan` with `ui.UseSpringState` (or `ui.StateFloat`) to pan and zoom a canvas at 120 Hz without L2 rebuilds during drags:

```go [pan_zoom_canvas.go]
func PanZoomCanvas(c *ui.Ctx, content func()) ui.Handle {
    panX := ui.UseSpringState(c, 0, ui.SpringSnappy().ForDIP())
    panY := ui.UseSpringState(c, 0, ui.SpringSnappy().ForDIP())
    zoom := ui.UseSpringState(c, 1, ui.SpringSnappy())

    return ui.Box(c).
        Fill().
        Clip(ui.ClipRect).
        OnPan(ui.PanOpts{
            Slop: 3,
            OnPan: func(ev *ui.PanEvent) {
                switch ev.Phase {
                case ui.PanMove:
                    panX.Set(panX.Value() + ev.StepX)
                    panY.Set(panY.Value() + ev.StepY)
                case ui.PanEnd:
                    // Optional inertial coast using release velocity:
                    panX.AnimateTo(panX.Value() + ev.VelX*0.12)
                    panY.AnimateTo(panY.Value() + ev.VelY*0.12)
                }
            },
        }).
        Input(ui.Input{
            OnScroll: func(ev *ui.InputEvent) {
                if ev.Mods&(input.ModCtrl|input.ModSuper) != 0 {
                    next := min(max(zoom.Target()*(1-ev.DY*0.002), 0.25), 4.0)
                    zoom.AnimateTo(next)
                    ev.StopPropagation()
                }
            },
        }).
        Body(func() {
            ui.Box(c).
                TransformOrigin(0, 0).
                BindTranslate(panX.Float(c), panY.Float(c)).
                BindScale(zoom.Float(c)).
                Body(content)
        })
}
```

## `kit/pane`: Headless `ScrollArea` & `SplitPane`

Package `github.com/ekesti/etch/kit/pane` builds two essential desktop layout primitives on top of `ui.ScrollState`, `ui.Float`, and [`kit/focus`](./kit-overlays-and-focus.md).

### `pane.ScrollArea`

```go
func ScrollArea(
    c *ui.Ctx,
    scroll *ui.ScrollState,
    renderContent func(c *ui.Ctx),
    opts ...ScrollAreaOpts,
) ui.Handle
```

`ScrollArea` wraps `renderContent` in a clipped, GPU-scrollable viewport (`RoleScroll`) overlaid with vertical and/or horizontal scrollbar tracks and draggable thumbs whose positions bind directly to `scroll.ProgressY(c)` / `scroll.ProgressX(c)` via `BindTranslateY` / `BindTranslateX` — so wheel scrolling moves the thumb smoothly in L1 with **zero L2 rebuilds**. Clicking the track jumps directly to that offset, dragging the thumb captures pointer input, and RTL layouts automatically move the vertical scrollbar to the left edge.

#### `pane.ScrollAreaOpts` & `pane.ScrollbarStyle`

| Option | Type | Default / Behavior |
| --- | --- | --- |
| `Axes` | `ui.ScrollAxes` | Scroll axes (`ScrollVertical` default). |
| `Dir` | `ui.Dir` | Explicit LTR/RTL override (`DirAuto` follows `c.Env().RightToLeft`). |
| `MinThumbSize` | `float32` | Minimum thumb length in DIPs (default `24`). |
| `ScrollbarSize` | `float32` | Track thickness in DIPs (default `8`, or derived from `Scrollbar.Thickness`/`HoverThickness`). |
| `ScrollOpts` | `ui.ScrollOpts` | Physics, snap points, and `OnOffset` forwarded to `Handle.Scroll`. |
| `Scrollbar` | `pane.ScrollbarStyle` | Built-in styled scrollbar config: set `Enabled: true` to use the built-in overlay renderer when `RenderVBar`/`RenderHBar` are nil. Supports `ThumbColor`, `HoverColor`, `TrackColor`, `Thickness` (`6`), `HoverThickness`, `Inset` (`2`), `EndInset`, `Radius`, `AutoHide`, `IdleDelay` (`800ms`), `FadeDuration` (`200ms`), and `ReserveGutter` (adds content padding so bars never overlap text). |
| `Label`, `Description`, `TestID` | `string` | Accessibility metadata on the `RoleScroll` viewport. |
| `RenderVBar`, `RenderHBar` | `func(*ui.Ctx, ScrollbarParts)` | Custom headless scrollbar renderers receiving `ScrollbarParts` (`Orientation`, `Track`, `Thumb`, `Progress`, `Opacity`, `ThumbSize`, `ThumbOffset`, `MaxOffset`, `Visible`, `Dragging`, `Hovered`, `Active`). |

#### Example: Auto-Hiding Built-In Scrollbar & Custom Scrollbar

::code-group

```go [builtin_overlay.go]
// 1. Built-in auto-hiding macOS-style overlay scrollbar:
scroll := ui.UseScrollState(c)
pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
    renderDocument(c)
}, pane.ScrollAreaOpts{
    Axes:  ui.ScrollVertical,
    Label: "Document",
    Scrollbar: pane.ScrollbarStyle{
        Enabled:        true,
        AutoHide:       true,
        Thickness:      6,
        HoverThickness: 8,
        ReserveGutter:  false,
    },
}).Fill()
```

```go [custom_headless.go]
// 2. Custom headless scrollbar using ScrollbarParts:
scroll := ui.UseScrollState(c)
pane.ScrollArea(c, scroll, renderDocument, pane.ScrollAreaOpts{
    Scrollbar: pane.ScrollbarStyle{AutoHide: true, ReserveGutter: true},
    RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
        if !bar.Visible {
            return
        }
        bar.Track.Bg(ui.RGBA(1, 1, 1, 0.04))
        col := ui.RGBA(1, 1, 1, 0.25)
        if bar.Hovered || bar.Dragging {
            col = ui.RGBA(1, 1, 1, 0.55)
        }
        bar.Thumb.PadXY(2, 0).Body(func() {
            ui.Box(c).Fill().Radius(3).Bg(col)
        })
    },
}).Fill()
```

::

### `pane.SplitPane`

```go
func SplitPane(
    c *ui.Ctx,
    ratio *ui.State[float32],
    renderFirst func(c *ui.Ctx, h ui.Handle),
    renderSecond func(c *ui.Ctx, h ui.Handle),
    renderSash func(c *ui.Ctx, h ui.Handle, st SashState),
    opts ...SplitPaneOpts,
) ui.Handle
```

`SplitPane` builds a two-pane resizable split container (horizontal `Row` by default, or vertical `Col` when `Orientation: focus.Vertical`) with a focusable, pointer- and keyboard-driven `RoleSplitter` sash.

#### `pane.SplitPaneOpts` Fields

| Field | Type | Default / Behavior |
| --- | --- | --- |
| `Orientation` | `focus.Orientation` | `focus.Horizontal` (left/right panes, default) or `focus.Vertical` (top/bottom panes). |
| `MinFirst`, `MinSecond` | `float32` | Minimum pixel/DIP size for first/second pane (converted to ratio bounds against live measured extent). |
| `MinRatio`, `MaxRatio` | `float32` | Ratio clamps in `[0..1]` (default `0..1`). |
| `SashSize` | `float32` | Divider thickness in DIPs (default `6`). |
| `Step`, `LargeStep` | `float32` | Keyboard arrow step (`0.02` = 2%) and `Shift+Arrow` step (`0.10` = 10%). |
| `DefaultRatio` | `float32` | Fallback initial ratio (default `0.5`) and double-click reset target when `> 0`. |
| `Collapsible` | `bool` | Allows collapsing the first pane to `0` (and restoring `savedRatio`) via `Enter` or AT `AccessCollapse`/`AccessExpand`. |
| `Disabled` | `bool` | Locks sash drag and keyboard resizing. |
| `Label`, `Description`, `TestID` | `string` | Accessibility metadata on the `RoleSplitter` sash. |
| `OnChange` | `func(float32)` | Called continuously as ratio changes. |
| `OnDragEnd` | `func(float32)` | Called once when pointer drag finishes. |

#### `pane.SashState` & Keyboard / Accessibility Behavior

`renderSash` receives `SashState{Ratio, Dragging, Hovered, Focused, Collapsed, Index}`.

| Input | Behavior |
| --- | --- |
| Pointer drag | Captures pointer, shows `CursorResizeEW` / `CursorResizeNS`, updates ratio clamped to min/max bounds. |
| Double-click sash | Resets ratio to `DefaultRatio` (when `DefaultRatio > 0`). |
| :kbd[ArrowLeft] / :kbd[ArrowRight] (or :kbd[ArrowUp] / :kbd[ArrowDown] when vertical) | Adjusts ratio by `Step` (hold :kbd[Shift] for `LargeStep`). |
| :kbd[Home] / :kbd[End] | Jumps to minimum / maximum allowed ratio. |
| :kbd[Enter] | Toggles collapse of first pane when `Collapsible: true`. |
| Assistive Technology | Exposes `RoleSplitter`, `Min`/`Max`/`Now`/`Step` in `0..100` percent, and `ActionIncrement`, `ActionDecrement`, `ActionSetValue` (accepts `"35"` or `"35%"`), plus `ActionExpand`/`ActionCollapse` when `Collapsible`. |

#### Example: Resizable Sidebar & Editor Split

```go [split_pane.go]
ratio := ui.UseState(c, float32(0.25))

pane.SplitPane(c, ratio,
    func(c *ui.Ctx, h ui.Handle) {
        h.Bg(ui.Hex(0x0F172A)).Body(func() { renderSidebar(c) })
    },
    func(c *ui.Ctx, h ui.Handle) {
        h.Bg(ui.Hex(0x111827)).Body(func() { renderEditor(c) })
    },
    func(c *ui.Ctx, h ui.Handle, st pane.SashState) {
        col := ui.Hex(0x1E293B)
        if st.Dragging || st.Hovered || st.Focused {
            col = ui.Hex(0x3B82F6)
        }
        h.Bg(col)
    },
    pane.SplitPaneOpts{
        MinFirst:     180,
        MinSecond:    320,
        DefaultRatio: 0.25,
        Collapsible:  true,
        Label:        "Resize sidebar",
    },
).Fill()
```

## Common Pitfalls & Production Checklist

| Pitfall / Boundary | What Happens in Etch | Recommended Pattern |
| --- | --- | --- |
| **`ScrollState` vs `*ui.Ref` goroutine safety** | `*ui.ScrollState` (`Offset`, `ContentSize`, `ViewportSize`, `ScrollTo`, `AnimateTo`, `ScrollBy`, `ApplyScroll`) is mutex-protected and **goroutine-safe**. However, `OffsetX(c)`/`OffsetY(c)`/`ProgressX(c)`/`ProgressY(c)` require an active build `*ui.Ctx` (UI thread only), and **`*ui.Ref.ScrollIntoView(...)` is strictly UI-thread-only** (`ui/ref.go`) — calling it from a background goroutine is a data race. | Call `ScrollState.ScrollTo`/`AnimateTo` directly from any goroutine, or marshal `ref.ScrollIntoView(...)` onto the UI thread via `view.Post(...)`. |
| **`Handle.Sticky` inside `ClipRounded` & `ZOrder`** | A scroll container's `.Clip(ui.ClipRounded)` clips sticky headers cleanly to the rounded viewport corners, while an intermediate section `.Clip(...)` moves with the section. Without a positive `.ZOrder(...)` and opaque `.Bg(...)`, scrolling siblings can paint over the sticky header. Also, sticky ancestor lookup stops at `ui.Portal` boundaries. | Put `.Clip(ui.ClipRounded)` on the `.Scroll()` container (not inner sticky sections), and always give sticky headers an opaque `.Bg(...)` and positive `.ZOrder(...)` (e.g. `10`). |
| **`ui.Viewport` vs `ui.For` for large lists** | `ui.Viewport` is **vertical-only** (`ScrollVertical`), forces `Size(Fill, Fill)`, keys items by index with `dirty=false` (in-place mutations at visible indices do not rebuild unless `ViewportOpts.KeyPrefix` bumps or rows read `ui.State`), and **non-uniform `ViewportSource` scans all `N` items in `O(N)`** on every overscan shift without measured-height feedback. | Use **`ui.Viewport` + `ui.FixedViewportSource` / `UniformViewportSource`** for 100k–1M+ fixed-height rows (`O(1)` windowing). Use **`ui.For`** inside a bounded `.Scroll()` (Fenwick tree, `O(log N)` measured heights, keyed identity) for variable-height slices. |
| **Unbounded `.Scroll()` or `1e6` DIP children** | `H(ui.Auto)` scroll containers hug their content (`maxScroll == 0`, never scroll, and disable `ui.For` deferred virtualization); `H(ui.Fill)`/`H(ui.Pct)`/`ui.Spacer` inside a vertical `.Scroll()` blow up to `1,000,000 DIP`. | Bound every `.Scroll()` axis explicitly (`Px`, `Flex(1)`/`Fill` inside a bounded parent, or `MaxH`) and size scroll-axis children with `Hug`, `Auto`, or `Px`. |

::callout
+++
type = "important"
title = "Production Checklist"
+++
- **Audit scrollports with `go tool etch ctl audit layout`:** Detects `parent_overflow`, `clipped_empty`, and accidental `1e6` DIP explosions inside `.Scroll()`.
- **Prefer `pane.ScrollArea` over manual scrollbars:** `ScrollArea` binds thumb positions directly to `scroll.ProgressY(c)` / `ProgressX(c)` in L1 with zero L2 rebuilds during wheel or trackpad scrolling.
- **Keep `OnOffset` lightweight:** `ScrollOpts.OnOffset` fires as offsets change; avoid mutating root `ui.State` inside `OnOffset` on every tick — prefer L1 `scroll.OffsetY(c)` / `ProgressY(c)` expressions for scroll-linked visual effects.
::

## See Also

- [Motion & ChannelBank](./motion.md) — L1 `ui.Float` channels and spring specs
- [Collections & Navigation](./kit-collections-and-nav.md) — Pairing `ui.ScrollState` with virtualized `Listbox`, `Table`, and `TreeView`
- [Layout](../core/layout.md) — `ui.Viewport` pull-based virtualization and container sizing
- [Input, Focus & Drag-and-Drop](../core/input-focus-and-dnd.md) — Pointer capture and event propagation
- [API Reference: `kit/pane`](../../reference/kit-api.md) & [`ui` Scroll & Pan](../../reference/etch-and-ui-api.md) — Complete signatures for `ScrollState`, `ScrollArea`, and `SplitPane`
