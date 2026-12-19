+++
title = "Testing with ui/uitest"
nav_title = "Testing with ui/uitest"
description = "Deterministic headless UI testing with github.com/ekesti/etch/ui/uitest: TestView, node queries, synthetic input and IME, virtual clock settling, MockFlyoutHost, DevWarning checks, and golden-image testing."
badge = "Headless"
+++

# Testing with `ui/uitest`

`github.com/ekesti/etch/ui/uitest` is Etch's public headless UI testing harness :badge[Zero Display Server]{variant="tip"} :badge[Virtual Clock]{variant="info"} :badge[go test]{variant="accent"}. It drives real retained `ui.View` trees, L1 `Surface` layout/hit-testing/motion channels, accessibility trees, OS flyouts, and offscreen rendering deterministically inside standard `go test` suites — with **no OS windows**, **no display server**, and **no live GPU required**.

```go [imports.go]
// Imports used on this page
import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)
```

::callout
+++
type = "note"
title = "Headless Linux CI"
+++
Etch's Linux OS driver is **Wayland-only** (`WAYLAND_DISPLAY` required for live windows) — do **not** run tests under `Xvfb`. Always use `ui/uitest` (`BackendNoop` or `BackendSoftware`) for headless Linux CI; it requires no Wayland compositor or display server. For a complete runnable in-repo example, see [`examples/showcase/showcase_test.go`](https://github.com/ekesti/etch/blob/main/examples/showcase/showcase_test.go) (`go test ./examples/showcase`).
::

---

## Creating a `TestView`

Construct an isolated test surface with `uitest.NewTestView`:

```go [counter_test.go]
package myapp_test

import (
	"fmt"
	"testing"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestCounter(t *testing.T) {
	count := ui.NewState(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.PadAll(12)).Gap(8).Body(func() {
			ui.Box(c).
				Size(ui.Px(140), ui.Px(36)).
				Bg(ui.Hex(0x2563EB)).
				Focusable().
				Cursor(input.CursorPointer).
				TestID("inc-btn").
				Access(ui.Access{
					Role:   input.RoleButton,
					Label:  "Increment",
					TestID: "inc-btn",
				}).
				OnClick(func(*ui.InputEvent) {
					count.Set(count.Peek() + 1)
				}).
				Body(func() {
					ui.Text(c, "Increment", ui.TextStyle{Size: 14})
				})

			ui.Text(c, fmt.Sprintf("Count: %d", count.Get(c)), ui.TextStyle{Size: 14}).
				TestID("count-label")
		})
	}, uitest.TestViewOptions{
		Width:   320,
		Height:  160,
		Scale:   1,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	t.Cleanup(tv.Close)

	tv.StepFrame(0)
	tv.ClickTestID(t, "inc-btn")

	lbl := tv.MustFindByTestID(t, "count-label")
	if lbl.Text != "Count: 1" {
		t.Fatalf("got %q, want %q", lbl.Text, "Count: 1")
	}
	tv.AssertNoDevWarnings(t)
}
```

### `TestViewOptions` & Rendering Backends

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `Width` | `int` | `800` | Logical viewport width in DIPs. |
| `Height` | `int` | `600` | Logical viewport height in DIPs. |
| `Scale` | `float64` | `1` | Display scale factor (e.g. `2` for Retina / HiDPI). |
| `Backend` | `uitest.Backend` | `BackendSoftware` | Offscreen renderer backend. |
| `ReducedMotion` | `*bool` | `nil` | Initial `ReduceMotion` accessibility preference. |
| `RespectTextScale` | `*bool` | `nil` | Whether text respects `Env.Preferences.TextScale`. |
| `Context` | `context.Context` | `nil` | Parent context for [`ui.Task`](../core/views-scopes-and-state.md) goroutines bound to scopes. |
| `DisableTasks` | `bool` | `false` | Suppress `ui.Task` background goroutine launches. |
| `DisableDiagnostics` | `bool` | `false` | Disable `ui.DevView` warning/callsite diagnostics (enabled by default in `uitest`). |

