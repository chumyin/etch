+++
title = "Presence & Layout Transitions (FLIP)"
nav_title = "Presence & FLIP"
description = "Animate mount/unmount lifecycles with ui.Presence and choreograph zero-rebuild 2D FLIP layout transitions with Handle.LayoutTransition."
badge = "L1"
+++

# Presence & Layout Transitions (FLIP)

Two declarative L1 primitives animate lifecycle and layout changes with :hl[zero L2 rebuilds during flight]{color="green" variant="soft"}:

- **`ui.Presence`**: Keeps exiting subtrees mounted until their L1 exit animation settles, then unmounts and releases the channel.
- **`Handle.LayoutTransition`**: Detects parent-relative position/size shifts across commits in [`ChannelBank`](./motion.md) and plays 2D FLIP springs.

```go [imports.go]
import (
	"time"

	"ekesti.dev/etch/ui"
)
```

## Enter & Exit with `ui.Presence`

```go
func Presence(c *Ctx, visible bool, spec PresenceSpec, fn func(*Ctx, PresenceState)) Handle
```

When `visible` becomes `false`, L1 animates `Progress` from `1 -> 0` while keeping `fn` mounted. On settle, `Presence` marks its scope dirty once, unmounts `fn`, and releases the channel — idle hidden blocks hold **zero active channels and zero child nodes**.

::blueprint
+++
label = "ui.Presence lifecycle timeline showing visible state, ChannelBank progress slot animating enter 0 to 1, reversing mid-exit if re-entered, and releasing on exit settle while the mounted subtree clears or collapses with KeepMounted."
grid = [56, 15.2]
parts = [
  { kind = "label", at = [0.5, 3], size = [8.5, 2], label = "visible" },
  { kind = "label", at = [0.5, 6.2], size = [8.5, 2], label = "ChannelBank" },
  { kind = "label", at = [0.5, 9.4], size = [8.5, 2], label = "Subtree" },
  { id = "v_on", kind = "bar", at = [10, 3], size = [16, 2], label = "true", accent = true },
  { id = "v_off", kind = "region", at = [26.4, 3], size = [14.6, 2], label = "false" },
  { id = "v_re", kind = "bar", at = [41.4, 3], size = [13.6, 2], label = "false (settled)", fill = "hatch" },
  { id = "c_en", kind = "bar", at = [10, 6.2], size = [7.5, 2], label = "enter 0→1", accent = true },
  { id = "c_st", kind = "bar", at = [17.8, 6.2], size = [8.2, 2], label = "present (1)" },
  { id = "c_ex", kind = "bar", at = [26.4, 6.2], size = [11.5, 2], label = "exit 1→0", note = "zero L2 runs", fill = "dots" },
  { id = "c_free", kind = "region", at = [38.3, 6.2], size = [16.7, 2], label = "released (0 slots)" },
  { id = "m_on", kind = "bar", at = [10, 9.4], size = [16, 2], label = "mounted", note = "Entering → idle" },
  { id = "m_ex", kind = "bar", at = [26.4, 9.4], size = [11.5, 2], label = "exiting guard", note = "exitingDepth > 0", fill = "hatch" },
  { id = "m_off", kind = "region", at = [38.3, 9.4], size = [16.7, 2], label = "unmounted (or .Collapsed)" },
]
links = [
  { from = "c_ex.s", to = "m_off.n:0.15", label = "OnSettle", style = "signal" },
]
marks = [
  { kind = "axis", at = [10, 12.6], to = [55, 12.6], ticks = 4, labels = ["mount", "present", "hide", "settle", "idle"] },
]
dims = [
  { from = [26.4, 1.9], to = [37.9, 1.9], label = "re-entry cancels unmount", offset = 0, accent = true },
]
+++
::

### `ui.PresenceSpec`

::param-field
+++
name = "Enter"
type = 'ui.SpringSpec'
default = "SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}"
+++
Enter spring when `EnterTransition == nil`.
::

