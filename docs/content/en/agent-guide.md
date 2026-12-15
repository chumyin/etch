+++
title = "Etch 1.0 AI Agent Guide"
nav_title = "Agent Guide"
description = "High-density operational reference for AI coding agents building and verifying Etch 1.0 apps: canonical import map, anti-hallucination lookup, hard invariants, thread-safety matrix, and autonomous verification playbook."
badge = "Agents"
+++

# Etch 1.0 AI Agent Guide

High-density operational reference for coding agents building and verifying **Etch 1.0** (`github.com/ekesti/etch`) apps :badge[Anti-Hallucination]{variant="accent"} :badge[Hard Invariants]{variant="warning"} :badge[Autonomous Verification]{variant="tip"}. Read this file + [`llms.txt`](https://github.com/ekesti/etch/blob/main/llms.txt) + [Package Map](./reference/packages.md) before loading task-specific docs.

---

## 1. Canonical Import Map

All public packages in `github.com/ekesti/etch` (`internal/*` is forbidden by Go and `TestSemanticTierImportDAG`):

```go [imports.go]
import (
	// Core app, retained UI, motion & headless testing
	"github.com/ekesti/etch"           // App, Window, WindowOptions, NewFlyout, Screen, RunOnMain
	"github.com/ekesti/etch/ui"        // View, Ctx, Handle, Scope, Memo, State[T], Layout, Style, Canvas
	"github.com/ekesti/etch/motion"    // SpringSpec/State, TweenSpec/State, TransitionSpec/State, ScrollSpec/State
	"github.com/ekesti/etch/ui/uitest" // TestView, queries, input, virtual clock, MockFlyoutHost, goldens

	// L3 headless accessible widgets (built purely on public APIs)
	"github.com/ekesti/etch/kit/control"    // Button, Link, Checkbox, Switch, RadioGroup, Slider, FormField, ColorPicker
	"github.com/ekesti/etch/kit/edit"       // TextBuffer, TextInput, TextArea, NumberInput
	"github.com/ekesti/etch/kit/collection" // Listbox, Select, Combobox, Table, TreeView
	"github.com/ekesti/etch/kit/nav"        // Tabs, Toolbar, Breadcrumb, Segmented
	"github.com/ekesti/etch/kit/overlay"    // Dialog, AlertDialog, Sheet, Popover, Tooltip, Menu, ContextMenu, Toaster
	"github.com/ekesti/etch/kit/pane"       // SplitPane, ScrollArea
	"github.com/ekesti/etch/kit/focus"      // roving focus, selection models, typeahead, dismiss reasons

	// Graphics, geometry, SVG & native text shaping
	"github.com/ekesti/etch/gfx/geom" // Point, Size, Insets, RectF, Transform2D
	"github.com/ekesti/etch/gfx/gpu"  // ImageHandle, MaterialHandle, TextureHandle, ShaderAsset, MaterialDesc
	"github.com/ekesti/etch/gfx/svg"  // Doc, Parse, Path, PathBuilder, StrokeStyle
	"github.com/ekesti/etch/gfx/text" // System, Layout, DocLayout, Style (ui.TextStyle aliases text.Style)

	// Zero-CGO cross-platform system services & localization
	"github.com/ekesti/etch/sys/clipboard" // text/HTML/image/file/MIME read, write, watch
	"github.com/ekesti/etch/sys/dialog"    // Open, Save, SaveCopy, Message, Error
	"github.com/ekesti/etch/sys/input"     // Key*, ModPrimary, Cursor*, AccessRole/States, TextInputState
	"github.com/ekesti/etch/sys/locale"    // OS locale, preferred languages, change listeners
	"github.com/ekesti/etch/sys/menu"      // SetAppMenu, NewMenu, MenuItem, Role*, accelerators
	"github.com/ekesti/etch/sys/paths"     // Get(paths.AppData/UserData/Cache/Logs/Resources/Temp/Home)
	"github.com/ekesti/etch/sys/shell"     // Tray, notifications, deeplinks, single-instance, keychain, hotkeys
	"github.com/ekesti/etch/sys/spelling"  // OS spell-check (macOS; no-op elsewhere)
	"github.com/ekesti/etch/sys/theme"     // OS light/dark, accent, SetSource(System|Light|Dark)
	"github.com/ekesti/etch/sys/transfer"  // Data, Item, TextData, URLData, FileData, Lazy
	"github.com/ekesti/etch/i18n"          // compiled message catalogs, plurals, formatting, pseudo-l10n

	// OS-specific escape hatches (compile safely as stubs on other OSes)
	"github.com/ekesti/etch/native/macos"   // Dock, Vibrancy/Liquid Glass, Metal/IOSurface
	"github.com/ekesti/etch/native/windows" // DWM Mica/Acrylic, JumpList, ThumbBar
	"github.com/ekesti/etch/native/linux"   // VulkanHandles, SupportsDMABuf, WithVulkanQueue
)
```

::callout
+++
type = "tip"
title = "Avoid unnecessary gfx/text imports"
+++
Use `ui.TextStyle` instead of `text.Style` in UI code to avoid an unnecessary `gfx/text` import.
::

---

## 2. Anti-Hallucination Lookup Table

Do **not** invent React/Flutter/CSS/Web names. Use exact HEAD Etch 1.0 APIs:

| Do NOT Invent / Assume | Exact Etch 1.0 API |
| :--- | :--- |
| `ui.Row(c, child1, child2)` | `ui.Row(c).Body(func() { ... })` (constructors mount immediately; children go in `.Body(...)`). |
| `h.Padding(...)` | `h.PadAll(dp)`, `h.PadXY(x, y)`, `h.PadTRBL(t, r, b, l)`, `h.Pad(ui.Edge{...})`, `h.PadStart`/`PadEnd`. |
| `ui.OnUnmount(c, fn)` | `ui.Use(c, init)` returning `Dispose()` / `Close() error`, OR `h.Anchor(func(a *ui.NodeAnchor) { a.OnUnmount = fn })`. |
| `ui.RGB(r, g, b)` | `ui.RGBA(r, g, b, 1)` (`0..1` floats), `ui.Hex(0xRRGGBB)`, `ui.HexA(0xRRGGBBAA)`, `ui.ParseHex("#...")`, `ui.DisplayP3(...)`, `ui.Oklch(...)`. |
| `ui.Overlay(...)` | `ui.Portal(c, ui.PortalOpts{...})`, `c.OpenFlyout(...)`, or `kit/overlay`. |
| `ui.Motion(...)` | `motion` specs + `ui.Spring`/`Transition`/`Tween`/`UseSpringState`/`Handle.Interactive`/`ui.Presence`/`Handle.LayoutTransition`. |
| `ui.TextSelect(...)` | `h.Selectable(opts ...ui.SelectableOpts)`. |
| `etch.Flyout` type | `etch.NewFlyout(etch.FlyoutOptions{...}) (*etch.Window, error)` or L2 `c.OpenFlyout(...) *ui.Flyout`. |
| `WindowProps.StateKey` | `etch.WindowOptions.StateKey`. |
| `transfer.NewData(...)` | `transfer.New(items...)`, `transfer.TextData(s)`, `transfer.URLData(u)`, `transfer.FileData(paths...)`. |
| `input.KeyArrowDown`/`Up`/`Left`/`Right` | `input.KeyDown`, `input.KeyUp`, `input.KeyLeft`, `input.KeyRight` (`input.KeyEnter`, `input.KeyEscape`). |
| `*.etch.mat` | `*.etch.wgsl` fragment shaders compiled via `go tool etch shaders`. |
| `etch init` | Nonexistent (12 commands under `go tool etch`: `dev`, `ctl`, `trace`, `build`, `shaders`, `icon`, `sign`, `notarize`, `package`, `i18n`, `version`, `completion`). Use `go mod init` + `go get github.com/ekesti/etch` + `go get -tool github.com/ekesti/etch/cmd/etch`. |
| `ui.Dispatch(fn)` / `ui.Post(fn)` | `(*ui.State[T]).Set`/`Update` (goroutine-safe), `(*ui.View).Post(fn)`, `etch.RunOnMain(fn)`, `ui.Task(c, key, fn)`. |
| `tv.DumpTree()` | `tv.View().Dev().TreeSnapshot()` (`[]ui.DevNodeInfo`) or `tv.AccessTree()`. |
| Linux X11 / `Xvfb` | **Wayland-only** (`xdg-shell`, requires `WAYLAND_DISPLAY`). Headless Linux CI must use `ui/uitest`. |
| `ETCH_BACKEND` / `ETCH_SOFTWARE` | Nonexistent for live desktop apps; use `uitest.BackendSoftware` or `go tool etch ctl screenshot --backend software`. |

---

## 3. Hard Invariants & Silent-Bug Traps

Verified Etch 1.0 contracts that compile cleanly yet silently misbehave or deadlock if violated:

| Topic | Trap / Invariant | Required Pattern |
| :--- | :--- | :--- |
| **`ui.Pct`** | `ui.Pct(frac)` is a **`[0, 1]` fraction** (`Pct(50)` = 5000%). | Pass `ui.Pct(0.5)` for 50%. |
| **`Shrink(0)`** | Flex `Shrink` defaults to **`0`** (unlike CSS `1`). | Add `.Shrink(1)` on flex children that must compress. |
| **Flex 0px Collapse** | `ui.Fill`/`ui.Flex` start at `mMin = 0` and inherit `shrink = flex`, collapsing to **0px** under contention. | Add `.MinW(...)` / `.MinH(...)` on `Fill`/`Flex` children that must stay visible. |
| **Grid Indices** | `GridPlacement(colStart, rowStart, colSpan, rowSpan)` is **1-based** (`0` = auto). | Use `1` for first track, not `0`. |
| **`ui.Style` Value** | `ui.Handle` mutates in-place; `ui.Style` is an **immutable value type**. | Always assign `ui.Style` returns (`s = s.Bg(...)`); discarding is a silent no-op. |
| **Zero vs Clear** | `ui.Color{}` = unset/inherit (`IsZero() == true`). | Use `ui.Transparent()` for explicit clear. |
| **Clip vs Radius** | `.Radius(...)` does **not** clip children. (`.Scroll()` auto-clips `ClipRect` only.) | Add `.Clip(ui.ClipRounded)` to clip children to rounded corners. |
| **Scrollport `1e6` Trap** | Inside `.Scroll()`, child scroll-axis size is **`scrollUnbounded = 1e6` DIP** (`Fill`/`Pct`/`ui.Spacer` expand to 1,000,000 DIP). Unbounded `H(ui.Auto)`/`Hug` scroll containers never scroll and disable `ui.For` virtualization. | Bound the scroll container (`Fill`/`Px` in bounded parent) and give children intrinsic/fixed sizes along the scroll axis. |
| **`Get` vs `Peek`** | `st.Get(c)` subscribes the enclosing scope; `st.Peek()` does not. Root `Get` rebuilds all; conditional hooks shift slots. | `st.Get(c)` in narrow `ui.Scope`; `st.Peek()` in handlers/tasks/timers; wrap conditional `UseState`/`Use` in `ui.Key`. |
| **`State.Update` Deadlock** | `(*ui.State[T]).Update(fn)` holds `s.mu.Lock()` across `fn`. | Never call `s.Peek`/`Set`/`Update`/`Touch` on the same `State` inside `fn` (immediate self-deadlock). |
| **`Scope` vs `Memo`** | `ui.Scope(c, fn)` always re-runs on parent rebuilds (safe for plain Go props) while isolating inner `State` updates. `ui.Memo(c, deps, fn)` skips `fn` whenever `deps == prevDeps` and inner `State`/context/`Env` are clean. | Put any plain Go props read by `ui.Memo` inside `deps` (or use `ui.Scope(c, fn)`). `c.Env()`, `c.TextScale()`, `c.HighContrast()`, `c.Viewport()`, and `c.Scale()` all auto-subscribe active scopes. |
| **`*ui.Ref` Threading** | **Only `Ref.RequestDraw()` is goroutine-safe.** `Focus`, `Blur`, `IsFocused`, `ScrollIntoView`, `Bounds` are UI-thread-only (data race off UI thread). | Marshal `Ref` calls via `view.Post(...)`. Never store `*ui.Ctx`/`ui.Handle` across frames. |
| **`ui.For` Memoization** | Clean keyed item scopes skip `render` if key/deps don't change. | Mutating plain struct fields under the same key won't rebuild; use `*ui.State[T]` or `Provide`. |
| **Shaders & `WithSoftware`** | Inline closures in `asset.WithSoftware(...)` leak global `shaderAssetSlots`/`MaterialRegistry` (hard cap **`65,535`**). GPU pipeline failures silently drop draws. | Pass a **package-level function** to `WithSoftware`. Debug with `go tool etch ctl xray`/`pixel`, `ETCH_VK_VALIDATION=1`, `ETCH_D3D12_DEBUG=1`. |
| **UTF-16 vs Runes** | `gfx/text`/`ui.RichText` use **rune** offsets; IME (`sys/input.TextInputClient`) uses **UTF-16 code units** (emoji = 2). | Convert explicitly at IME boundaries. |
| **Lifecycle & Panics** | No `etch.NewWindow` before `App.WhenReady`. `c.OpenFlyout` returns `nil` in `uitest` without `tv.EnableFlyouts()`. Unrecovered panics exit process. `App.Exit` skips quit hooks/`WaitTasks`. | Create windows in `WhenReady`; call `tv.EnableFlyouts()` in flyout tests; call `view.WaitTasks(ctx)` in `OnWillQuit`/`OnQuit`. |
| **CGO & Codegen** | Normal build/test uses `CGO_ENABLED=0`; `-race` needs `CGO_ENABLED=1`. Raw `go build`/`go test` do **NOT** run shader/i18n codegen. | Register the CLI once with `go get -tool github.com/ekesti/etch/cmd/etch`, then run `go tool etch shaders` after `*.etch.wgsl` edits and `go tool etch i18n gen` after `locales/*.json` edits. |

### Thread-Safety Quick Check

| Context | Safe to Call Directly | Must Marshal / Never Call Off UI Thread |
| :--- | :--- | :--- |
| **Background goroutine** | `(*ui.State[T]).Peek`/`Set`/`Update`/`Touch`, `(*ui.View).Post`/`RequestFrame`/`UploadImage*`/`DeleteImage`/`Register*`/`Update*`/`Delete*`/`UseShader`/`ActiveTasks`/`WaitTasks`, `(*ui.Ref).RequestDraw()`, `ui.ScrollState.*`, `ui.SpringState.*`, `(*text.System).*`, `etch.RunOnMain`, `sys/*` | `*ui.Ctx`, `ui.Handle`, `*ui.Canvas`, `(*ui.State[T]).Get`, `(*ui.Ref).Focus`/`Blur`/`IsFocused`/`IsFocusVisible`/`FocusWithin`/`ScrollIntoView`/`Bounds`, `(*ui.View).Focus`/`Blur`/`SyncTextInput` (marshal via `view.Post`) |
| **Inside `State.Update(fn)`** | Pure mutation of `*T` argument (`*v = ...`) | Any call to `s.Peek`/`Set`/`Update`/`Touch` on the same `State` (deadlocks), or locking another `State` (lock-order hazard) |
| **Before `etch.App.Run()`** | `etch.App.SetName`, `etch.App.WhenReady`, `ui.New`, `ui.NewState`, `menu.SetAppMenu`, `log.SetOutput` | `etch.NewWindow` (must run inside `WhenReady`), `view.UploadImage` before `NewWindow` attaches `view.Content()` (`errViewNotAttached`) |

---

## 4. Autonomous Build → Test → Inspect Verification Playbook

Run all applicable stages before completing any task.

::::steps
:::step{title="Stage 1: Codegen & Compile"}
```sh [stage1-build.sh]
# Once per module, pin cmd/etch in go.mod:
# go get -tool github.com/ekesti/etch/cmd/etch

go tool etch shaders                               # required after editing any *.etch.wgsl
go tool etch i18n check && go tool etch i18n gen   # required after editing any locales/*.json
CGO_ENABLED=0 go build ./...
```
:::

:::step{title="Stage 2: Deterministic Headless ui/uitest"}
Use `uitest.BackendNoop` for fast logic/layout/a11y tests and `uitest.BackendSoftware` for visual parity and golden images (runs on macOS, Windows, and headless Linux CI with no display server):

::code-group
```go [feature_flow_test.go]
package myapp_test

import (
	"fmt"
	"testing"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestFeatureFlow(t *testing.T) {
	count := ui.NewState(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Fill().PadAll(12).Gap(8).Body(func() {
			ui.Text(c, fmt.Sprintf("Count: %d", count.Get(c)), ui.TextStyle{Size: 14}).TestID("count")
			ui.Box(c).Size(ui.Px(120), ui.Px(36)).Bg(ui.Hex(0x2563EB)).Focusable().
				TestID("inc").
				Access(ui.Access{Role: input.RoleButton, Label: "Increment", TestID: "inc"}).
				OnClick(func(*ui.InputEvent) { count.Set(count.Peek() + 1) }).
				Body(func() { ui.Text(c, "Increment", ui.TextStyle{Size: 14}) })
		})
	}, uitest.TestViewOptions{
		Width:   360,
		Height:  200,
		Scale:   1,
		Backend: uitest.BackendSoftware, // or uitest.BackendNoop
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	t.Cleanup(tv.Close)

	tv.StepFrame(0)
	tv.ClickTestID(t, "inc")
	tv.Settle()

	if got := tv.MustFindByTestID(t, "count").Text; got != "Count: 1" {
		for _, n := range tv.View().Dev().TreeSnapshot() {
			t.Logf("id=%d kind=%s testid=%q bounds=%v text=%q", n.ID, n.Kind, n.TestID, n.Bounds, n.Text)
		}
		t.Fatalf("got %q, want %q", got, "Count: 1")
	}

	tv.AssertNoDevWarnings(t)
	tv.AssertAuditParity(t, 0)
	// Golden check (ETCH_UPDATE_GOLDENS=1 to update; ETCH_GOLDEN_DIFF_DIR=/tmp/diffs for diffs):
	// tv.AssertGolden(t, "testdata/feature_flow.png", 0.0)
}
```

```sh [stage2-test.sh]
CGO_ENABLED=0 go test ./...
CGO_ENABLED=1 go test -race ./...
```
::

Key `TestView` helpers: `ClickTestID`, `TypeInto`, `PressKey`, `SetDark`, `SetRTL`, `EnableFlyouts`, `WaitTasks`.
:::

:::step{title="Stage 3: Live Probing via go tool etch ctl --json"}
```sh [stage3-probe.sh]
# Start live host (required for screenshot/xray) or standalone probe-enabled app:
go tool etch dev --live ./cmd/myapp &
# ETCH_PROBE_ADDR=127.0.0.1:0 ETCH_PROBE=default go run ./cmd/myapp &

# Discover address and run single-round-trip verification gate (exits 1 on any failure):
go tool etch ctl --json --no-color sessions
go tool etch ctl --json --no-color --timeout 20s --addr "$ADDR" chain \
  'input click --test-id open-settings' \
  'wait_idle_ms 3000' \
  'audit layout' \
  'audit idle' \
  'warnings' \
  'screenshot --out /tmp/check.png'

# Targeted diagnostics:
go tool etch ctl --json --no-color --addr "$ADDR" tree --depth 4
go tool etch ctl --json --no-color --addr "$ADDR" warnings
go tool etch ctl --json --no-color --addr "$ADDR" pixel 180 120
go tool etch ctl --json --no-color --addr "$ADDR" jank bundle 3
```
:::
::::

---

## See Also

- [`llms.txt`](https://github.com/ekesti/etch/blob/main/llms.txt) — Minimum-token task router and full docs index with line/token counts.
- [`AGENTS.md`](https://github.com/ekesti/etch/blob/main/AGENTS.md) — Concise root agent rules and verification commands.
- [Package Map & Import Rules](./reference/packages.md) — All public packages and semantic tier DAG.
- [Troubleshooting & FAQ](./guides/getting-started/troubleshooting.md) — Common failure fixes and all 6 `DevWarning` codes.
- [Testing with `ui/uitest`](./guides/tooling-and-testing/testing-with-uitest.md) — Full headless testing reference.
- [`etch ctl` Automation & Probing](./guides/tooling-and-testing/ctl-automation-and-probing.md) — Complete live control-plane reference.
