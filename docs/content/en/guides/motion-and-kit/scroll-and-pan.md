+++
title = "Scroll, Pan, Sticky & Panes"
nav_title = "Scroll, Pan & Panes"
description = "GPU-bound inertial scrolling, scroll-linked channels, sticky headers, pointer pan gestures, and headless ScrollArea and SplitPane widgets."
badge = "L1 + L3"
+++

# Scroll, Pan, Sticky & Panes

Scrolling, rubber-band overscroll, momentum edge capture, discrete wheel smoothing, and sticky clamping run directly inside L1 [`ChannelBank`](./motion.md) with :hl[zero L2 rebuilds]{color="green" variant="soft"}. Package `ui` adds `Handle.OnPan` drag gestures, and `kit/pane` supplies headless `ScrollArea` and `SplitPane` (see [L3 Kit Overview](./kit-overview.md)).

```go [imports.go]
import (
	"fmt"

	"ekesti.dev/etch/kit/focus"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)
```

## Scroll Geometry, Sticky Clamping & Rubber-Band Physics

::blueprint
+++
label = "Scroll container geometry showing bounded ViewportSize, ContentSize, rubber-band OverscrollLimit clamped to 32..180 DIPs, a StickyTop header clamped inside its section parent, and the 1e6 DIP unbounded scroll axis."
grid = [56, 18.2]
parts = [
  { id = "over_top", kind = "region", at = [6, 1.4], size = [22, 2.2], label = "overscroll (rubber-band)", accent = true },
  { id = "vp", kind = "region", at = [6, 3.8], size = [22, 9.6], label = "viewport (ClipRect / ClipRounded)" },
  { id = "sticky", at = [7.2, 4.7], size = [19.6, 2.1], label = "StickyTop(0) · ZOrder(10)", accent = true },
  { id = "sec", kind = "region", at = [7.2, 7.1], size = [19.6, 5.6], label = "section bounds" },
  { id = "row1", at = [8.2, 8.2], size = [17.6, 1.7], label = "Row (Hug / Px)", fill = "dots" },
  { id = "row2", at = [8.2, 10.3], size = [17.6, 1.7], label = "Row (Hug / Px)", fill = "dots" },
  { id = "over_bot", kind = "region", at = [6, 13.7], size = [22, 2.5], label = "ContentSize below fold", fill = "hatch" },
  { id = "phys", at = [33, 2], size = [22, 4.2], label = "motion.ScrollState", note = "wheel decay 10.0/s · spring 280/34", accent = true },
  { id = "chan", at = [33, 7.5], size = [22, 3.6], label = "OffsetY / ProgressY", note = "live ui.Float (zero L2 rebuild)" },
  { id = "trap", at = [33, 12.6], size = [22, 3.6], label = "scrollUnbounded = 1e6", note = "never put Fill / Pct / Spacer here", fill = "hatch" },
]
wires = [
  { from = "phys.w", to = "vp.e:0.2", label = "1:1 + bounce", style = "signal" },
  { from = "vp.e:0.55", to = "chan.w", style = "signal" },
  { from = "trap.w", to = "over_bot.e", style = "dashed" },
]
dims = [
  { from = [6, 1.4], to = [6, 3.6], label = "limit", offset = -1.2, accent = true },
  { from = [6, 3.8], to = [6, 13.4], label = "ViewportSize", offset = -1.2 },
  { from = [6, 16.2], to = [28, 16.2], label = "clamped [MinOffset, MaxOffset]", offset = 0.8 },
]
+++
::

## GPU-Bound Scrolling (`Handle.Scroll` & `ui.ScrollState`)

`.Scroll()` automatically clips children with `ui.ClipRect` unless an explicit clip mode is set (add `.Clip(ui.ClipRounded)` only when pairing with `.Radius(...)`).