Available `Backend` constants:
- `uitest.BackendSoftware` (`"software"`) :badge[Default]{variant="tip"} — Deterministic CPU software renderer. Ideal for golden-image and parity tests on headless CI.
- `uitest.BackendNoop` (`"noop"`) :badge[Fastest]{variant="accent"} — Skips rasterization entirely. Fastest option for unit tests covering layout, events, state, focus, and accessibility. (Calling `tv.Readback()` or `tv.Screenshot()` on a `BackendNoop` view lazily renders a one-shot software frame.)
- `uitest.BackendMetal` (`"metal"`), `uitest.BackendVulkan` (`"vulkan"`), `uitest.BackendD3D12` (`"d3d12"`) — Hardware offscreen GPU rendering backends where supported (convert from `gfx/gpu.BackendKind` with `uitest.BackendFromGPU(kind)`).

---

## Querying Nodes

All query methods return `uitest.Node`{.ts-type} snapshots containing geometry, identity, text, and accessibility state:

```go [node.go]
package uitest

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type Node struct {
	ID      uint64
	Key     ui.NodeKey
	Role    input.AccessRole
	Label   string
	TestID  string
	Value   string
	Bounds  geom.RectF
	States  input.AccessStates
	Actions input.AccessActions
	Text    string
	Focused bool
}
```

Convenience helpers on `Node`:
- `n.Center() (x, y float64)` — Logical DIP center coordinates.
- `n.IsFocused() bool`
- `n.IsDisabled() bool`
- `n.IsSelected() bool`
- `n.IsChecked() bool`
- `n.IsExpanded() bool`

### Query Methods on `*TestView`

| Method | Matches | Behavior |
| :--- | :--- | :--- |
| `FindByTestID(testID)` / `FindAllByTestID(testID)` / `MustFindByTestID(t, testID)` | Exact `TestID` (from `.TestID(...)` or `ui.Access.TestID`) | Deterministic DFS tree order; `Must*` calls `t.Fatalf` if missing. |
| `FindByRole(role, label)` / `MustFindByRole(t, role, label)` / `FindAllByRole(role)` | Accessibility `input.AccessRole` (and exact `label` if non-empty) | Automatically enables accessibility and syncs the accessibility tree if not already on. |
| `FindByText(substr)` / `FindAllByText(substr)` / `MustFindByText(t, substr)` | Substring match across `Text`, `Label`, or `Value` | Matches both retained UI nodes and virtual accessibility children. |
| `FocusedNode()` | Currently focused node | Returns `(Node, bool)`. |
| `AccessTree()` | Full `*uitest.AccessTree` snapshot | Includes `Nodes`, `Focus`, `Announcements`, and `Alerts`. |
| `Announcements()` / `Alerts()` / `ClearAnnouncements()` | Accessibility live-region notices | Inspect or reset recorded screen-reader announcements and alerts. |
| `TextInputState()` | Active `input.TextInputState` | Inspect IME active state, committed text, selection, and caret. |
| `Cursor()` | Active `input.Cursor` shape | Verify hover cursor changes (e.g. `input.CursorPointer`, `input.CursorText`). |
| `Definitions()` | Recorded `ShowDefinition` lookups | Inspect dictionary lookup invocations triggered by `tv.LookUp(x, y)`. |

Need to inspect low-level retained attributes (e.g., by `ui.NodeKey`, `ui.NodeID`, padding, clip, or rebuild counts)? Access `tv.View().Dev().TreeSnapshot()` directly to inspect every `ui.DevNodeInfo`.

---

## Driving Interactions & Synthetic Events

High-level action helpers advance the virtual clock realistically, dispatch the corresponding input events, and step a `16ms` frame automatically.

### Pointer Actions

