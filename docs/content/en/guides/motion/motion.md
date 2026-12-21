+++
title = "Motion and L1 ChannelBank"
nav_title = "Springs and Motion"
description = "Display-refresh implicit animations, unified interactive states, springs, transitions, tweens, derived expressions, and deterministic clock testing with zero L2 rebuilds."
badge = "L1"
+++

# Motion and L1 ChannelBank

Implicit property animations (`Node.Animate`), unified hover/press/focus states (`Node.Interactive`), springs, transitions, tweens, scroll offsets, and derived math expressions execute inside `ChannelBank` :badge[L1]{variant="tip"} at display refresh rate with **zero L2 rebuilds** and zero GC write barriers.

## Compositor Stepping and Channel Flow

L2 allocates channel IDs once during build and writes lightweight bind records into `SceneMeta`. On every vsync tick, L1 steps only active slots, evaluates the topologically sorted expression graph, patches `Transform2D` / `LayerOps.Opacity` / `Item` colors in place, and marks only projected bounding rects dirty.

::blueprint
+++
label = "L2 ui Scope binds persistent channel IDs once. L1 ChannelBank steps pointer-free motion tracks and expression nodes on vsync, patches the GPU scene in place, and submits only dirty rects to L0. OnSettle and Presence wake L2 once when a track finishes."
grid = [56, 15.5]
parts = [
  { id = "l2", at = [0.5, 4.5], size = [10, 4.2], label = "L2 ui Scope", note = "builds once" },
  { id = "cb", kind = "region", at = [14.5, 1.4], size = [20.5, 11.4], label = "L1 ChannelBank (pointer-free)" },
  { id = "step", at = [16, 3], size = [17.5, 2.5], label = "Steppers", note = "Spring · Transition · Tween", accent = true },
  { id = "expr", at = [16, 6.4], size = [17.5, 2.5], label = "Expression Graph", note = "Lerp · Clamp · Mix" },
  { id = "lease", at = [16, 9.6], size = [17.5, 2.3], label = "Interactive / Anim Leases", note = "leased on change, freed on settle", fill = "dots" },
  { id = "patch", at = [38.5, 4.5], size = [8.5, 4.2], label = "Scene Patch", note = "dirty rects", accent = true },
  { id = "l0", at = [49.5, 4.5], size = [6, 4.2], label = "L0 GPU", note = "draw", fill = "solid" },
]
wires = [
  { from = "l2.e", to = "step.w", label = "bind ID" },
  { from = "step.s", to = "expr.n", style = "signal" },
  { from = "expr.e", to = "patch.w", style = "signal" },
  { from = "lease.e", to = "patch.s", via = [[42.75, 10.75]], style = "dashed" },
  { from = "patch.e", to = "l0.w", style = "signal" },
  { from = "step.n", to = "l2.n", via = [[24.75, 0.7], [5.5, 0.7]], label = "OnSettle (once)", style = "dashed" },
]
notes = [
  { to = "l0", at = [41, 13.8], text = "Zero L2 runs while active" },
]
+++
::

### Track Cadence and Timing Timeline