```go [scroll_list.go]
scroll := ui.Use[ui.ScrollState](c)

ui.Col(c).
	Size(ui.Fill, ui.Px(320)). // Bounded height required for vertical scrolling
	Radius(8).
	Clip(ui.ClipRounded).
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
title = "Two scrollport layout rules (ui/layout.go)"
+++
1. **Bound the scroll axis.** A vertical `.Scroll()` with `H(ui.Auto)` / `H(ui.Hug)` expands to hug all children (`maxScroll == 0`), never scrolls, and disables `ui.For` virtualization. Use `Px`, `Flex(1)`/`Fill` inside a bounded parent, or `MaxH`.
2. **Never place `Fill`, `Pct`, or `ui.Spacer` along the scroll axis (:hl[`1e6` DIP trap]{color="red" variant="soft"}).** `.Scroll()` passes `scrollUnbounded = 1e6` DIPs on its scroll axis, inflating those children to 1,000,000 DIPs. Size scroll-axis children with `Hug`, `Auto`, or `Px`.
::

- **Trackpad / touch**: 1:1 tracking inside `[MinOffset, MaxOffset]`, hyperbolic rubber-band resistance (`OverscrollResist: 0.55`, auto `OverscrollLimit = clamp(viewport * 0.30, 32, 180)` DIPs), and momentum edge capture into the bounce spring.
- **Discrete wheel**: Exponential smoothing (`defaultWheelFriction = 10.0` `1/s`, i.e. `1/100ms`), accumulating same-direction clicks and resetting on reversal.
- **Reduce motion**: Wheel smoothing, bounce, and programmatic springs snap straight to the clamped target.

### `ui.ScrollOpts`

::param-field
+++
name = "State"
type = '*ui.ScrollState'
+++
External zero-value embeddable controller (e.g. `ui.Use[ui.ScrollState](c)`, `&ui.ScrollState{}`, or an embedded struct field). Omit for uncontrolled scrolling.
::

::param-field
+++
name = "Axes"
type = 'ui.ScrollAxes'
default = "ScrollVertical"
+++
`ScrollVertical`, `ScrollHorizontal`, `ScrollBoth`, or `ScrollNone`.
::

::param-field
+++
name = "Friction"
type = 'float64'
default = "10.0"
+++
Discrete wheel decay rate in `1/s` (`1 / 100ms`, `motion/scroll.go`).
::

::param-field
+++
name = "BounceStiffness / BounceDamping"
type = 'float64'
default = "280 / 34"
+++
Overscroll and snap return spring parameters.
::

::param-field
+++
name = "Spring"
type = 'ui.SpringSpec'
+++
Overrides `BounceStiffness`/`BounceDamping` when `Stiffness > 0` and sets default spring for animated `ScrollIntoView`.
::

::param-field
+++
name = "OverscrollResist"
type = 'float64'
default = "0.55"
+++
Rubber-band compression coefficient.
::

::param-field
+++
name = "OverscrollLimit"
type = 'float64'
default = "0 (auto)"
+++
Max overscroll DIPs (`0` = `clamp(viewport * 0.30, 32, 180)`).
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
Explicit sorted snap target offsets (takes precedence over interval).
::

::param-field
+++
name = "OnOffset"
type = 'func(x, y float32)'
+++
Invoked when scroll offset changes. Avoid mutating root `ui.State` inside; prefer L1 `OffsetY(c)` / `ProgressY(c)`.
::

### `*ui.ScrollState` & Scroll-Linked Channels

`*ui.ScrollState` mutation and query methods are mutex-protected and **goroutine-safe** (commands before first layout are queued). `OffsetX/Y(c)` and `ProgressX/Y(c)` require an active UI-thread `*ui.Ctx`.

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `ui.Use[ui.ScrollState](c)` / `&ui.ScrollState{}` | zero-value embeddable | Embed directly in a struct, allocate with `&ui.ScrollState{}`, or retain inline via `ui.Use[ui.ScrollState](c)` (auto-releases L1 channels on unmount) |
| `s.ScrollTo` | `func(x, y float32)` | Jumps to clamped `(x, y)` DIPs |
| `s.AnimateTo` | `func(x, y float32, opts ...SpringSpec)` | Springs to clamped `(x, y)` DIPs |
| `s.ScrollBy` | `func(dx, dy float32)` | Relative jump by `(dx, dy)` DIPs |
| `s.ApplyScroll` | `func(dx, dy float32, phase input.ScrollPhase, precise bool)` | Feeds synthetic delta into physics pipeline |
| `s.Offset` | `func() (x, y float32)` | Latest live L1 offset in DIPs |
| `s.ContentSize` / `s.ViewportSize` | `func() (w, h float32)` | Last measured extent in DIPs |
| `s.OffsetX` / `s.OffsetY` | `func(c *Ctx) Float` | Live L1 scroll offset channel (zero L2 rebuilds) |
| `s.ProgressX` / `s.ProgressY` | `func(c *Ctx) Float` | Live L1 `[0..1]` progress channel (`offset / maxOffset`) |

```go [scroll_progress.go]
scroll := ui.Use[ui.ScrollState](c)
prog := scroll.ProgressY(c)
_ = scroll.OffsetY(c).Smoothstep(c, 0, 24) // e.g. header shadow opacity