| Method | Description |
| :--- | :--- |
| `MoveTo(x, y)` / `Hover(n)` | Move pointer to `(x, y)` DIPs or `n.Center()`. Updates `tv.Cursor()`. |
| `Down(x, y, button...)` / `Up(x, y, button...)` | Dispatch `PointerDown` / `PointerUp` (default button `0`). |
| `ClickAt(x, y)` / `Click(n)` / `ClickTestID(t, testID)` | Primary click (`PointerMove → PointerDown → +16ms → PointerUp → StepFrame`). |
| `RightClickAt(x, y)` / `RightClick(n)` | Secondary (`input.ButtonSecondary`) click. |
| `DoubleClickAt(x, y)` / `DoubleClick(n)` | Two rapid clicks (`Clicks: 1` then `+32ms` `Clicks: 2`). |
| `Drag(fromX, fromY, toX, toY)` | Presses at start, interpolates 4 intermediate `PointerMove` steps (`+16ms` each), releases at end. |
| `Scroll(x, y, dx, dy)` | Moves to `(x, y)` and dispatches a precise `PointerScroll` delta. |
| `LookUp(x, y)` | Dispatches `PointerLookUp` (macOS Force Touch / three-finger tap dictionary lookup). |

### Keyboard, Focus, Text & Accessibility Actions

| Method | Description |
| :--- | :--- |
| `KeyDown(key, mods...)` / `KeyUp(key, mods...)` | Send `KeyPressed` or `KeyReleased` with optional `input.Modifiers`. |
| `PressKey(key, mods...)` | `KeyPressed` followed `+16ms` later by `KeyReleased` (auto-populates `Text` for printable ASCII without Ctrl/Alt/Super). |
| `TypeText(s)` | Deliver committed `TextInput` string `s`. |
| `TypeInto(t, testID, s)` | Click `testID` to focus it, then call `TypeText(s)`. |
| `Focus(key ui.NodeKey)` / `FocusTestID(t, testID)` | Move focus programmatically by `ui.NodeKey` or `TestID`. |
| `Tab(shift bool)` | Send `Tab` (or `Shift+Tab` when `shift == true`). |
| `SetAccessibility(on bool)` | Toggle accessibility tree emission on the test surface. |
| `DispatchAccessAction(id, action)` | Dispatch an assistive action (`input.AccessActionKind`) to node `id`. |

### Low-Level `SendEvent` & `uitest.Event`

For custom gestures, IME composition (`TextComposition`), file/data drag-and-drop (`FileDragOver`, `FileDrop`, `DataDrop`), touch events (`TouchDown`/`TouchMove`/`TouchUp`), pinch zoom (`PointerZoom`), or surface lifecycle events (`SurfaceFocus`, `SurfaceBlur`, `SurfaceLowMemory`), call `tv.SendEvent(ev)` directly:

```go [ime_composition_test.go]
out := tv.SendEvent(uitest.Event{
	Kind:                uitest.TextComposition,
	Text:                "nihon",
	Caret:               5,
	CompositionSelStart: 0,
	CompositionSelEnd:   5,
})
if !out.Consumed() {
	t.Fatal("expected editor to consume IME composition")
}
```

`SendEvent` returns `uitest.EventOutcome`{.ts-type} (`OutcomeIgnored`, `OutcomeHandled`, `OutcomeTextInput`, `OutcomeDeferred`).

### Environment & Viewport Overrides

Test responsive layouts, dark mode, RTL mirroring, and accessibility preferences without rebuilding the `TestView`:

```go [env_override_test.go]
tv.Resize(480, 800, 2.0) // resize DIPs + DPI scale
tv.SetDark(true)
tv.SetRTL(true)
tv.SetTextScale(1.5)
tv.SetHighContrast(true)

// Or apply multiple fields atomically via EnvOverride:
reduce := true
tv.OverrideEnv(uitest.EnvOverride{
	Dark:         &reduce,
	ReduceMotion: &reduce,
})

// Restore original environment
tv.ResetEnvOverrides()
```

---

## Deterministic Virtual Clock, Motion & Async Tasks

`TestView` uses an isolated virtual clock starting at `0`, making spring animations, transitions, and presence lifecycles 100% deterministic across machines and CPU loads.