::blueprint
+++
label = "Timeline over 400 ms comparing a 120 Hz spring settling, an interrupted transition reversing proportionally, an ambient 30 Hz cosine tween, and a transient interactive lease freeing its slot on settle."
grid = [56, 15.8]
parts = [
  { kind = "label", at = [0.5, 3.2], size = [9, 2], label = "Spring (120 Hz)" },
  { kind = "label", at = [0.5, 6.2], size = [9, 2], label = "Transition" },
  { kind = "label", at = [0.5, 9.2], size = [9, 2], label = "Tween (ambient)" },
  { kind = "label", at = [0.5, 12.2], size = [9, 2], label = "Interactive lease" },
  { id = "sp", kind = "bar", at = [11, 3.2], size = [19, 2], label = "RK4 step", note = "settles at eps", accent = true },
  { id = "sp_idle", kind = "region", at = [30.5, 3.2], size = [24.5, 2], label = "idle (0 CPU)" },
  { id = "tr1", kind = "bar", at = [11, 6.2], size = [9, 2], label = "0 → 0.45", note = "interrupted" },
  { id = "tr2", kind = "bar", at = [20.2, 6.2], size = [9, 2], label = "0.45 → 0", note = "proportional reverse", fill = "hatch" },
  { id = "tw1", kind = "bar", at = [11, 9.2], size = [10, 2], label = "30 Hz", note = "CadenceAmbient", fill = "dots" },
  { id = "tw2", kind = "bar", at = [22, 9.2], size = [10, 2], label = "30 Hz", fill = "dots" },
  { id = "tw3", kind = "bar", at = [33, 9.2], size = [10, 2], label = "30 Hz", fill = "dots" },
  { id = "tw4", kind = "bar", at = [44, 9.2], size = [10, 2], label = "30 Hz", fill = "dots" },
  { id = "hv_off", kind = "region", at = [11, 12.2], size = [8, 2], label = "0 slots" },
  { id = "hv_on", kind = "bar", at = [19.4, 12.2], size = [14.6, 2], label = "leased", note = "enter → leave", accent = true },
  { id = "hv_free", kind = "region", at = [34.4, 12.2], size = [20.6, 2], label = "freed on settle (0 slots)" },
]
marks = [
  { kind = "axis", at = [11, 14.8], to = [55, 14.8], ticks = 4, labels = ["0 ms", "100", "200", "300", "400 ms"] },
]
dims = [
  { from = [11, 2.2], to = [30, 2.2], label = "active window", offset = 0, accent = true },
  { from = [11, 11.4], to = [19, 11.4], label = "at rest", offset = 0 },
]
+++
::

## The `motion` Package: Specs and Steppers

`ekesti.dev/etch/motion` provides pure, deterministic, pointer-free specs and value steppers. Package `ui` re-exports common types and presets (`ui.SpringSpec`, `ui.TransitionSpec`, `ui.SpringSnappy()`, etc.).

### Springs (`motion.SpringSpec` and `motion.SpringState`)

Adaptive-substepped 4th-order Runge-Kutta (RK4) damped oscillator (max 1/240 s substeps, capped at 256 per step) with NaN/Inf sanitization.

::param-field
+++
name = "Stiffness"
type = 'float64'
default = "300"
+++
Spring constant `k`. Values `<= 0` default to `300` (with `Damping = 34` when also `<= 0`).
::

::param-field
+++
name = "Damping"
type = 'float64'
default = "34 (when Stiffness <= 0)"
+++
Damping coefficient `c`, clamped to `>= 0`.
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
Velocity injected when starting from rest or on a `RetargetLateTurn` reversal.
::

::param-field
+++
name = "RetargetMode"
type = 'motion.RetargetMode'
default = "RetargetPreserveVelocity"
+++
`RetargetPreserveVelocity`, `RetargetLateTurn`, or `RetargetResetVelocity` when retargeted mid-flight.
::

::param-field
+++
name = "LateTurnRatio"
type = 'float64'
default = "0.65"
+++
Fraction in `(0, 1)` for `RetargetLateTurn`: resets velocity to `InitialVelocity` if a reversal exceeds this fraction of the prior span.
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
Velocity settle threshold.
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
title = "Call .ForDIP() for pixel/DIP coordinate springs"
+++
Default tolerances target normalized `[0..1]` channels. `spec.ForDIP()` sets `SettleEps: 0.25` DIP and `VelocityEps: 1.0` DIP/s so translation and size springs settle without burning sub-pixel tail frames.
::

| Preset | Stiffness / Damping / Mass | Behavior |
| --- | --- | --- |
| `SpringSnappy()` | `420 / 36 / 1` · `RetargetLateTurn` (`0.65`) | Crisp desktop micro-interactions and hover states |
| `SpringGentle()` | `220 / 28 / 1` · `RetargetPreserveVelocity` | Smooth panels, drawers, and ambient glides |
| `SpringBouncy()` | `340 / 18 / 1` · `RetargetPreserveVelocity` | Underdamped overshoot |
| `SpringCritical()` | `400 / 40 / 1` · `RetargetPreserveVelocity` | Critically damped; fastest approach without overshoot |

