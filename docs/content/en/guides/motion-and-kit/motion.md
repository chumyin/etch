+++
title = "Motion & L1 ChannelBank"
nav_title = "Motion & ChannelBank"
description = "Display-refresh springs, transitions, tweens, derived expressions, transient hover leasing, and deterministic clock testing with zero L2 rebuilds."
badge = "L1"
+++

# Motion & L1 ChannelBank

Etch treats animation as a first-class L1 runtime concern rather than an L2 UI tree rebuild loop. Springs, transitions, tweens, scroll offsets, derived math expressions, and transient hover effects execute inside L1's pointer-free **`ChannelBank`** at native display refresh (60–120+ Hz) with **zero L2 rebuilds** and **zero GC scan overhead**.

```go [imports.go]
// Imports used on this page
import (
	"time"

	"github.com/ekesti/etch/motion"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)
```

## Why L1 `ChannelBank` Runs with Zero L2 Rebuilds

In conventional reactive UI frameworks, animating opacity, translation, or color at 120 Hz either re-runs component builders every frame or mutates ad-hoc DOM/widget properties outside the scene graph. In Etch:

:::steps
::step{title="L2 builds once and binds channel IDs"}
When you call `ui.Spring`, `ui.Transition`, `ui.Tween`, `ui.Pulse`, or `Handle.BindOpacity` / `Handle.BindTranslate`, L2 allocates (or reuses) a persistent channel slot in `ChannelBank` and emits a lightweight bind record in the L1 `SceneMeta`.
::
::step{title="L1 steps pointer-free value steppers on vsync"}
Each channel slot embeds Go-pointer-free steppers from package `motion` (`motion.SpringState`, `motion.TweenState`, `motion.TransitionState`) plus a topologically sorted expression graph (`Lerp`, `Clamp`, `Smoothstep`, `Mul`, `Add`). Because channel slots contain zero Go pointers, scanning or stepping hundreds of channels produces zero GC write barriers.
::
::step{title="L1 patches the GPU scene in place and computes exact dirty rects"}
On each display tick, `ChannelBank` advances only active slots, evaluates dependent expressions, patches the target `Transform2D`, `LayerOps.Opacity`, or `Item` color slots directly in the working GPU scene, and marks only the projected bounding rects dirty for partial redraw.
::
::step{title="L2 wakes only when you ask it to"}
Unless you explicitly subscribe to a numeric value via `ui.AnimateFloat` or register a settle notification via `ui.OnSettle` / [`ui.Presence`](./presence-and-flip.md), your Go builder functions do not run at all while an animation is in flight.
::
:::

```mermaid
flowchart LR
    L2["L2 ui Scope Build (runs once on state change)"] -- "Set target / bind ChannelID" --> CB["L1 ChannelBank (pointer-free slots + expr DAG)"]
    CB -- "120 Hz vsync step (0 L2 rebuilds)" --> Patch["In-place GPU Scene Patch + Dirty Rects"]
    Patch --> L0["L0 Renderer (Metal / D3D12 / Vulkan / Software)"]
    CB -. "Optional OnSettle / Presence unmount" .-> L2
```

## The `motion` Package: Specs & Value Steppers

Package `github.com/ekesti/etch/motion` provides pure, deterministic, pointer-free animation specifications and value-type steppers. Everyday UI code can also use the zero-cost type and preset aliases re-exported directly on package `ui` (`ui.SpringSpec`, `ui.TransitionSpec`, `ui.SpringSnappy()`, etc.).

### Springs (`motion.SpringSpec` & `motion.SpringState`)

Springs integrate a damped harmonic oscillator using an adaptive-substepped 4th-order Runge-Kutta (RK4) solver (at most 1/240 s substeps, capped at 256 substeps per step) with NaN/Inf sanitization.

#### `SpringSpec` Fields

::param-field
+++
name = "Stiffness"
type = 'float64'
default = "300"
+++
Spring constant `k`. Values `<= 0` default to `300` (with `Damping` defaulting to `34` if also `<= 0`).
::