| Method | Description |
| :--- | :--- |
| `tv.StepFrame(dt time.Duration) bool` | Advances the virtual clock by `dt`, steps L2 rebuilds, L1 [`ChannelBank`](../motion-and-kit/motion.md) springs/tweens/scrolls, and offscreen rendering. Returns `true` if a frame was rendered. |
| `tv.Advance(dt time.Duration) time.Duration` | Advances the virtual clock by `dt` without stepping a frame (useful for simulating delays between input timestamps). |
| `tv.Settle(maxFrames ...int) int` | Repeatedly calls `tv.StepFrame(16 * time.Millisecond)` until `StepFrame` reports no dirty render or `maxFrames` (default `60`) is reached. Returns frames stepped. |
| `tv.IdleStatus() uitest.IdleStatus` | Returns exact activity counters: `Idle`, `ActiveChannels`, `ActiveHoverLeases`, `PendingScopes`, `ActiveTasks`, `ActiveTimers`. |
| `tv.WaitTasks(t, timeout)` / `tv.WaitTasksCtx(ctx)` | Drives `16ms` frames until all scope-bound `ui.Task` goroutines finish and animations settle. |
| `tv.WaitFor(t, timeout, pred)` | Drives `16ms` frames until `pred()` returns `true` or `timeout` (default `2s`) expires. |

```go [motion_settle_test.go]
// Trigger a spring-driven drawer open and sample mid-flight + settled states
tv.ClickTestID(t, "open-drawer")

tv.StepFrame(16 * time.Millisecond) // mid-animation frame 1
tv.StepFrame(16 * time.Millisecond) // mid-animation frame 2

frames := tv.Settle(120) // settle up to ~2 seconds of virtual time
if st := tv.IdleStatus(); !st.Idle {
	t.Fatalf("expected view to settle after %d frames, blockers: %+v", frames, st)
}
```

---

## Testing OS-Backed `Flyout`s (`MockFlyoutHost`)

OS-backed flyouts (menus, popovers, and context menus created via `ui.Flyout` / [`kit/overlay`](../motion-and-kit/kit-overlays-and-focus.md)) open separate OS surfaces at runtime. Call `tv.EnableFlyouts()` to attach a `MockFlyoutHost` through the real `Surface` flyout bridge so you can inspect, interact with, and assert on flyouts completely headlessly:

```go [flyout_test.go]
func TestContextMenuFlyout(t *testing.T) {
	tv, err := uitest.NewTestView(myAppRoot, uitest.TestViewOptions{
		Width:   640,
		Height:  400,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tv.Close)

	flyouts := tv.EnableFlyouts()
	tv.StepFrame(0)

	// Trigger an OS-backed menu/popover
	tv.ClickTestID(t, "more-menu-btn")

	if len(flyouts.Opened) != 1 {
		t.Fatalf("opened flyouts = %d, want 1", len(flyouts.Opened))
	}
	f := flyouts.Opened[0]
	if !f.Shown || f.Closed {
		t.Fatalf("unexpected flyout state: shown=%v closed=%v", f.Shown, f.Closed)
	}

	// Inspect the flyout's accessibility tree and size
	ax := f.AccessTree()
	if ax == nil || len(ax.Nodes) == 0 {
		t.Fatal("expected accessible menu items inside flyout")
	}

	// Drive keyboard or pointer input directly into the flyout child view
	f.DispatchEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyDown})
	f.DispatchEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	f.StepFrame()
	tv.StepFrame(16 * time.Millisecond)

	if !f.Closed {
		t.Fatal("expected flyout to close after selecting item")
	}
}
```

`MockFlyout` exposes `Spec` (`ui.FlyoutSpec`), `Parent` (`*MockFlyout`, for nested submenus), `Width`, `Height`, `Shown`, `Closed`, and methods `Show`, `Focus`, `SetAnchor`, `Invalidate`, `Close`, `OnClose`, `StepFrame`, `DispatchEvent`, and `AccessTree`.

---

## Golden-Image Regression & Parity Testing

### Capturing & Asserting Goldens