::param-field
+++
name = "Exit"
type = 'ui.SpringSpec'
default = "SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}"
+++
Exit spring when `ExitTransition == nil`.
::

::param-field
+++
name = "EnterTransition"
type = '*ui.TransitionSpec'
+++
Timed enter transition overriding `Enter`.
::

::param-field
+++
name = "ExitTransition"
type = '*ui.TransitionSpec'
+++
Timed exit transition overriding `Exit`.
::

::param-field
+++
name = "KeepMounted"
type = 'bool'
default = "false"
+++
Keeps `fn` mounted after exit settles (`Progress: ConstFloat(0), Closed: true`) so callers can apply `.Collapsed()` while preserving internal state.
::

::param-field
+++
name = "SkipInitialEnter"
type = 'bool'
default = "false"
+++
Snaps `Progress` to `1` when already `visible == true` on initial mount.
::

Use `ui.PresenceSpecFromTransition(spec)` to adapt a single `ui.TransitionSpec` into a symmetric `PresenceSpec`.

### `ui.PresenceState`

| Field | Type | Behavior |
| --- | --- | --- |
| `Progress` | `ui.Float` | L1 channel in `[0..1]` for `BindOpacity`, `BindScale`, `BindTranslate*`, `ui.Lerp`, or `ui.Mix` |
| `Entering` | `bool` | `true` while `visible` is true, enter is non-instant, and `Progress < 1` |
| `Exiting` | `bool` | `true` while `visible` is false and the exit animation is still running |
| `Closed` | `bool` | `true` only when `KeepMounted: true` and exit has settled (`Progress == 0`) |

::callout
+++
type = "info"
title = "Interruptible re-entry & input guard"
+++
- Flipping `visible` back to `true` mid-exit cancels the unmount callback, bumps the generation counter, and reverses the active L1 channel from its current progress toward `1`.
- While `ps.Exiting` is true, `c.exitingDepth` prevents exiting subtrees from stealing focus; add `h.PassThrough()` on exiting overlays so clicks pass underneath immediately.
::

### Examples

::code-group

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

::

## Declarative L1 FLIP (`Handle.LayoutTransition`)

```go
func (h Handle) LayoutTransition(opts LayoutTransitionOpts) Handle
```

On each commit, `ChannelBank` records parent-relative bounds `(X, Y, W, H)` keyed by `(FLIPKey, FLIPParentKey)`. When a sibling shifts by `> 0.5` DIP under the same parent, L1 computes the inverse delta `(dx, dy, dw, dh) = prev - curr` and spawns up to four pointer-free springs decaying back to `0`.

::blueprint
+++
label = "FLIP measure, invert, and play pipeline in L1 ChannelBank: previous commit bounds minus current commit bounds yield inverse deltas applied as decaying Transform2D and size springs with zero L2 layout reruns."
grid = [56, 16.5]
parts = [
  { id = "r1", kind = "region", at = [0.5, 1.2], size = [16.5, 13.8], label = "1 · First (prev commit)" },
  { id = "prev", at = [2.5, 3.2], size = [12, 3.2], label = "card (key=42)", note = "(x0, y0, w0, h0)", fill = "dots" },
  { id = "r2", kind = "region", at = [19, 1.2], size = [17.5, 13.8], label = "2 · Last + Invert" },
  { id = "ghost", kind = "region", at = [21, 3.2], size = [12, 3.2], label = "prev rect" },
  { id = "curr", at = [21, 9.2], size = [13.5, 4.4], label = "new rect", note = "(x1, y1, w1, h1)", accent = true },
  { id = "r3", kind = "region", at = [38.5, 1.2], size = [17, 13.8], label = "3 · Play (L1 vsync)" },
  { id = "play", at = [40.5, 5.2], size = [13, 3.2], label = "Transform2D += Δ", note = "springs → 0", accent = true },
  { id = "mid", at = [40.5, 10.2], size = [13, 3], label = "retarget", note = "OffsetValue(new Δ)", fill = "hatch" },
]
links = [
  { from = "prev.e", to = "ghost.w", style = "dashed" },
  { from = "ghost.s", to = "curr.n", label = "Δ = prev - curr", style = "signal" },
  { from = "curr.e", to = "play.w", label = "spawn ≤ 4", style = "signal" },
  { from = "mid.n", to = "play.s", label = "mid-flight", style = "dashed" },
]
dims = [
  { from = [21, 6.4], to = [21, 9.2], label = "dy", offset = -0.8, accent = true },
  { from = [21, 13.6], to = [34.5, 13.6], label = "dw (> 0.5 DIP)", offset = 0.7 },
]
+++
::