::param-field
+++
name = "Damping"
type = 'float64'
default = "34 (when Stiffness <= 0)"
+++
Damping coefficient `c` (clamped to `>= 0`).
::

::param-field
+++
name = "Mass"
type = 'float64'
default = "1"
+++
Mass `m`. Values `<= 0.001` default to `1`.
::

::param-field
+++
name = "InitialVelocity"
type = 'float64'
default = "0"
+++
Velocity injected when starting from rest (or on `RetargetLateTurn` reversal).
::

::param-field
+++
name = "RetargetMode"
type = 'motion.RetargetMode'
default = "RetargetPreserveVelocity"
+++
Controls velocity when retargeted mid-flight: `RetargetPreserveVelocity` (default), `RetargetLateTurn`, or `RetargetResetVelocity`.
::

::param-field
+++
name = "LateTurnRatio"
type = 'float64'
default = "0.65"
+++
Fraction in `(0, 1)` used by `RetargetLateTurn`: if a reversal exceeds this fraction of the previous span, velocity resets to `InitialVelocity` to avoid sluggish turnaround.
::

::param-field
+++
name = "SettleEps"
type = 'float64'
default = "0.0005"
+++
Position settle threshold. Values `<= 0` default to `0.0005`.
::

::param-field
+++
name = "VelocityEps"
type = 'float64'
default = "max(0.001, SettleEps*sqrt(Stiffness/Mass))"
+++
Velocity settle threshold. Values `<= 0` default to `max(0.001, SettleEps*sqrt(Stiffness/Mass))`.
::

::param-field
+++
name = "Instant"
type = 'bool'
default = "false"
+++
Jumps immediately to target with zero velocity.
::

::callout
+++
type = "tip"
title = "Always call .ForDIP() for pixel/DIP coordinate springs"
+++
The default `SettleEps`/`VelocityEps` (`0.001`) are tuned for normalized `[0..1]` channels (opacity, color mix, scale). Calling `spec.ForDIP()` returns a copy with `SettleEps: 0.25` DIP and `VelocityEps: 1.0` DIP/s so translation and size springs settle cleanly without burning sub-pixel tail frames.
::

#### Built-in Spring Presets

Available on both `motion` and `ui`:

| Preset | Stiffness | Damping | Mass | RetargetMode | Character |
| --- | --- | --- | --- | --- | --- |
| `SpringSnappy()` | `420` | `36` | `1` | `RetargetLateTurn` (`0.65`) | Crisp desktop micro-interactions and hover states |
| `SpringGentle()` | `220` | `28` | `1` | `RetargetPreserveVelocity` | Smooth panels, drawers, and ambient glides |
| `SpringBouncy()` | `340` | `18` | `1` | `RetargetPreserveVelocity` | Underdamped playful overshoot |
| `SpringCritical()` | `400` | `40` | `1` | `RetargetPreserveVelocity` | Critically damped; fastest approach with zero overshoot |

#### Standalone `motion.SpringState`

Use `motion.SpringState` directly in custom simulations, canvas animations, or tests:

```go [spring_state.go]
sp := motion.NewSpringState(0, motion.SpringSnappy().ForDIP())
sp.SetTarget(120, motion.SpringSnappy().ForDIP())

for sp.Active() {
    changed := sp.Step(16*time.Millisecond, false)
    if changed {
        x := sp.Value()
        _ = x
    }
}
```

Key methods on `*motion.SpringState`: `Value()`, `Target()`, `Velocity()`, `Active()`, `Spec()`, `SetTarget(target, spec)`, `OffsetValue(delta)`, `Snap(val)`, `Step(dt, reducedMotion)`.

### Transitions (`motion.TransitionSpec` & `motion.TransitionState`)

Transitions are time-based choreography tracks designed for interruptible UI state changes (disclosures, dialogs, popovers, fade-ins). When interrupted mid-flight and sent back toward the origin, `TransitionState` automatically applies **proportional reverse scaling** so reversing from 30% progress takes 30% of `Duration` instead of crawling back slowly (unless `NoProportionalReverse: true`).