```go [spring_state.go]
sp := motion.NewSpringState(0, motion.SpringSnappy().ForDIP())
sp.SetTarget(120, motion.SpringSnappy().ForDIP())

for sp.Active() {
	if sp.Step(16*time.Millisecond, false) {
		_ = sp.Value()
	}
}
```

### Transitions (`motion.TransitionSpec` and `motion.TransitionState`)

Time-based choreography tracks for interruptible state changes. Reversing mid-flight applies **proportional reverse scaling** (reversing from 30% takes 30% of `Duration`) unless `NoProportionalReverse: true`.

::param-field
+++
name = "Duration"
type = 'time.Duration'
+++
Total duration (`<= 0` snaps immediately).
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
Custom normalized curve `f(u)` for `u` in `[0..1]`; baked into a 65-sample pointer-free LUT.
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

| Symbol | Signature / Value | Behavior |
| --- | --- | --- |
| `motion.EaseStandard()` | `[4]float32{0.2, 0.0, 0.0, 1.0}` | Fast-out, slow-in desktop standard |
| `motion.EaseInOut()` | `[4]float32{0.42, 0.0, 0.58, 1.0}` | Symmetric ease-in-out |
| `motion.EaseOutCubic()` | `[4]float32{0.33, 1.0, 0.68, 1.0}` | Crisp ease-out |
| `motion.DefaultTransitionSpec()` | `ui.TransitionDefault()` | `180ms` with `motion.EaseStandard()` |
| `ui.TransitionInstant()` | `TransitionSpec{Instant: true}` | Immediate snap |

### Tweens and Ambient Pacing (`motion.TweenSpec` and `motion.TweenState`)

Explicit `from -> to` waveforms with repeat (`-1` infinite), ping-pong (`Reverse: true`), and battery-friendly **ambient FPS pacing**.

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
Initial delay before cycle 0.
::

::param-field
+++
name = "Bezier"
type = '[4]float32'
+++
Cubic-bezier points when `Curve == nil` and `CurveKind == CurveBezier`.
::

::param-field
+++
name = "Curve"
type = 'func(float32) float32'
+++
Custom easing baked into a 65-entry pointer-free LUT on `Start`.
::

::param-field
+++
name = "CurveKind"
type = 'motion.CurveKind'
default = "CurveBezier"
+++
`CurveBezier`, `CurveCosine` (`0.5 - 0.5*cos(2*pi*u)`), or `CurveStep` (discrete 2-state hold: `0` for `u < 0.5`, `1` for `u >= 0.5`; sleeps VSync between flips).
::

::param-field
+++
name = "Repeat"
type = 'int'
default = "0"
+++
Extra cycles after cycle 0 (`0` = once, `-1` = forever).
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
`CadenceDefault` (native refresh) or `CadenceAmbient` (caps at `motion.AmbientFPS = 30` Hz).
::

::param-field
+++
name = "MaxFPS"
type = 'float32'
default = "0"
+++
Explicit FPS cap; overrides `Cadence` when `> 0`. Read via `spec.EffectiveFPS()`.
::

:::accordion
::accordion-item{title="Standalone value stepper methods (motion package)"}
| Symbol | Signature | Behavior |
| --- | --- | --- |
| `SpringState` | `NewSpringState(init, spec)` · `Value()`, `Target()`, `Velocity()`, `Active()`, `Spec()`, `SetTarget(t, spec)`, `OffsetValue(d)`, `Snap(v)`, `Step(dt, rm)` | Pure RK4 spring stepper |
| `TransitionState` | `NewTransitionState(init)` · `Value()`, `Target()`, `Active()`, `Spec()`, `Initialized()`, `SetTarget(t, spec)`, `Snap(v)`, `Step(dt, rm)` | Interruptible transition stepper |
| `TweenState` | `Start(from, to, spec)` · `Value()`, `Target()`, `Active()`, `Spec()`, `IsAmbientPaced()`, `Snap(v)`, `Step(dt, rm)` | Looped/ambient tween stepper |
::
:::

## Declarative `ui` Motion and Implicit Animation

### Implicit L1 Animation (`Node.Animate`)