`tv.Screenshot()` reads back the rendered framebuffer and converts premultiplied RGBA8 into a standard `*image.NRGBA`. Compare against checked-in reference PNGs with `AssertGolden` or `AssertGoldenWithOpts`:

```go [golden_test.go]
func TestCardGolden(t *testing.T) {
	tv, err := uitest.NewTestView(renderCard, uitest.TestViewOptions{
		Width:   320,
		Height:  180,
		Scale:   2,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tv.Close)

	tv.Settle()

	// Exact match (maxDiff = 0):
	tv.AssertGolden(t, "testdata/card.golden.png")

	// Or with explicit pixel-fraction and per-channel tolerance:
	tv.AssertGoldenWithOpts(t, "testdata/card.golden.png", uitest.GoldenOptions{
		MaxDiff:          0.002, // tolerate up to 0.2% differing pixels
		ChannelTolerance: 2,     // ignore <= 2/255 per-channel rounding deltas
	})
}
```

### Updating Goldens & Inspecting Visual Diffs

```bash [goldens.sh]
# Generate or regenerate reference PNGs
ETCH_UPDATE_GOLDENS=1 go test ./...

# Run tests and save visual diff PNGs (actual / expected / red-highlighted diff) on failure
ETCH_GOLDEN_DIFF_DIR=/tmp/golden-diffs go test ./...
```

On mismatch with `ETCH_GOLDEN_DIFF_DIR` set, `AssertGoldenWithOpts` writes three files into that directory:
- `<stem>.actual.png`
- `<stem>.expected.png`
- `<stem>.diff.png` (dimmed actual image with differing pixels highlighted in crimson `#FF2040`)

For custom comparisons, call `uitest.CompareGolden(got, want, opts)` directly to get `(diffCount int, maxDelta uint8, firstX, firstY int)`.

### Incremental vs. Full-Rebuild Parity Auditing

`tv.AssertAuditParity(t, maxDelta...)` renders a brand-new `TestView` from scratch at the current state and compares every pixel against `tv`'s incremental state — catching subtle dirty-rect, retained-segment, or scope-invalidation bugs automatically:

```go [parity_test.go]
tv.ClickTestID(t, "toggle-sidebar")
tv.Settle()
tv.AssertAuditParity(t, 0) // require pixel-identical output to a fresh rebuild
```

---

## Runtime `DevWarning` Assertions

Diagnostics are enabled by default in `uitest` (unless `TestViewOptions.DisableDiagnostics` is `true`). Call `tv.AssertNoDevWarnings(t)` at the end of tests (or inspect `tv.DevWarnings()` / `tv.View().Dev().Diagnostics().Warnings`) to catch all 6 runtime UI invariant warnings in CI:

| Code | Trigger | Fix |
| :--- | :--- | :--- |
| `layout_cycle` | `OnLayout` state mutation exceeded 3 relayout passes in one frame | Guard `State.Set` in `OnLayout` so unchanged bounds do not re-trigger state updates. |
| `constraint_conflict` | Conflicting or non-finite size constraints (`MinW > MaxW`, `MinH > MaxH`, `NaN`/`Inf`) | Keep `MinW <= MaxW`, `MinH <= MaxH`, and finite dimensions. |
| `duplicate_ref` | The same `*ui.Ref` was attached to more than one node in a single build pass | Allocate one `ui.UseRef(c)` / `ui.NewRef()` per target node. |
| `duplicate_use_key` | Duplicate `ui.Use` key under the same parent in a scope | Assign distinct `ui.Key(...)` keys or wrap repeated items in `ui.For` / `ui.Scope`. |
| `hook_type_mismatch` | Conditional `Use` / `UseState` / `Task` shifted a positional hook slot onto a different Go type | Keep hooks unconditional or isolate conditional subtrees with `ui.Key(...)`. |
| `duplicate_key` | Duplicate sibling `ui.NodeKey` under the same parent | Supply unique stable keys in `ui.For` / `ui.Key`. |

---

## CI Best Practices