#### `TransitionSpec` Fields

::param-field
+++
name = "Duration"
type = 'time.Duration'
+++
Total transition duration (`<= 0` snaps immediately).
::

::param-field
+++
name = "Delay"
type = 'time.Duration'
default = "0"
+++
Wait time before advancing progress.
::

::param-field
+++
name = "Bezier"
type = '[4]float32'
default = "linear"
+++
Cubic-bezier `[x1, y1, x2, y2]`. Zero value selects linear easing.
::

::param-field
+++
name = "Curve"
type = 'func(float32) float32'
+++
Optional arbitrary normalized curve `f(u)` for `u` in `[0..1]`; baked into a 65-sample pointer-free LUT when started.
::

::param-field
+++
name = "Instant"
type = 'bool'
default = "false"
+++
Snaps directly to target.
::

::param-field
+++
name = "NoProportionalReverse"
type = 'bool'
default = "false"
+++
Disables proportional duration scaling on mid-flight reversals.
::

#### Built-in Easing Curves & Transition Presets

| Function | Value / Description |
| --- | --- |
| `EaseStandard()` | `[4]float32{0.2, 0.0, 0.0, 1.0}` — fast-out, slow-in desktop standard |
| `EaseInOut()` | `[4]float32{0.42, 0.0, 0.58, 1.0}` — symmetric ease-in-out |
| `EaseOutCubic()` | `[4]float32{0.33, 1.0, 0.68, 1.0}` — crisp ease-out |
| `motion.DefaultTransitionSpec()` / `ui.TransitionDefault()` | `180ms` with `EaseStandard()` |
| `ui.TransitionInstant()` | `TransitionSpec{Instant: true}` |

Key methods on `*motion.TransitionState`: `motion.NewTransitionState(initial)`, `Value()`, `Target()`, `Active()`, `Spec()`, `Initialized()`, `SetTarget(target, spec)`, `Snap(val)`, `Step(dt, reducedMotion)`.

### Tweens & Ambient Pacing (`motion.TweenSpec` & `motion.TweenState`)

Tweens run explicit `from -> to` timed waveforms with optional delays, looping (`Repeat: -1` for infinite), ping-pong reversal (`Reverse: true`), and **ambient FPS pacing**.

#### `TweenSpec` Fields

::param-field
+++
name = "Duration"
type = 'time.Duration'
+++
Length of one cycle (`<= 0` snaps to `to`).
::

::param-field
+++
name = "Delay"
type = 'time.Duration'
default = "0"
+++
Initial delay before cycle 0 begins.
::

::param-field
+++
name = "Bezier"
type = '[4]float32'
+++
Cubic-bezier control points when `Curve == nil` and `CurveKind == CurveBezier`.
::

::param-field
+++
name = "Curve"
type = 'func(float32) float32'
+++
Custom easing function baked into a 65-entry pointer-free LUT on `Start`.
::

::param-field
+++
name = "CurveKind"
type = 'motion.CurveKind'
default = "CurveBezier"
+++
`CurveBezier` (default) or `CurveCosine` (`0.5 - 0.5*cos(2*pi*u)`).
::

::param-field
+++
name = "Repeat"
type = 'int'
default = "0"
+++
Additional repetitions after the first cycle (`0` = play once, `-1` = repeat forever).
::

::param-field
+++
name = "Reverse"
type = 'bool'
default = "false"
+++
Reverses odd cycles (ping-pong).
::

::param-field
+++
name = "Instant"
type = 'bool'
default = "false"
+++
Jumps straight to `to`.
::

::param-field
+++
name = "Cadence"
type = 'motion.Cadence'
default = "CadenceDefault"
+++
`CadenceDefault` (native display refresh) or `CadenceAmbient` (caps at `motion.AmbientFPS = 30` Hz to save battery on decorative pulses/spinners).
::

