+++
title = "Presence & Layout Transitions (FLIP)"
nav_title = "Presence & FLIP"
description = "Animate mount/unmount lifecycles with ui.Presence and choreograph zero-rebuild 2D FLIP layout transitions with Handle.LayoutTransition."
badge = "L1"
+++

# Presence & Layout Transitions (FLIP)

Animating elements as they enter, exit, or move across layout passes is notoriously tricky in retained-mode UI systems: exiting nodes disappear too early, and layout reflows jump instantaneously. Etch provides two declarative, zero-L2-rebuild L1 primitives to handle both cleanly:

- **`ui.Presence`**: Keeps an exiting subtree mounted until its L1 exit spring or transition settles, then unmounts it and releases its channel automatically.
- **`Handle.LayoutTransition`**: Automatically detects position and/or size shifts across commits in L1 [`ChannelBank`](./motion.md) and animates them via 2D FLIP springs with zero L2 rebuilds during flight.

```go [imports.go]
// Imports used on this page
import (
	"time"

	"github.com/ekesti/etch/ui"
)
```

## Enter & Exit Animations with `ui.Presence`

```go
func Presence(c *Ctx, visible bool, spec PresenceSpec, fn func(*Ctx, PresenceState)) Handle
```

When `visible` flips from `false` to `true`, `ui.Presence` allocates an L1 channel, drives `Progress` from `0 -> 1`, and mounts `fn`. When `visible` flips back to `false`, `Presence` keeps `fn` mounted while L1 animates `Progress` from `1 -> 0` (with **zero L2 rebuilds** during the exit flight). The instant L1 signals channel settlement, `Presence` marks its isolated scope dirty once, unmounts `fn`, and releases the L1 channel so idle hidden presence blocks have **zero active channels and zero retained child nodes**.

### `ui.PresenceSpec` Options

::param-field
+++
name = "Enter"
type = 'ui.SpringSpec'
default = "SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}"
+++
Enter spring when `EnterTransition == nil`. Zero value defaults to `SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}`.
::

::param-field
+++
name = "Exit"
type = 'ui.SpringSpec'
default = "SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}"
+++
Exit spring when `ExitTransition == nil`. Zero value defaults to `SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}`.
::

::param-field
+++
name = "EnterTransition"
type = '*ui.TransitionSpec'
+++
When non-nil, uses a timed `TransitionSpec` for enter instead of `Enter` spring.
::

::param-field
+++
name = "ExitTransition"
type = '*ui.TransitionSpec'
+++
When non-nil, uses a timed `TransitionSpec` for exit instead of `Exit` spring.
::

::param-field
+++
name = "KeepMounted"
type = 'bool'
default = "false"
+++
Keeps `fn` mounted even after exit settles (passing `PresenceState{Progress: ConstFloat(0), Closed: true}` so callers can apply `.Collapsed()` while preserving internal state).
::

::param-field
+++
name = "SkipInitialEnter"
type = 'bool'
default = "false"
+++
When `visible` is already `true` on the very first render, snaps `Progress` immediately to `1` instead of playing an enter animation on initial mount.
::

To convert a single `ui.TransitionSpec` into a symmetric `PresenceSpec`, use **`ui.PresenceSpecFromTransition(spec)`** (used internally by `kit/control.Disclosure`, `kit/nav.Tabs`, and [`kit/overlay`](./kit-overlays-and-focus.md)).

### `ui.PresenceState` Fields

| Field | Type | Meaning |
| --- | --- | --- |
| `Progress` | `ui.Float` | L1 channel in `[0..1]`. Bind to `BindOpacity`, `BindScale`, `BindTranslateY`, `ui.Lerp`, or `ui.Mix`. |
| `Entering` | `bool` | `true` when `visible` is true, enter is not instant, and `Progress` has not yet reached `1`. |
| `Exiting` | `bool` | `true` while `visible` is false and the exit animation is still running. |
| `Closed` | `bool` | `true` only when `KeepMounted: true` and the subtree has finished exiting (`Progress == 0`). |

### Mid-Exit Re-Entry & Input Safety

::callout
+++
type = "info"
title = "Interruptible lifecycle & zero-idle guarantees"
+++
- **Interruptible re-entry**: If `visible` flips back to `true` before the exit animation finishes, `Presence` cancels the pending unmount settle callback, bumps its generation counter, and smoothly reverses the L1 channel from its current in-flight progress back toward `1` — no flicker or lost state.
- **Exiting subtree guard**: While `ps.Exiting` is true, `Presence` increments `c.exitingDepth` so exiting subtrees do not steal focus or leave stale interactive state; combine with `h.PassThrough()` on exiting overlays when clicks should pass through immediately.
- **Zero-idle allocation**: When `visible == false` and `KeepMounted == false`, `Presence` creates no channel in `ChannelBank` and emits no child nodes.
::