For everyday visual and layout transitions, attach `Node.Animate(ui.Anim{...})` to a keyed node instead of manually creating channels. On commit, L1 diffs the previous vs. current committed properties selected by `Anim.Props` (defaulting to `ui.AnimVisual`: `Bg`, `Fg`, `Border`, `Opacity`, `Radius`, `Translate`, `Scale`, `Rotate`, plus optional FLIP `Layout` / `Size`) and leases zero-pointer GPU springs or transitions only while values are in flight (zero idle channels). Pass an explicit `ui.AnimProp` mask such as `Props: ui.AnimBg | ui.AnimBorder` (or `ui.AnimColors`) when you want implicit color/border transitions without hijacking scroll-linked transforms like `TranslateY`. See [Presence and Layout Transitions (FLIP)](./presence-and-flip.md) for full `ui.Anim` and FLIP details.

```go [implicit_animate.go]
bg := ui.Hex(0x1E293B)
scale := float32(1.0)
if selected {
	bg = ui.Hex(0x2563EB)
	scale = 1.03
}
ui.Key(c, item.ID, func() {
	ui.Row(c).
		PadXY(14, 8).
		Radius(8).
		Bg(bg).
		TransformOrigin(0.5, 0.5).
		Scale(scale).
		Animate(ui.Anim{Spring: ui.SpringSnappy(), Layout: true}).
		Body(func() {
			ui.Text(c, item.Label, ui.TextStyle{Size: 13})
		})
})
```

### Creating Animated `ui.Channel` Channels

When you need synchronized multi-node curves, scroll-linked expressions, shader uniforms, or explicit channel graphs, `ui.Channel` is a 12-byte pointer-free comparable handle carrying a persistent generation-checked L1 channel ID (or static constant via `ui.ConstChannel(v)`).

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `ui.Spring` | `func(c *Ctx, target float32, spec SpringSpec, from ...float32) Channel` | Scoped spring channel; initializes at `target` (or `from[0]`) on mount |
| `ui.Transition` | `func(c *Ctx, target float32, spec TransitionSpec, from ...float32) Channel` | Scoped master-clock transition channel |
| `ui.Tween` | `func(c *Ctx, active bool, from, to float32, spec motion.TweenSpec, resetKey uint64) Channel` | Runs while `active`; changing `resetKey` restarts from `from` (use `CurveCosine` + `CadenceAmbient` for 30 Hz pulses, or `CurveStep` for sparse discrete blinks) |
| `f.Value` | `func() float32` | Non-subscribing snapshot of the channel's current value (mirrors `State.Peek`) |
| `f.Observe` | `func(c *Ctx) float32` | :badge[L1 → L2 Bridge]{variant="warning"} Subscribes the calling `ui.Scope` to live L1 channel updates (mirrors `State.Get`); works across child `Scope`/`Memo` boundaries with zero idle wakeups once settled. Confine to a tiny `ui.Scope` only when Go-side layout reflow, formatted text, or procedural `Canvas.Draw` requires it |

::callout
+++
type = "warning"
title = "Default to L1 bindings; confine Channel.Observe(c) to tiny leaf scopes"
+++
Every `ui.Channel` (`ui.Spring`, `ui.Transition`, `ui.Tween`, `ui.Lerp`, `ScrollState.OffsetY`, `PresenceState.Progress`, `Node.HoverChannel`) evaluates inside L1 `ChannelBank` with **zero L2 rebuilds, zero Flexbox relayouts, and zero allocations** at 120–144 Hz. Always bind visuals directly in L1 via:

- **`Node.Bind()`** (`Opacity`, `Radius`, `BorderWidth`, `BorderOpacity`, `TranslateX/Y`, `Scale/ScaleX/ScaleY`, `Rotate`, `Width`, `Height`)
- **`ui.Mix`** on `.Bg(...)`, `.Fg(...)`, and `.Border(ui.Border{Color: ui.Mix(...)})` / `ui.Stroke(w, ui.Mix(...))`
- **`ui.ShaderOpts.UniformChannels`** (`[3][4]ui.Channel`) for custom WGSL shader uniforms
- **`Node.Animate`** (with selective `Props` mask) and **`Node.Interactive`**

Reserve `ch.Observe(c)` for the rare cases that genuinely need Go values per frame — continuous layout reflow, animated formatted text (e.g. rolling numbers), or procedural `Canvas.Draw` — and wrap **only** that leaf in a tiny `ui.Scope`. Calling `ch.Observe(c)` in a large or root scope triggers the automatic `l2_anim_heavy_scope` DevWarning.
::