1. **Always run with `-race`:** Etch views, `ui.Task` goroutines, and state mutations are race-detector clean. Run:
   ```bash
   CGO_ENABLED=1 go test -race ./...
   ```
   (And also verify zero-CGO production compilation with `CGO_ENABLED=0 go build ./...`.)
2. **Use `ui/uitest` (not `Xvfb`) on headless Linux CI:** Etch's Linux OS driver is Wayland-only and fails in pure X11 / `Xvfb` sessions without `WAYLAND_DISPLAY`. `ui/uitest` runs natively on headless Linux runners with zero display server dependencies.
3. **Choose the right backend per test:** Use `uitest.BackendNoop` for behavioral/layout/accessibility tests (milliseconds per test) and `uitest.BackendSoftware` for visual golden and `AssertAuditParity` tests.
4. **Always `t.Cleanup(tv.Close)`:** Ensures the offscreen renderer, `ui.View`, and any scope-bound `ui.Task` goroutines detach cleanly even if assertions fail early.
5. **Gate on `AssertNoDevWarnings(t)`:** Diagnostics are enabled by default in `uitest`. Adding `tv.AssertNoDevWarnings(t)` catches all 6 `DevWarning` invariant violations in CI.
6. **Handle `ui.Task` deterministically:** Pass a test context or call `tv.WaitTasks(t, 5*time.Second)` before assertions (or set `DisableTasks: true` when testing pure synchronous rendering).
7. **Account for cross-OS font shaping in goldens:** Because [`gfx/text`](../core/text-and-rich-text.md) shapes text via native platform shapers (CoreText on macOS, DirectWrite on Windows, Pango on Linux), golden PNGs that contain text can vary slightly by OS. Either pin golden suites to a single CI OS runner (e.g. Linux), store per-OS golden suffixes, or use `GoldenOptions{MaxDiff: ..., ChannelTolerance: ...}` appropriately.
8. **Keep golden diff artifacts in CI:** Set `ETCH_GOLDEN_DIFF_DIR=$RUNNER_TEMP/golden-diffs` and upload that directory as a CI artifact on failure so reviewers can inspect `.diff.png` immediately.
9. **Run independent UI tests in parallel (`t.Parallel()`):** `ui/uitest` keeps no mutable package globals, so each `TestView` is isolated and safe to run concurrently under `-race` (see `kit/pane/split_test.go` and `kit/pane/scroll_area_test.go`). Keep each parallel test self-contained with its own `TestView`, state, and fake/injected system hooks — avoid shared global state or `t.Setenv`.
   ```go
   func TestWidgetParallel(t *testing.T) {
   	t.Parallel()
   	tv, err := uitest.NewTestView(root, uitest.TestViewOptions{Backend: uitest.BackendNoop})
   	if err != nil {
   		t.Fatal(err)
   	}
   	t.Cleanup(tv.Close)
   	// ...
   }
   ```

---

## See Also

- [CLI Reference (`etch`)](./cli-reference.md) — `go tool etch trace gen-test` for generating `uitest` replay tests from live recordings
- [Automation, Control Plane & Probing (`etch ctl`)](./ctl-automation-and-probing.md)
- [Live Mode & DevTools Workbench](./live-mode-and-devtools.md)
- [Flyouts & Portals](../core/flyouts-and-portals.md)
- [Input, Focus & Drag-and-Drop](../core/input-focus-and-dnd.md)
- [API Reference: `ui/uitest`](../../reference/motion-and-testing-api.md#package-uiuitest) — Complete `TestView`, `Node`, `Event`, and `GoldenOptions` signatures.
- [Runnable In-Repo Example (`examples/showcase/showcase_test.go`)](https://github.com/ekesti/etch/blob/main/examples/showcase/showcase_test.go) — End-to-end `uitest` test covering tabs, popovers, scrolling, readback, and `DevView.TreeSnapshot()`.
- [Notes App Tutorial](../getting-started/tutorial-notes-app.md) — Writing headless tests for a multi-pane app.