bar := ui.Box(c).H(ui.Px(3)).W(ui.Fill).Bg(ui.Hex(0x3B82F6)).
	TransformOrigin(0, 0.5)
bar.Bind().ScaleX(prog)
```

### `ScrollIntoView`

Goroutine-safe on `*ui.Ref` (runs inline on the UI thread and marshals automatically off-thread); walks nested scroll containers up to any portal boundary:

```go [scroll_into_view.go]
targetRef.ScrollIntoView(ui.ScrollIntoOpts{
	Margin:  ui.PadAll(12),
	Animate: true,
	Spring:  ui.SpringSnappy().ForDIP(),
})
```

## Sticky Headers (`Handle.Sticky`)

Pins a descendant inside `.Scroll(...)` purely in L1, clamped within its direct parent section bounds (just like CSS `position: sticky`). Direct children of the scroll container stay pinned across the entire scroll range.

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `ui.StickyTop` | `func(dp float32) StickyOpts` | Pins top edge with `dp` inset |
| `ui.StickyBottom` | `func(dp float32) StickyOpts` | Pins bottom edge with `dp` inset |
| `ui.StickyLeft` | `func(dp float32) StickyOpts` | Pins left edge with `dp` inset |
| `ui.StickyRight` | `func(dp float32) StickyOpts` | Pins right edge with `dp` inset |
| `ui.StickyOpts` | `{Top, Bottom, Left, Right float32; PinTop, PinBottom, PinLeft, PinRight bool}` | Combine axes (e.g. frozen table corner). `PinTop` beats `PinBottom`; `PinLeft` beats `PinRight`. |

```go [sticky_sections.go]
ui.Col(c).Size(ui.Fill, ui.Px(400)).Scroll().Body(func() {
	for _, section := range sections {
		ui.Col(c).W(ui.Fill).Body(func() {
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

## Drag-to-Pan (`Handle.OnPan`)

Pointer-captured drag gestures with slop disambiguation, EMA-smoothed velocity (`0.55*prev + 0.45*inst`), automatic cursor switching, and click fallback when release happens before `Slop`.

### `ui.PanOpts`

::param-field
+++
name = "Button"
type = 'int'
default = "0"
+++
Mouse button index (`0` = primary).
::

::param-field
+++
name = "Slop"
type = 'float32'
default = "4"
+++
DIP threshold before `PanStart`. Set `< 0` (e.g. `-1`) for immediate drag start.
::

::param-field
+++
name = "Disabled"
type = 'bool'
default = "false"
+++
Disables panning (inherits `ui.EnvDisabled`).
::

::param-field
+++
name = "Cursor / DragCursor"
type = 'input.Cursor'
default = "CursorGrab / CursorGrabbing"
+++
Idle and active drag cursors.
::

::param-field
+++
name = "OnPan"
type = 'func(*ui.PanEvent)'
+++
Fires for `PanStart`, `PanMove`, `PanEnd`, `PanCancel`.
::

::param-field
+++
name = "OnClick"
type = 'func(*ui.InputEvent)'
+++
Fires on release if pointer never crossed `Slop`.
::

::param-field
+++
name = "OnHover"
type = 'func(bool)'
+++
Optional hover callback.
::

`ui.PanEvent` fields: `Phase` (`PanPhase`), `WindowX`/`WindowY`, `StartX`/`StartY`, `DX`/`DY` (cumulative), `StepX`/`StepY` (incremental), `VelX`/`VelY` (DIPs/s), `Button`, `Mods`, `Timestamp`.

```go [pan_zoom_canvas.go]
type panZoomState struct {
	PanX, PanY, Zoom ui.State[float32]
	Drag             ui.State[bool]
}

func PanZoomCanvas(c *ui.Ctx, content func()) ui.Handle {
	st := ui.Use[panZoomState](c, func(s *panZoomState) {
		s.Zoom.Set(1)
	})

	return ui.Box(c).
		Fill().
		Clip(ui.ClipRect).
		OnPan(ui.PanOpts{
			Slop: 3,
			OnPan: func(ev *ui.PanEvent) {
				switch ev.Phase {
				case ui.PanStart:
					st.Drag.Set(true)
				case ui.PanMove:
					st.PanX.Set(st.PanX.Peek() + ev.StepX)
					st.PanY.Set(st.PanY.Peek() + ev.StepY)
				case ui.PanEnd, ui.PanCancel:
					st.Drag.Set(false)
					if ev.Phase == ui.PanEnd {
						st.PanX.Set(st.PanX.Peek() + ev.VelX*0.12)
						st.PanY.Set(st.PanY.Peek() + ev.VelY*0.12)
					}
				}
			},
		}).
		Input(ui.Input{
			OnScroll: func(ev *ui.InputEvent) {
				if ev.Mods&(input.ModCtrl|input.ModSuper) != 0 {
					next := min(max(st.Zoom.Peek()*(1-ev.DY*0.002), 0.25), 4.0)
					st.Zoom.Set(next)
					ev.StopPropagation()
				}
			},
		}).
		Body(func() {
			ui.Scope(c, func(c *ui.Ctx) {
				panSpec := ui.SpringSnappy().ForDIP()
				if st.Drag.Get(c) {
					panSpec.Instant = true // 1:1 tracking during drag, spring glide on release
				}
				x := ui.Spring(c, st.PanX.Get(c), panSpec)
				y := ui.Spring(c, st.PanY.Get(c), panSpec)
				z := ui.Spring(c, st.Zoom.Get(c), ui.SpringSnappy())

				canvas := ui.Box(c).TransformOrigin(0, 0)
				canvas.Bind().TranslateX(x).TranslateY(y).Scale(z)
				canvas.Body(content)
			})
		})
}
```

## `kit/pane`: `ScrollArea` & `SplitPane`

### `pane.ScrollArea`

```go
func ScrollArea(
	c *ui.Ctx,
	scroll *ui.ScrollState,
	renderContent func(c *ui.Ctx),
	opts ...ScrollAreaOpts,
) ui.Handle
```

`RoleScroll` viewport with overlaid scrollbars bound directly to `scroll.ProgressY(c)` / `ProgressX(c)` (zero L2 rebuilds during wheel/trackpad scrolling). Track click jumps, thumb drag captures pointer, and RTL flips vertical bars to the left edge.

::param-field
+++
name = "Axes"
type = 'ui.ScrollAxes'
default = "ScrollVertical"
+++
Scrollable axes.
::

::param-field
+++
name = "Dir"
type = 'ui.Dir'
default = "DirAuto"
+++
Explicit LTR/RTL override (`DirAuto` reads `c.Env().RightToLeft`).
::

::param-field
+++
name = "MinThumbSize"
type = 'float32'
default = "24"
+++
Minimum thumb length in DIPs.
::

::param-field
+++
name = "ScrollbarSize"
type = 'float32'
default = "8"
+++
Track thickness in DIPs (or derived from `Scrollbar.Thickness`/`HoverThickness`).
::

::param-field
+++
name = "ScrollOpts"
type = 'ui.ScrollOpts'
+++
Physics, snap points, and `OnOffset` forwarded to `Handle.Scroll`.
::

::param-field
+++
name = "Scrollbar"
type = 'pane.ScrollbarStyle'
+++
Built-in overlay config (`Enabled`, `ThumbColor`, `HoverColor`, `TrackColor`, `Thickness: 6`, `HoverThickness`, `Inset: 2`, `EndInset`, `Radius`, `AutoHide`, `IdleDelay: 800ms`, `FadeDuration: 200ms`, `ReserveGutter`).
::

::param-field
+++
name = "Label / Description / TestID"
type = 'string'
+++
Accessibility metadata on `RoleScroll`.
::

::param-field
+++
name = "RenderVBar / RenderHBar"
type = 'func(*ui.Ctx, ScrollbarParts)'
+++
Custom renderers receiving `ScrollbarParts{Orientation, Track, Thumb, Progress, Opacity, ThumbSize, ThumbOffset, MaxOffset, Visible, Dragging, Hovered, Active}`.
::

::code-group

```go [builtin_overlay.go]
scroll := ui.Use[ui.ScrollState](c)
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
scroll := ui.Use[ui.ScrollState](c)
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

Two-pane resizable container with a focusable `RoleSplitter` sash (`SashState{Ratio, Dragging, Hovered, Focused, Collapsed, Index}`).

::param-field
+++
name = "Orientation"
type = 'focus.Orientation'
default = "focus.Horizontal"
+++
`Horizontal` (left/right) or `Vertical` (top/bottom).
::

::param-field
+++
name = "MinFirst / MinSecond"
type = 'float32'
+++
Minimum DIP extents converted to live ratio bounds.
::

::param-field
+++
name = "MinRatio / MaxRatio"
type = 'float32'
default = "0 / 1"
+++
Ratio clamps in `[0..1]`.
::

::param-field
+++
name = "SashSize"
type = 'float32'
default = "6"
+++
Divider thickness in DIPs.
::

::param-field
+++
name = "Step / LargeStep"
type = 'float32'
default = "0.02 / 0.10"
+++
Arrow and :kbd[Shift]+Arrow keyboard step fractions.
::

::param-field
+++
name = "DefaultRatio"
type = 'float32'
default = "0.5"
+++
Fallback initial ratio and double-click reset target (`> 0`).
::

::param-field
+++
name = "Collapsible"
type = 'bool'
default = "false"
+++
Lets :kbd[Enter] or AT `AccessCollapse`/`AccessExpand` collapse the first pane to `0`.
::

::param-field
+++
name = "Disabled / Label / Description / TestID"
type = 'bool / string'
+++
Input lock and `RoleSplitter` accessibility metadata.
::

::param-field
+++
name = "OnChange / OnDragEnd"
type = 'func(float32)'
+++
Continuous ratio callback and pointer-release callback.
::

- **Inputs**: Drag captures pointer (`CursorResizeEW` / `CursorResizeNS`); double-click resets to `DefaultRatio`; :kbd[←] / :kbd[→] (or :kbd[↑] / :kbd[↓]) step by `Step` (+ :kbd[Shift] for `LargeStep`); :kbd[Home] / :kbd[End] jump to bounds; :kbd[Enter] toggles collapse.
- **AT**: `RoleSplitter` exposing `0..100%`, `ActionIncrement`, `ActionDecrement`, `ActionSetValue`, and `ActionExpand`/`ActionCollapse`.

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

## Pitfalls

| Pitfall | Detail | Fix |
| --- | --- | --- |
| **Goroutine safety** | `*ui.ScrollState` commands and `*ui.Ref` commands (`ScrollIntoView`, `Focus`, `Blur`, `RequestDraw`) are goroutine-safe; channel bindings `OffsetX/Y(c)` and `ProgressX/Y(c)` require an active UI-thread `*ui.Ctx`. | Call `OffsetX/Y(c)` and `ProgressX/Y(c)` only during build passes. |
| **Sticky clipping & paint order** | `.Clip(ui.ClipRounded)` on an inner section moves with the section; missing `ZOrder` lets siblings paint over sticky headers; lookup stops at `Handle.Portal`. | Put `.Clip(ui.ClipRounded)` on `.Scroll()`, and set opaque `.Bg(...)` + positive `.ZOrder(10)` on sticky headers. |
| **`ui.For` vs `ui.ForN`** | Both share the same virtualized scroll engine inside a bounded `.Scroll()` container (`O(log N)` Fenwick tree for variable heights, `O(1)` when `UniformExtent > 0`). | Use `ui.For` for keyed slices; use `ui.ForN(c, count, render, ui.ForOpts{UniformExtent: rowH, Overscan: ...})` for count-indexed data sets of 100k–1M+ fixed rows. |
| **Layout audits** | Catch `parent_overflow`, `clipped_empty`, and accidental `1e6` DIP children. | Run `go tool etch ctl audit layout`. |

## See Also

- [Motion & ChannelBank](./motion.md) — L1 `ui.Float` channels and spring specs
- [Collections & Navigation](./kit-collections-and-nav.md) — Virtualized `Listbox`, `Table`, and `TreeView`
- [Layout](../core/layout.md) — `ui.For`, `ui.ForN`, and container sizing
- [Input, Focus & Drag-and-Drop](../core/input-focus-and-dnd.md) — Pointer capture and event routing
- [API References](../../reference/kit-api.md) — `kit/pane` and [`ui` Scroll & Pan](../../reference/etch-and-ui-api.md)