```go [observe_leaf.go]
// Parent owns the L1 spring channel; parent never rebuilds while animating.
progress := ui.Spring(c, target, ui.SpringSnappy())

// Only the 1-node rolling counter observes progress in L2:
ui.Scope(c, func(c *ui.Ctx) {
	pct := progress.Observe(c) * 100
	ui.Text(c, fmt.Sprintf("%.0f%%", pct), ui.TextStyle{Size: 13})
})
```

### Expression Graphs and `Node.Bind()`

All operations compile into L1 `ChanExpr` nodes evaluated topologically inside `ChannelBank` — zero L2 rebuilds. Call `h.Bind()` to obtain a zero-allocation `ui.NodeBindings` value wrapper for binding `ui.Channel` channels to GPU properties.

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `ui.Lerp` | `func(c *Ctx, a, b float32, t Channel) Channel` | Linear interpolation `a + (b-a)*t` |
| `f.Clamp` | `func(c *Ctx, lo, hi float32) Channel` | Clamps channel value to `[lo, hi]` |
| `f.Smoothstep` | `func(c *Ctx, edge0, edge1 float32) Channel` | Hermite smoothstep in `[0..1]` |
| `f.Add` / `f.Mul` / `f.Div` | `Add(c, d)` / `Mul(c, k)` / `Div(c, d)` | Scalar arithmetic on a channel (`ui.Div`, `ui.Recip` for channel division) |
| `f.Remap` | `func(c *Ctx, inMin, inMax, outMin, outMax float32) Channel` | Affine range remap |
| `ui.Mix` | `func(c *Ctx, a, b Color, t Channel, spaceOpt ...MixSpace) Color` | Color interpolation (`ui.MixOklab` default, or `ui.MixSRGB`) for `.Bg(...)`, `.Fg(...)`, and `.Border(ui.Border{Color: ui.Mix(...)})` / `ui.Stroke(w, ui.Mix(...))` |
| `ShaderOpts.UniformChannels` | `[3][4]Channel` | Binds channels directly to GPU shader uniform float slots `0..11` in `ui.Shader` and `Canvas.DrawShader` |
| `h.Bind().Opacity` | `func(alpha Channel) NodeBindings` | Layer opacity in `[0..1]` |
| `h.Bind().Radius` | `func(r Channel) NodeBindings` | Corner radius in DIPs |
| `h.Bind().BorderWidth` / `.BorderOpacity` | `func(w Channel)` / `func(alpha Channel)` | Animated border width and border opacity |
| `h.Bind().TranslateX` / `.TranslateY` | `func(x Channel)` / `func(y Channel)` | Single-axis translation in DIPs |
| `h.Bind().Scale` / `.ScaleX` / `.ScaleY` | `func(s Channel)` / `func(sx Channel)` / `func(sy Channel)` | Uniform or independent axis scale around `TransformOrigin` |
| `h.Bind().Rotate` | `func(rad Channel) NodeBindings` | 2D rotation in radians around `TransformOrigin` |
| `h.Bind().Width` / `.Height` | `func(w Channel)` / `func(hF Channel)` | GPU box/clip width or height without L2 layout |

```go [animated_badge.go]
func AnimatedBadge(c *ui.Ctx, active *ui.State[bool]) ui.Node {
	on := active.Get(c)
	target := float32(0)
	if on {
		target = 1
	}

	// One L1 spring drives lift, scale, and Oklab background + border colors.
	t := ui.Spring(c, target, ui.SpringSnappy())
	liftY := ui.Lerp(c, 0, -4, t)
	scale := ui.Lerp(c, 0.96, 1.0, t)
	bg := ui.Mix(c, ui.Hex(0x1E293B), ui.Hex(0x2563EB), t)
	border := ui.Mix(c, ui.Hex(0x334155), ui.Hex(0x60A5FA), t)

	h := ui.Row(c).
		PadXY(14, 8).
		Radius(8).
		Bg(bg).
		Border(ui.Stroke(1, border)).
		TransformOrigin(0.5, 0.5).
		OnClick(func(*ui.InputEvent) {
			active.Set(!active.Peek())
		})
	h.Bind().TranslateY(liftY).Scale(scale)
	return h.Body(func() {
		ui.Text(c, "Boost", ui.TextStyle{Size: 13}).Fg(ui.Hex(0xF8FAFC))
	})
}
```

