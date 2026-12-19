+++
title = "Troubleshooting & FAQ"
nav_title = "Troubleshooting & FAQ"
description = "Fast root-cause diagnoses and fixes for Etch 1.0 scroll containers, 0px or overflowing boxes, stale UI updates, state resets, blank windows, and all 6 runtime DevWarning codes."
+++

# Troubleshooting & FAQ

Root causes and fixes for layout, reactivity, lifecycle, blank windows, and runtime `DevWarning` codes.

## 1. Why didn't my `.Scroll()` container scroll?

There are two common layout causes—both come from how Etch's layout pass solves scroll containers (`ui/layout.go`).

### Cause A: Unbounded (`Auto` / `Hug`) scroll container or ancestor

If a vertical `.Scroll()` container (or an enclosing `ui.Col`) has height `ui.Auto` or `ui.Hug`, Etch sizes the container to hug its children (`h = contentH`). Because the viewport height equals the content height, `maxScroll == 0`—so it never scrolls (and `ui.For` deferred virtualization is also disabled).

**Fix:** Give the scroll container a bounded extent on the scroll axis—either a fixed pixel size (`H(ui.Px(320))`), a max limit (`MaxH(ui.Px(400))`), or `H(ui.Flex(1))` inside a bounded `.Fill()` parent:

```go [scroll_viewport.go]
// Bounded root -> bounded scroll viewport -> scrolls and virtualizes ui.For cleanly.
ui.Col(c).Fill().Body(func() {
	ui.Text(c, "Header").H(ui.Px(40))
	ui.Col(c).W(ui.Fill).H(ui.Flex(1)).Scroll(scrollState).Body(func() {
		// Children sized by Auto/Hug/Px on the vertical axis
	})
})
```

### Cause B: `Fill`, `Pct(...)`, or `ui.Spacer` inside a scroll container (:hl[`scrollUnbounded = 1e6`]{color="amber"})

Along a container's scroll axis, Etch passes `scrollUnbounded = 1e6` DIP as the available child extent so content can grow past the viewport. Placing `H(ui.Fill)`, `H(ui.Pct(...))`, or `ui.Spacer` inside a vertical `.Scroll()` (or `W(ui.Fill)` / `W(ui.Pct(...))` / `ui.Spacer` inside a horizontal `.Scroll()`) expands that child to :hl[`1,000,000 DIP`]{color="amber"}, making the scroll range gigantic or pushing subsequent content offscreen.

**Fix:** Size direct children of a scroll container with `ui.Auto` / `ui.Hug` or explicit `ui.Px(...)` along the scroll axis. Use `ui.Fill` only on the **cross** axis (e.g., `W(ui.Fill)` inside a vertical scroll container).

::callout
+++
type = "note"
title = "Implicit scroll clipping"
+++
`.Scroll(...)` automatically clips content to its bounding rectangle (`ui.ClipRect`). You only need `.Clip(ui.ClipRounded)` if the scroll viewport has rounded corners (`Radius(...)`).
::

## 2. Why is my box 0px, invisible, or overflowing?

Check these four sizing rules first:

| Symptom | Cause | Fix |
| :--- | :--- | :--- |
| Empty `ui.Box(c).Bg(...)` does not appear | `ui.Box` defaults to `Auto` (`0×0` with no children) | Set an explicit size: `.Size(ui.Px(48), ui.Px(48))` or `.Fill()`. |
| Element is 100× wider/taller than expected | `ui.Pct(50)` means **5000%**, not 50%—`Pct` takes a `[0, 1]` fraction | Pass `ui.Pct(0.5)` for 50%. |
| Fixed/text child overflows its `Row`/`Col` instead of shrinking | Etch defaults to **`Shrink(0)`** (unlike CSS Flexbox's `flex-shrink: 1`) | Add `.Shrink(1)` (and `.Ellipsis()` on `ui.Text` if truncating). |
| `ui.Fill` or `ui.Flex(1)` child collapses to `0px` | Unlike CSS `min-width: auto`, `Fill`/`Flex` children start at `MinW`/`MinH` (`0`) and auto-inherit `shrink = flex`; inside an `Auto`-sized parent, `Fill`/`Spacer` also resolves to `0` | Set `.MinW(ui.Px(...))` / `.MinH(ui.Px(...))` on flexible children, and ensure the parent has a bounded size. |

### Run the Built-In Layout Auditor

While running `go tool etch dev`, run `go tool etch ctl audit layout` from a second terminal to catch invisible and overflowing nodes automatically (with exact file:line callsites):

```sh [terminal]
go tool etch ctl audit layout
```

It flags four layout issue kinds:
- `invalid_bounds` — `NaN` or negative width/height.
- `zero_size` — interactive node collapsed to `0px` width or height.
- `parent_overflow` — child exceeds an unclipped, non-scrolling parent by `> 1.5 DIP`.
- `clipped_empty` — visible interactive node completely clipped outside the viewport.

## 3. Why didn't my UI update?

When state changes but the screen stays stale, one of these five causes is almost always responsible:

1. **Read `st.Peek()` instead of `st.Get(c)` inside a builder:** `Peek()` reads the current value *without* subscribing the enclosing `ui.Scope`. Use `st.Get(c)` inside builders, and reserve `st.Peek()` for event handlers, goroutines, or non-UI code.
2. **Mutated a plain Go struct read inside `ui.Memo` or `ui.For`:** Clean `ui.Memo` and `ui.For` item scopes are skipped when their `deps` (or key) and subscribed `ui.State` / `ui.ContextKey` / `Env` values haven't changed. Store mutable fields in `ui.State[T]`{.ts-type}, include changed props in `ui.Memo`'s `deps`, or use `ui.Scope(c, fn)` when you want parent rebuilds to pass fresh Go props.
3. **Mutated a slice or map in place:** Mutating elements of a slice or map backing store and passing the same header to `st.Set(...)` can miss updates or race with readers. Always clone slices/maps before mutating (e.g., `next := slices.Clone(st.Peek())`), or mutate inside `st.Update(func(v *T) { ... })` / call `st.Touch()`.
4. **`st.Set(v)` equality no-op:** For comparable types `T`, calling `st.Set(v)` with a value equal to the current value is an intentional no-op and does not wake scopes. Call `st.Touch()` if you explicitly need to force a rebuild.
5. **Captured changing parent props inside `ui.Memo(c, struct{}{}, fn)`:** Unlike `ui.Scope(c, fn)` (which always re-runs when its parent rebuilds), `ui.Memo` skips `fn` whenever `deps == prevDeps` and inner subscriptions are clean.
   - **Fix:** Include all plain Go parent props read by `fn` inside `ui.Memo`'s comparable `deps` struct, or switch to `ui.Scope(c, fn)`. *(Note: `c.Env()`, `c.TextScale()`, `c.HighContrast()`, `c.Viewport()`, and `c.Scale()` automatically subscribe active `Scope`/`Memo`/`For` scopes.)*

::callout
+++
type = "warning"
title = "Never re-enter State[T].Update on the same State"
+++
`State[T].Update(fn)` holds the state's mutex while `fn` runs. Never call `Peek()`, `Set()`, `Update()`, or `Touch()` on the **same** `State` inside `fn`—it will deadlock immediately.
::

## 4. Why did my state, focus, or scroll reset on re-render?

1. **Allocated state inside a builder with `ui.NewState` / `ui.NewScrollState` / `ui.NewRef`:**
   Constructors named `New*` create a brand-new instance every time the builder runs, wiping out the previous value, scroll offset, or ref binding.
   - **Fix:** For component-local state inside a builder, use `ui.UseState(c, init)`, `ui.UseRef(c)`, or `ui.Use(c, func() *ui.ScrollState { return ui.NewScrollState() })`. Reserve `ui.NewState` / `ui.NewScrollState` for long-lived model structs allocated outside the builder.
2. **Conditional hooks (`ui.Use*`, `ui.UseState`, `ui.Task`, `ui.UseRef`) without `ui.Key`:**
   Hook slots inside a scope are matched by positional call order unless wrapped in an explicit key. Putting `ui.UseState` inside an `if` branch shifts later hook slots when the condition flips, resetting state and emitting a `hook_type_mismatch` dev warning.
   - **Fix:** Either hoist `Use*` calls unconditionally above the `if`, or wrap each conditional branch in a distinct `ui.Key(c, "branch-a", func() { ... })`.
3. **Using slice indices as keys in `ui.For`:**
   Keying items by loop index (`0, 1, 2, ...`) ties retained focus, cursor state, and FLIP animation identity to the slot rather than the item. Inserting or reordering shifts every subsequent item's state.
   - **Fix:** Always key `ui.For` by a stable domain identifier (e.g., `func(n *Note) int { return n.ID }`).

## 5. Why is my window completely blank?

Work through these six checks in order:

:::accordion
::accordion-item{title="1. Hidden: true without calling win.Show()" open=true name="blank-window"}
If you created the window with `etch.WindowOptions{Hidden: true}` (for instance, to wait for initial data), make sure `win.Show()` is actually called (e.g., inside `OnReadyToShow`).
::
::accordion-item{title="2. Transparent: true with an unpainted root" name="blank-window"}
If `WindowOptions.Transparent` is `true`, `ui.Transparent()` is on your root container, and vibrancy/material is unavailable (`c.Env().ShowsMaterial == false`), nothing opaque is drawn. Paint a fallback background when `!c.Env().ShowsMaterial`.
::
::accordion-item{title="3. Root container is 0×0 or a Fill child collapsed" name="blank-window"}
Ensure your root container calls `.Fill()` (`W(ui.Fill).H(ui.Fill)`), and run `go tool etch ctl tree` and `go tool etch ctl audit layout` to verify node bounds are non-zero.
::
::accordion-item{title="4. Custom .etch.wgsl shader failed pipeline creation" name="blank-window"}
On all three GPU backends (Metal, D3D12, Vulkan), if a custom shader fails pipeline creation at runtime (stale/missing generated OS payload, bad entry point, or driver compile error), the draw call is **silently skipped**.

**Fix:** Re-run `go tool etch shaders` before `go build`/`go test`, inspect draws with `go tool etch ctl xray`, and run with `ETCH_VK_VALIDATION=1` (Vulkan) or `ETCH_D3D12_DEBUG=1` (D3D12) to surface driver errors.
::
::accordion-item{title="5. Linux without WAYLAND_DISPLAY" name="blank-window"}
Etch 1.0's Linux OS driver is **Wayland-only** (`xdg-shell`). Running under a pure X11 session or `Xvfb` fails at `etch.App.Run()` with `wayland: connect failed (is WAYLAND_DISPLAY set?)`. Run inside a Wayland session for desktop windows, or use [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) for headless Linux CI.
::
::accordion-item{title="6. GPU / DirectComposition / swapchain initialization error" name="blank-window"}
Etch logs internal backend errors (`"etch: ..."`, `"d3d12: ..."`, `"vulkan: ..."`) through Go's standard `log` package. Check stderr (or call `log.SetOutput(...)` before `etch.App.Run()`), and inspect `go tool etch ctl diag` to see which backend initialized (or if Etch fell back to `software`).
::
:::

## 6. Dev Warning Reference (`emitDevWarning` Codes)

In dev mode (`go tool etch dev`) and headless tests (`ui/uitest`), Etch records structured `DevWarning`s. Inspect live with `go tool etch ctl warnings` and fail CI with `tv.AssertNoDevWarnings(t)`.

::param-field{name="layout_cycle" type="ui/build.go"}
`State.Set` inside `OnLayout` triggered > 3 relayout passes in one frame. Guard writes so they fire only when bounds actually change.
::

::param-field{name="constraint_conflict" type="ui/layout.go"}
`MinW > MaxW`, `MinH > MaxH`, or `NaN` / `Inf` size constraint. Keep `Min <= Max` and all inputs finite.
::

::param-field{name="duplicate_ref" type="ui/ref.go"}
Same `*ui.Ref` bound via `.Ref(r)` to two nodes in one build pass. Allocate one `ui.UseRef(c)` / `ui.NewRef()` per target node.
::

::param-field{name="duplicate_use_key" type="ui/scope.go"}
Two `ui.Use*` calls in the same parent and scope collided on the same key. Add distinct `ui.Key(...)` keys or wrap in `ui.For` / `ui.Scope`.
::

::param-field{name="hook_type_mismatch" type="ui/scope.go"}
Positional `Use` / `UseState` / `Task` / `UseRef` slot received a different Go type than the previous build (old slot disposed). Wrap conditional branches in `ui.Key(c, ...)`.
::

::param-field{name="duplicate_key" type="ui/reconcile.go"}
Two siblings under the same parent shared the same `ui.Key` / `ui.For` key. Return unique sibling keys.
::

## See Also

- [Quickstart](./quickstart.md) · [Views, Scopes & State](../core/views-scopes-and-state.md) · [Layout](../core/layout.md)
- [Scroll & Pan](../motion-and-kit/scroll-and-pan.md) · [Automation (`ctl`)](../tooling-and-testing/ctl-automation-and-probing.md) · [Testing (`uitest`)](../tooling-and-testing/testing-with-uitest.md) · [Backends](../graphics-and-shaders/backends-and-performance.md)