::param-field
+++
name = "MaxFPS"
type = 'float32'
default = "0"
+++
Explicit FPS cap; overrides `Cadence` when `> 0`. Query via `spec.EffectiveFPS()`.
::

Key methods on `*motion.TweenState`: `Start(from, to, spec)`, `Value()`, `Target()`, `Active()`, `Spec()`, `IsAmbientPaced()`, `Snap(val)`, `Step(dt, reducedMotion)`.

## Declarative `ui` Motion Bindings

Package `ui` exposes `ui.Float` — an 8-byte pointer-free handle pointing to an L1 channel (or a static constant via `ui.ConstFloat(v)`). When passed to `Handle.Bind*` or reactive color helpers, `ui.Float` drives GPU scene properties with **zero L2 rebuilds**.

### Creating Animated `ui.Float` Channels

::param-field
+++
name = "ui.Spring"
type = 'func(c *Ctx, target float32, spec SpringSpec, from ...float32) Float'
+++
Allocates a scoped spring channel initialized at `target` (or optional `from[0]`) on first mount, then springs to subsequent `target` changes.
::

::param-field
+++
name = "ui.Transition"
type = 'func(c *Ctx, target float32, spec TransitionSpec, from ...float32) Float'
+++
Scoped master-clock transition channel; starts settled at `target` (or optional `from[0]`) on mount and transitions on subsequent changes.
::

::param-field
+++
name = "ui.Tween"
type = 'func(c *Ctx, active bool, from, to float32, spec motion.TweenSpec, resetKey uint64) Float'
+++
Runs a tween while `active` is true; changing `resetKey` restarts from `from`. When `!active`, rests at `from`.
::

::param-field
+++
name = "ui.Pulse"
type = 'func(c *Ctx, opts PulseOpts) Float'
+++
Convenience infinite cosine pulse (`CadenceAmbient` 30 Hz and `1200ms` period by default).
::

::param-field
+++
name = "ui.StateFloat"
type = 'func(c *Ctx, st *State[float32]) Float'
+++
Binds a `ui.State[float32]` directly to an L1 leaf channel so calling `st.Set(v)` updates the GPU scene without rebuilding the enclosing scope.
::

::param-field
+++
name = "ui.UseSpringState"
type = 'func(c *Ctx, initial float32, spec SpringSpec) *SpringState'
+++
Retains an imperative `*ui.SpringState` (`AnimateTo(target, spec...)`, `Set(v)`, `Float(c)`, `Value()`, `Target()`, `Dispose()`) that can be driven from event handlers or goroutines with zero L2 rebuilds.
::

::param-field
+++
name = "ui.AnimateFloat"
type = 'func(c *Ctx, target float32, spec SpringSpec, from ...float32) float32'
+++
:badge[Escape Hatch]{variant="warning"} Returns a plain `float32` (starting from optional `from[0]` on mount) and marks the current [`ui.Scope`](../core/views-scopes-and-state.md) dirty on every frame while the spring is active. Use only when layout or text must depend on the animated value; prefer `ui.Float` + `Bind*` everywhere else.
::

#### `ui.PulseOpts` Fields

`From`, `To` (`float32`; if both are 0, `From` defaults to `1`), `Period` (`time.Duration`, default `1200ms`), `Delay`, `Cadence` (`motion.Cadence`, default `CadenceAmbient`), `MaxFPS` (`float32`), `Active` (`bool`), `ResetKey` (`uint64`).

### Derived L1 Expression Graphs (`ui.Float` & `ui.Color`)

You can derive multiple animated outputs from a single spring, transition, or scroll channel. Every operation compiles into an L1 `ChanExpr` node evaluated topologically in `ChannelBank` — still with zero L2 rebuilds:

- **Scalar math**:
  - `ui.Lerp(c, a, b, t)` — linear interpolation `a + (b-a)*t`
  - `f.Clamp(c, lo, hi)` / `ui.Clamp(c, f, lo, hi)`
  - `f.Smoothstep(c, edge0, edge1)` / `ui.Smoothstep(c, edge0, edge1, f)`
  - `f.Mul(c, k)` / `ui.Mul(c, a, b)`
  - `f.Add(c, d)` / `ui.Add(c, a, b)`
  - `f.Remap(c, inMin, inMax, outMin, outMax)`
- **Reactive color expressions** (pass directly to `Handle.Bg` or `Handle.Fg`):
  - `ui.Mix(c, colorA, colorB, t, space...)` — interpolates between two colors (`ui.MixOklab` perceptual default, or `ui.MixSRGB`)
  - `ui.WithAlpha(c, col, alphaFloat)` — sets absolute alpha from a `ui.Float`
  - `ui.ScaleAlpha(c, col, factorFloat)` — multiplies existing alpha by a `ui.Float`
  - `ui.StateColor(c, st)` — binds a `*ui.State[ui.Color]` directly as a leaf color update

### Binding Channels to `ui.Handle`

| Handle Method | Animated Property |
| --- | --- |
| `h.BindOpacity(alpha Float)` | Layer opacity in `[0..1]` |
| `h.BindTranslate(x, y Float)` | 2D translation in DIPs |
| `h.BindTranslateX(x Float)` / `h.BindTranslateY(y Float)` | Single-axis translation in DIPs |
| `h.BindScale(s Float)` / `h.BindScaleXY(sx, sy Float)` | Uniform or independent X/Y scale (around `TransformOrigin`) |
| `h.BindScaleX(sx Float)` / `h.BindScaleY(sy Float)` | Single-axis scale |
| `h.BindRotate(rad Float)` | 2D rotation in radians (around `TransformOrigin`) |
| `h.BindSize(w, h Float)` / `h.BindWidth(w Float)` / `h.BindHeight(h Float)` | GPU box/clip dimensions without re-running L2 layout |
| `h.Bg(ui.Mix(c, a, b, t))` / `h.Fg(ui.Mix(c, a, b, t))` | Fill or text color interpolation |

### Example: Zero-Rebuild Card Expand & Color Shift

```go [animated_badge.go]
func AnimatedBadge(c *ui.Ctx, active *ui.State[bool]) ui.Handle {
    on := active.Get(c)
    target := float32(0)
    if on {
        target = 1
    }

    // One L1 spring drives scale, Y lift, opacity, and Oklab background color.
    t := ui.Spring(c, target, ui.SpringSnappy())
    liftY := ui.Lerp(c, 0, -4, t)
    scale := ui.Lerp(c, 0.96, 1.0, t)
    bg := ui.Mix(c, ui.Hex(0x1E293B), ui.Hex(0x2563EB), t)

    return ui.Row(c).
        PadXY(14, 8).
        Radius(8).
        Bg(bg).
        TransformOrigin(0.5, 0.5).
        BindTranslateY(liftY).
        BindScale(scale).
        OnClick(func(*ui.InputEvent) {
            active.Set(!active.Peek())
        }).
        Body(func() {
            ui.Text(c, "Boost", ui.TextStyle{Size: 13}).Fg(ui.Hex(0xF8FAFC))
        })
}
```

### Observing Channel Settlement (`ui.OnSettle`)

When you need a one-shot callback after an L1 channel finishes settling (for example, to trigger a follow-up step or clear transient state), attach `ui.OnSettle(c, f, fn)`:

```go [on_settle.go]
progress := ui.Spring(c, target, ui.SpringGentle())
ui.OnSettle(c, progress, func() {
    // Fires once when progress reaches its current target and stops animating.
})
```

`OnSettle` arms L1's settle notification only while the channel is active and cleans up automatically when the enclosing scope unmounts.

## Interactive Hover and Press States

This is the canonical guide for **`Handle.Interactive`**, **`Handle.InteractiveOpts`**, **`ui.Style`**, and **`ui.Group`** hover animation.