### Observing Settlement (`ui.OnSettle`)

```go [on_settle.go]
progress := ui.Spring(c, target, ui.SpringGentle())
ui.OnSettle(c, progress, func() {
	// Fires once when progress reaches its current target and stops animating.
})
```

Arms L1's settle notification only while active and cleans up automatically on scope unmount.

## Interactive Hover, Press and Focus States

::callout
+++
type = "info"
title = "L1 Transient Interactive Leasing (0 idle slots)"
+++
At rest, `Node.Interactive(ui.Interactive{...})` allocates **zero `ChannelBank` slots** (`ActiveInteractiveLeaseCount() == 0`). Entering, pressing, or keyboard-focusing (`FocusVisible`) the node leases temporary `motion.SpringState` slots independently for `Hover`, `Press`, and `Focus`, animates `Bg`, `Fg`, `Border`, `Opacity`, `Scale`/`ScaleXY`, and `Translate`/`TranslateX`/`TranslateY` in the GPU scene, and **frees the lease** as soon as the return spring settles to `0`.
::

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `h.Interactive` | `func(spec Interactive) Node` | Attaches unified `ui.Interactive{Hover, Press, Focus, Spring, Source}` L1 leases |
| `Visual{}.Bg` | `func(col Color) Visual` | Target background color (captures build-time RGBA) |
| `Visual{}.Fg` | `func(col Color) Visual` | Target foreground/text color |
| `Visual{}.Border` | `func(b Border) Visual` | Target border color (gradient `Border.Brush` omitted) |
| `Visual{}.Opacity` | `func(a float32) Visual` | Target layer opacity in `[0..1]` |
| `Visual{}.Scale` / `.ScaleXY` | `func(v float32)` / `func(sx, sy float32)` | Target uniform or per-axis scale around `TransformOrigin` |
| `Visual{}.Translate` / `X` / `Y` | `func(dx, dy float32)` / `func(d float32)` | Target 2D or single-axis translation in DIPs |
| `Visual{}.HoverOut` | `func(sp SpringSpec) Visual` | Asymmetric return spring on pointer exit |
| `Visual{}.SuppressHover` | `func(on bool) Visual` | Suppresses hover while keeping the lease alive |
| `Style.Merge` | `func(over Style) Visual` | Overlays fields set in `over` onto receiver |

```go [interactive_button.go]
btn := ui.Row(c).
	PadXY(12, 8).
	Radius(6).
	Bg(ui.Hex(0x1E293B)).
	Border(ui.Stroke(1, ui.Hex(0x334155))).
	TransformOrigin(0.5, 0.5).
	Interactive(ui.Interactive{
		Hover: ui.Visual{}.
			Bg(ui.Hex(0x334155)).
			Border(ui.Stroke(1, ui.Hex(0x60A5FA))).
			HoverOut(ui.SpringGentle()),
		Press: ui.Visual{}.
			Bg(ui.Hex(0x1D4ED8)).
			Scale(0.97),
		Focus: ui.Visual{}.
			Border(ui.Stroke(2, ui.Hex(0x93C5FD))),
		Spring: ui.SpringSnappy(),
	})
```

### Hover-Driven Custom Expressions (`Node.HoverChannel`)

When a hover on one container needs to drive arbitrary derived expressions on descendants, attach `h.HoverChannel(spec ...SpringSpec) Channel` to the container and pass that `ui.Channel` to child `Bind()` calls:

```go [hover_float.go]
row := ui.Row(c).Gap(8).PadAll(10)
hover := row.HoverChannel(ui.SpringSnappy())
row.Body(func() {
	ui.Text(c, "Open Settings", ui.TextStyle{Size: 14})
	arrow := ui.Text(c, "→", ui.TextStyle{Size: 14})
	arrow.Bind().
		Opacity(ui.Lerp(c, 0.4, 1.0, hover)).
		TranslateX(ui.Lerp(c, 0, 4, hover))
})
```