### `ui.LayoutTransitionOpts`

::param-field
+++
name = "Key"
type = 'uint64'
default = "NodeKey (ui.Key)"
+++
Stable FLIP identity. When `0`, uses the enclosing `ui.Key`; if both are `0`, `LayoutTransition` is a no-op.
::

::param-field
+++
name = "Position"
type = 'bool'
default = "true (when Position and Size are both false)"
+++
Animates X/Y translation deltas.
::

::param-field
+++
name = "Size"
type = 'bool'
default = "false"
+++
Animates W/H deltas (interpolating background, border, and clip rect). Set both `Position: true, Size: true` to animate both.
::

::param-field
+++
name = "Spring"
type = 'ui.SpringSpec'
default = "SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}.ForDIP()"
+++
Custom spring. Applies `.ForDIP()` automatically if `SettleEps <= 0`. Pass `Instant: true` to suppress spawning while still recording bounds.
::

```go [task_list.go]
func TaskList(c *ui.Ctx, tasks []Task, expandedID *ui.State[uint64]) {
	exp := expandedID.Get(c)
	ui.Col(c).Gap(8).Body(func() {
		for _, task := range tasks {
			t := task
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

## Pitfalls

| Scenario | Behavior | Pattern |
| --- | --- | --- |
| **Window resize** | `ChannelBank` cancels active FLIPs when `resized == true` so nodes snap cleanly to edges. | Intentional — no workaround needed. |
| **Scrolling** | FLIP tracks parent-relative `FLIPRelRect`; L1 scroll transforms do not trigger false FLIPs. | Let [`Handle.Scroll`](./scroll-and-pan.md) scroll in L1; never mutate `.Pos()` from scroll offsets. |
| **Reparenting** | Cross-parent moves (`prev.parentKey != FLIPParentKey`) do not FLIP. | Keep siblings under the same parent (`Grid`, `Wrap`, `Row`, `Col`, or shared `ZStack`). |
| **Missing / index keys** | No `ui.Key` means no-op; slice index keys swap the wrong items on reorder. | Wrap items in `ui.Key(c, item.StableID, ...)` or set `LayoutTransitionOpts.Key`. |
| **Size FLIP + text** | `Size: true` interpolates bg/border/clip without re-wrapping text each frame. | Pair with `.Clip(ui.ClipRect)` or `.Clip(ui.ClipRounded)`. |
| **`Presence` + FLIP** | Exiting siblings keep occupying layout flow until exit settles. | Float exiting items or trigger sibling FLIP once removed from flow. |

## See Also

- [Motion & ChannelBank](./motion.md) — Springs, transitions, `ReduceMotion`, `ui.OnSettle`
- [Scroll, Pan, Sticky & Panes](./scroll-and-pan.md) — Combining FLIP and scroll containers
- [Views, Scopes & State](../core/views-scopes-and-state.md) — Keyed reconciliation (`ui.Key`, `ui.For`)
- [Overlays & Focus Primitives](./kit-overlays-and-focus.md) — Overlay transitions built on `ui.Presence`
- [Etch & UI API Reference](../../reference/etch-and-ui-api.md) — Full `Presence*` and `LayoutTransitionOpts` signatures