::callout
+++
type = "info"
title = "L1 Transient Hover Leasing (zero idle channel cost)"
+++
Allocating persistent animation channels for every hoverable row in a 10,000-row table or button-dense toolbar would waste memory and CPU. With Etch's **L1 Transient Hover Leasing**:

- At rest, an `Interactive` node allocates **zero** `ChannelBank` slots (`ActiveHoverLeases == 0`).
- When the pointer enters the node's hit chain, L1 dynamically leases a temporary `motion.SpringState` for that node, animates its `Bg`, `Fg`, `Border`, and/or `Opacity` directly in the GPU scene, and **retires and frees the lease** as soon as the pointer leaves and the return spring settles back to `0`.
- L2 never rebuilds on hover enter or leave.
::

### `ui.Style` & `ui.InteractiveOpts`

`ui.Style` is a compact, pointer-free value bundle built fluently from `ui.Style{}`:

| Method | Description |
| --- | --- |
| `Style{}.Bg(col)` | Target hovered background color (captures build-time RGBA) |
| `Style{}.Fg(col)` | Target hovered foreground/text color |
| `Style{}.Border(b)` | Target hovered border color (gradient `Border.Brush` is not carried in `Style`) |
| `Style{}.Opacity(a)` | Target hovered layer opacity in `[0..1]` |
| `Style{}.HoverOut(sp)` | Asymmetric return spring when pointer leaves |
| `Style{}.SuppressHover(on)` | Suppresses hover application (e.g. while pressed) while preserving the lease |
| `Style.Merge(over)` | Overlays fields set in `over` onto `s` |

Use `Handle.Interactive(spec, spring...)` for symmetric hover springs (omitting `spring` snaps instantaneously), or `Handle.InteractiveOpts(opts)` for asymmetric enter/exit springs and press suppression:

```go [interactive_button.go]
btn := ui.Row(c).
    PadXY(12, 8).
    Radius(6).
    Bg(ui.Hex(0x1E293B)).
    Border(ui.Stroke(1, ui.Hex(0x334155))).
    InteractiveOpts(ui.InteractiveOpts{
        Hover: ui.Style{}.
            Bg(ui.Hex(0x334155)).
            Border(ui.Stroke(1, ui.Hex(0x60A5FA))),
        HoverIn:  ui.SpringSnappy(),
        HoverOut: ui.SpringGentle(),
        Pressed:  isPressed,
    })
```

### Multi-Node Hover Groups (`ui.Group`, `ui.GroupHover`, `Handle.HoverFloat`)

When hovering a parent card needs to animate a child's transform, opacity, or custom expression (such as revealing an action icon or sliding a chevron) without rebuilding L2:

- **`ui.Group(c, fn, spec...)`**: Wraps `fn` in a container whose pointer-hover chain drives an L1 `Float` in `[0..1]` (`defaultHoverFloatSpring`: stiffness `380`, damping `32`, mass `1`, or custom optional `spec`). Descendants read it with **`ui.GroupHover(c)`**.
- **`h.HoverFloat(spec...)`**: Attaches an L1 hover-driven `Float` `[0..1]` directly to handle `h`.

```go [hover_group.go]
ui.Group(c, func(c *ui.Ctx) {
    h := ui.GroupHover(c)
    ui.Row(c).Gap(8).PadAll(10).Body(func() {
        ui.Text(c, "Open Settings", ui.TextStyle{Size: 14})
        // Slides 4 DIPs right and fades in on parent hover with zero L2 rebuilds
        ui.Text(c, "→", ui.TextStyle{Size: 14}).
            BindOpacity(ui.Lerp(c, 0.4, 1.0, h)).
            BindTranslateX(ui.Lerp(c, 0, 4, h))
    })
})
```

## Respecting `ReduceMotion`

Etch integrates the OS "Reduce Motion" accessibility preference end-to-end:

1. **Automatic L1 snapping**: When `ReduceMotion` is active on the surface, `motion.SpringState.Step`, `motion.TransitionState.Step`, `motion.TweenState.Step`, `motion.ScrollState.Step`, hover leases, and FLIP transitions immediately snap to their target values with zero velocity.
2. **Reading the preference in L2**: Check `c.Env().Preferences.ReduceMotion` when choosing whether to disable decorative motion, cursor blinking, or auto-playing effects:

```go [reduce_motion.go]
spec := ui.SpringSnappy()
if c.Env().Preferences.ReduceMotion {
    spec.Instant = true
}
```

3. **View-level override**: Pass `ReducedMotion: &flag` in `ui.ViewOptions` (or `uitest.TestViewOptions`) to force reduced motion on or off regardless of host OS settings.

## Testing & Controlling Motion Clocks

Etch provides deterministic clock control in both headless unit tests and live [`go tool etch dev`](../tooling-and-testing/live-mode-and-devtools.md) sessions.

:::tabs{group="motion-clock" label="Motion clock control"}
::tab{label="Headless (ui/uitest)" value="uitest" badge="Go"}
In tests, `uitest.TestView` owns a virtual clock so animations are 100% deterministic with zero `time.Sleep`:

```go [motion_test.go]
tv, err := uitest.NewTestView(myRoot, uitest.TestViewOptions{
    Width:  400,
    Height: 300,
})
if err != nil {
    t.Fatal(err)
}
defer tv.Close()

tv.StepFrame(0) // initial commit
tv.ClickTestID(t, "toggle-btn")

// Step an exact duration to inspect mid-flight state:
tv.StepFrame(16 * time.Millisecond)

// Or run frames until all active channels, hover leases, and timers settle:
frames := tv.Settle(120)
_ = frames

status := tv.IdleStatus()
if !status.Idle || status.ActiveChannels != 0 || status.ActiveHoverLeases != 0 {
    t.Fatalf("expected settled idle view, got %+v", status)
}
```

To test reduced-motion behavior dynamically inside a test:

```go [reduced_motion_test.go]
rm := true
tv.OverrideEnv(uitest.EnvOverride{ReduceMotion: &rm})
```
::
::tab{label="Live CLI (go tool etch ctl)" value="ctl" badge="CLI"}
While inspecting a running `go tool etch dev` app, you can inspect active tracks, slow down time, pause the motion clock, and single-step frames from the CLI:

```sh [motion_ctl.sh]
# Inspect paused state, time scale, reduced motion, active tracks, and hover leases
go tool etch ctl motion status

# Pause all L1 motion and step forward deterministically by 16ms
go tool etch ctl motion pause
go tool etch ctl motion step 16ms

# Run animations at 25% speed (slow motion)
go tool etch ctl motion resume
go tool etch ctl motion scale 0.25

# Toggle reduced motion at runtime
go tool etch ctl motion reduced true

# Reset clock scale (1.0), unpause, and restore defaults
go tool etch ctl motion reset
```
::
:::

## Common Pitfalls & Production Checklist