## Respecting `ReduceMotion`

1. **L1 auto-snap**: `SpringState`, `TransitionState`, `TweenState`, `ScrollState`, interactive leases, and implicit `Animate` / FLIP snap immediately to target with zero velocity.
2. **L2 check**: Gate decorative loops or cursor blinking on `c.Env().Preferences.ReduceMotion` (automatically subscribes the enclosing scope).
3. **Root override**: Pass `ReducedMotion: &flag` in `ui.RootOpts` or `uitest.TestRootOpts`.

```go [reduce_motion.go]
spec := ui.SpringSnappy()
if c.Env().Preferences.ReduceMotion {
	spec.Instant = true
}
```

## Controlling Motion Clocks

:::tabs{group="motion-clock" label="Motion clock control"}
::tab{label="Headless (ui/uitest)" value="uitest" badge="Go"}
```go [motion_test.go]
tv, err := uitest.NewTestRoot(myRoot, uitest.TestRootOpts{
	Width:  400,
	Height: 300,
})
if err != nil {
	t.Fatal(err)
}
defer tv.Close()

tv.StepFrame(0) // initial commit
tv.ClickTestID(t, "toggle-btn")
tv.StepFrame(16 * time.Millisecond) // mid-flight frame

_ = tv.Settle(120)
status := tv.IdleStatus()
if !status.Idle || status.ActiveChannels != 0 || status.ActiveInteractiveLeases != 0 {
	t.Fatalf("expected settled idle root, got %+v", status)
}
```

```go [reduced_motion_test.go]
rm := true
tv.OverrideEnv(uitest.EnvOverride{ReduceMotion: &rm})
```
::
::tab{label="Live CLI (go tool etch ctl)" value="ctl" badge="CLI"}
```sh [motion_ctl.sh]
go tool etch ctl motion status        # paused, scale, reduced motion, active tracks/leases
go tool etch ctl motion pause
go tool etch ctl motion step 16ms
go tool etch ctl motion resume
go tool etch ctl motion scale 0.25    # slow motion
go tool etch ctl motion reduced true
go tool etch ctl motion reset
```
::
:::

## Pitfalls and Limits

| Pitfall | Effect | Fix |
| --- | --- | --- |
| **Scope expression caps** (`511` color / `1,023` channel) | Extra reactive `ui.Mix`/`ui.Lerp`/etc. inside one flat `Scope`/`Memo` silently degrade to static values (`allocScopedExpr` returns `0`). | Split rows into `ui.Key` / `ui.Scope` boundaries or use `Node.Interactive`. |
| **`ui.State.Set` / heavy-scope `Channel.Observe(c)` at 120 Hz** | Rebuilds L2 every frame, bypassing `ChannelBank` (triggers `l2_anim_heavy_scope` or `frequent_root_rebuild` DevWarnings). | Use `Node.Animate` (with `Props` filter), `Node.Interactive`, `ui.Channel` + `h.Bind()` / `ui.Mix` / `ShaderOpts.UniformChannels`; confine `ch.Observe(c)` to a tiny leaf `ui.Scope` only when layout/text/Draw depends on it. |
| **Missing `.ForDIP()` on pixel springs** | Unit `[0..1]` tolerances burn tail frames on `0..400` DIP moves. | Call `spec.ForDIP()` (`SettleEps: 0.25`, `VelocityEps: 1.0`). |
| **Frame `dt` clamp (`[1ms, 33ms]`)** | Live `Root` clamps `dt` in `ui/view.go` so stalls never explode integrators. | Base wall clocks/scrubbers on timestamps, not accumulated spring frames. |
| **Unpaced infinite tweens** | `CadenceDefault` pins the GPU at 120+ Hz when idle. | Use `ui.Tween` with `Cadence: motion.CadenceAmbient` (30 Hz) or explicit `MaxFPS`. |

::callout
+++
type = "important"
title = "Idle verification"
+++
After `tv.Settle(120)` in `uitest`, assert `Idle == true`, `ActiveChannels == 0`, and `ActiveInteractiveLeases == 0`. In live runs, verify with `go tool etch ctl motion status`.
::