### Example: Spring-Animated Notification Banner

```go [banner.go]
func Banner(c *ui.Ctx, show *ui.State[bool]) {
    visible := show.Get(c)
    ui.Presence(c, visible, ui.PresenceSpec{
        Enter: ui.SpringSnappy(),
        Exit:  ui.SpringGentle(),
    }, func(c *ui.Ctx, ps ui.PresenceState) {
        h := ui.Row(c).
            PadXY(16, 12).
            Radius(8).
            Bg(ui.Hex(0x1E293B)).
            BindOpacity(ps.Progress).
            BindTranslateY(ui.Lerp(c, -12, 0, ps.Progress)).
            BindScale(ui.Lerp(c, 0.96, 1.0, ps.Progress))
        if ps.Exiting {
            h = h.PassThrough()
        }
        h.Body(func() {
            ui.Text(c, "Changes saved", ui.TextStyle{Size: 13}).Fg(ui.Hex(0xF8FAFC))
        })
    })
}
```

### Example: Preserving State with `KeepMounted`

```go [keep_mounted.go]
ui.Presence(c, isOpen, ui.PresenceSpec{
    EnterTransition: &ui.TransitionSpec{Duration: 180 * time.Millisecond, Bezier: ui.EaseStandard()},
    ExitTransition:  &ui.TransitionSpec{Duration: 140 * time.Millisecond, Bezier: ui.EaseStandard()},
    KeepMounted:     true,
}, func(c *ui.Ctx, ps ui.PresenceState) {
    panel := ui.Col(c).BindOpacity(ps.Progress)
    if ps.Closed {
        panel = panel.Collapsed()
    }
    panel.Body(func() {
        // Internal input/scroll state survives collapse/expand cycles
    })
})
```

## Declarative L1 FLIP with `Handle.LayoutTransition`

FLIP (*First, Last, Invert, Play*) animates layout changes — such as reordering a list, moving a badge between slots, or expanding a card's height — without running L2 layout every frame.

```go
func (h Handle) LayoutTransition(opts LayoutTransitionOpts) Handle
```

### How Etch's L1 FLIP Works

:::steps
::step{title="Record parent-relative bounds on commit"}
On each committed scene, L1 `ChannelBank` records each FLIP-bound node's parent-relative bounding rect `(X, Y, W, H)` keyed by `FLIPKey` and `FLIPParentKey`.
::
::step{title="Compute inverse delta and spawn pointer-free springs"}
On the next commit, if the same `FLIPKey` remains under the same parent and its position or size changed by more than `0.5` DIP, `ChannelBank` computes the inverse delta `(dx, dy, dw, dh) = prev - curr` and spawns up to four pointer-free `motion.SpringState` tracks animating from the inverse offset back to `0`.
::
::step{title="Apply decaying offsets in L1 with zero L2 rebuilds"}
Every vsync frame, L1 applies the decaying offset directly to the node's `Transform2D` (and for `Size: true`, to its background, border, and clip rect) with **zero L2 rebuilds**.
::
::step{title="Retarget seamlessly on mid-flight layout commits"}
If another layout commit arrives mid-flight, `ChannelBank` shifts the active spring's value by the new delta (`OffsetValue`) and retargets to `0` so velocity is preserved seamlessly.
::
:::

### `ui.LayoutTransitionOpts` Fields

::param-field
+++
name = "Key"
type = 'uint64'
default = "NodeKey (ui.Key)"
+++
Stable FLIP identity key. When `0`, automatically uses the node's own `ui.Key` (`NodeKey`). If both are `0`, `LayoutTransition` is a no-op.
::

::param-field
+++
name = "Position"
type = 'bool'
default = "true (when Position and Size are both false)"
+++
Animates X/Y translation deltas. **Defaults to `true`** when both `Position` and `Size` are `false`.
::