| Pitfall / Limit | What Happens in Etch | Recommended Pattern |
| --- | --- | --- |
| **Per-scope expression caps (`511` color / `1,023` float)** | Each `ui.Scope` / `ui.Memo` scratch table encodes up to **511** reactive color expressions (`ui.Mix`, `ui.WithAlpha`, `ui.ScaleAlpha`, `ui.StateColor`) and **1,023** reactive float expressions (`ui.Lerp`, `Clamp`, `Smoothstep`, `Mul`, `Add`, `Remap`, `ScrollState.Offset*`). Exceeding a scope's cap silently degrades extra expressions to static build-time values. | Keep per-row animated bindings inside `ui.Key` / `ui.Scope` boundaries (or use `Handle.Interactive`, which allocates zero idle channels) rather than building thousands of expressions in one flat scope. |
| **Driving 120 Hz animations through `ui.State.Set` or root `ui.AnimateFloat`** | Calling `state.Set(...)` on a timer or reading `ui.AnimateFloat` in a parent scope forces full L2 rebuilds every frame, defeating `ChannelBank`. | Drive transforms, opacity, size, and color through `ui.Float` (`ui.Spring`, `ui.Transition`, `ui.Tween`, `ui.UseSpringState`, `ui.StateFloat`) + `Handle.Bind*` or `Handle.Interactive`. Confine `ui.AnimateFloat` inside a small `ui.Scope` only when text or layout geometry truly depends on the value. |
| **Forgetting `.ForDIP()` on pixel/DIP springs** | Default `SpringSpec` settle tolerances (`SettleEps: 0.0005`, `VelocityEps: 0.001`) assume normalized `[0..1]` channels. Using them on `0..400` DIP translations burns sub-pixel tail frames before settling. | Always call `spec.ForDIP()` (`SettleEps: 0.25` DIP, `VelocityEps: 1.0` DIP/s) on position and size springs. |
| **Live frame `dt` clamped to `[1ms, 33ms]`** | On live surfaces, `View` clamps per-frame `dt` to `[1ms, 33ms]` (`ui/view.go`) so window drags, sleep/wake, or GC stalls never explode spring integrators. Do not assume wall-clock elapsed time equals accumulated animation `dt` after a stall. | For real-time clocks or media scrubbers, derive progress from wall time / timestamps rather than counting spring frames; in tests, step explicitly via `tv.StepFrame(dt)`. |
| **Ignoring `c.Env().Preferences.ReduceMotion` in decorative loops** | L1 springs, transitions, tweens, scroll physics, hover leases, and FLIP snap automatically under OS Reduce Motion, but L2 code that gates decorative pulses or custom canvas loops still runs unless checked. | Check `c.Env().Preferences.ReduceMotion` to disable decorative `ui.Pulse` / ambient loops (`c.Env()` automatically subscribes the enclosing `Scope`/`Memo` to preference updates). |
| **Unpaced decorative loops pinning 120 Hz** | An infinite `ui.Tween` with `CadenceDefault` wakes the GPU at full ProMotion/120+ Hz even when the user is idle. | Use `ui.Pulse` (defaults to `motion.CadenceAmbient` = 30 Hz) or set `Cadence: motion.CadenceAmbient` / explicit `MaxFPS` on decorative spinners and glows. |

::callout
+++
type = "important"
title = "Production Checklist"
+++
- **Verify zero idle burn in `uitest`:** After `tv.Settle(120)`, assert `status := tv.IdleStatus()` has `status.Idle == true`, `status.ActiveChannels == 0`, and `status.ActiveHoverLeases == 0`.
- **Test Reduce Motion:** Run key interactions with `uitest.EnvOverride{ReduceMotion: &on}` and confirm animations settle in 1 frame with zero visual artifacts.
- **Inspect live tracks:** Run `go tool etch ctl motion status` while the app sits idle to ensure no forgotten infinite tween or unsettled spring is keeping the render loop awake.
::

## See Also

- [Presence & Layout Transitions (FLIP)](./presence-and-flip.md) — Mount/unmount animations and declarative FLIP choreography
- [Scroll, Pan, Sticky & Panes](./scroll-and-pan.md) — Scroll physics and scroll-linked `ui.Float` channels
- [Architecture](../getting-started/architecture.md) — L1 `Surface` and `ChannelBank` internals
- [Testing with `uitest`](../tooling-and-testing/testing-with-uitest.md) — Full `TestView` API and golden-image testing
- [`ctl` Automation & Probing](../tooling-and-testing/ctl-automation-and-probing.md) — Complete `go tool etch ctl motion` and diagnostics reference
- [API Reference: `motion`](../../reference/motion-and-testing-api.md) & [`ui` Motion Bindings](../../reference/etch-and-ui-api.md) — Exact specs, steppers, and `Bind*` signatures
- [Notes App Tutorial](../getting-started/tutorial-notes-app.md) — Using `ui.Spring`, `ui.Presence`, and `LayoutTransition` together