::param-field
+++
name = "Size"
type = 'bool'
default = "false"
+++
Animates W/H deltas (interpolating the node's background, border, and clip rect). Set both `Position: true, Size: true` to animate position and size together.
::

::param-field
+++
name = "Spring"
type = 'ui.SpringSpec'
default = "SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}.ForDIP()"
+++
Custom spring spec. Zero value defaults to `SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}.ForDIP()`. If a custom `Spring` leaves `SettleEps <= 0`, `.ForDIP()` is applied automatically. Setting `Spring: ui.SpringSpec{Instant: true}` suppresses FLIP spawning while still recording the new bounds.
::

### Example: Reorderable List & Expanding Card

```go [task_list.go]
func TaskList(c *ui.Ctx, tasks []Task, expandedID *ui.State[uint64]) {
    exp := expandedID.Get(c)
    ui.Col(c).Gap(8).Body(func() {
        for _, task := range tasks {
            t := task
            // ui.Key provides both stable reconciliation identity AND the default FLIP Key.
            ui.Key(c, t.ID, func() {
                isExp := exp == t.ID
                card := ui.Col(c).
                    W(ui.Fill).
                    PadAll(12).
                    Radius(8).
                    Clip(ui.ClipRounded).
                    Bg(ui.Hex(0x1E293B)).
                    LayoutTransition(ui.LayoutTransitionOpts{
                        Position: true,
                        Size:     true,
                        Spring:   ui.SpringSnappy(),
                    }).
                    OnClick(func(*ui.InputEvent) {
                        if exp == t.ID {
                            expandedID.Set(0)
                        } else {
                            expandedID.Set(t.ID)
                        }
                    })
                card.Body(func() {
                    ui.Text(c, t.Title, ui.TextStyle{Size: 14})
                    if isExp {
                        ui.Text(c, t.Details, ui.TextStyle{Size: 12}).Fg(ui.Hex(0x94A3B8))
                    }
                })
            })
        }
    })
}
```

## Pitfalls & Best Practices

| Scenario | Behavior / Pitfall | Recommended Pattern |
| --- | --- | --- |
| **Window resize** | `ChannelBank` explicitly cancels active FLIPs when the viewport/surface resizes (`resized == true`), so nodes snap crisply with the window edge instead of lagging behind a drag-resize. | No workaround needed — this is intentional. Avoid faking layout changes during resize. |
| **Scrolling inside a Scroll container** | Scroll offsets live on the scroll container's L1 transform channel, while FLIP tracks parent-relative layout rects (`FLIPRelRect`). Normal scrolling does **not** falsely trigger FLIP animations. However, if you manually reposition items based on scroll offset in L2, every scroll tick will spawn FLIPs. | Let [`Handle.Scroll`](./scroll-and-pan.md) / [`ui.Viewport`](../core/layout.md) handle scrolling in L1 instead of mutating item `.Pos()` from scroll offsets. |
| **Reparenting across different containers** | L1 compares `prev.parentKey == cb.FLIPParentKey`. Moving a node to a different parent container does **not** trigger a cross-parent FLIP (to avoid teleport glitches across unrelated coordinate spaces). | Keep FLIP siblings under the same parent container (e.g., a single `Grid`, `Wrap`, `Row`, or `Col`), or use an explicit `Key` inside a shared `ZStack` host. |
| **Missing or unstable keys** | Calling `LayoutTransition(LayoutTransitionOpts{})` on a node with no enclosing `ui.Key` (or inside a loop keyed by slice index `i` when reordering) means either no FLIP runs or the wrong items swap. | Always wrap dynamic items in `ui.Key(c, item.StableID, ...)` or pass an explicit non-zero `LayoutTransitionOpts{Key: item.StableID}`. |
| **Size FLIP with inner text/content** | `Size: true` interpolates the node's own background, border, and clip rect in L1 without re-wrapping text every frame. | Pair `Size: true` with `.Clip(ui.ClipRect)` or `.Clip(ui.ClipRounded)` so newly revealed content clips cleanly while the container expands. |
| **Combining `Presence` + `LayoutTransition`** | When a sibling exits inside `Presence`, it still occupies layout flow until exit settles unless collapsed or floated. | Float exiting items or animate container height via `Presence` + `LayoutTransition` on siblings once removed from flow. |

## See Also

- [Motion & ChannelBank](./motion.md) — Springs, transitions, `ReduceMotion`, and `ui.OnSettle`
- [Scroll, Pan, Sticky & Panes](./scroll-and-pan.md) — Combining FLIP and scroll containers safely
- [Views, Scopes & State](../core/views-scopes-and-state.md) — Keyed reconciliation (`ui.Key`, `ui.For`)
- [Overlays & Focus Primitives](./kit-overlays-and-focus.md) — How `Dialog`, `Popover`, `Tooltip`, `Menu`, and `Toaster` use `ui.Presence`
- [API Reference: `ui` Presence & FLIP](../../reference/etch-and-ui-api.md) — Full `PresenceSpec`, `PresenceState`, and `LayoutTransitionOpts` signatures
- [Notes App Tutorial](../getting-started/tutorial-notes-app.md) — Real-world enter/exit and FLIP list reordering
