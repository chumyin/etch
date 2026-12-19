+++
title = "Flyouts and Portals"
nav_title = "Flyouts & Portals"
description = "Choose between OS-backed child flyout windows (etch.NewFlyout, c.OpenFlyout, FitContent) and in-window ui.Portal layers, with anchoring, modal stacks, focus traps, and live-mode proxying."
+++

# Flyouts and Portals

Floating UI comes in two forms:

1. **OS-backed Flyouts** (`etch.NewFlyout`, `c.OpenFlyout`) — Real borderless child OS windows (or tray popovers) that escape parent window bounds, cast OS shadows, and support native macOS `NSPopover`/vibrancy.
2. **In-window Portals** (`ui.Portal`, `Handle.AnchorTo`) — Retained subtrees inside the existing `ui.View` that break out of clipping/scroll containers and join a managed z-order and modal stack.

::blueprint
+++
label = "Overlay z-order stack: App View at base, auto-assigned Portals at 1000+seq, ModalScope blocking lower pointer input, Toaster at 10000 (modal-exempt), Tooltip at 20000 (modal-exempt), and OS Flyout as a separate child window above the host."
grid = [46, 24.5]
projection = "iso"
origin = [12, 16]
parts = [
  { id = "app", at = [0, 0], size = [9, 6.5], z = 0, label = "App View", fill = "solid" },
  { id = "portal", at = [0, 0], size = [9, 6.5], z = 3, label = "Portal (1000+seq)", fill = "grid" },
  { id = "modal", at = [0, 0], size = [9, 6.5], z = 6, label = "ModalScope", accent = true },
  { id = "toast", at = [0, 0], size = [9, 6.5], z = 9, label = "Toaster (10000)", fill = "dots" },
  { id = "tip", at = [0, 0], size = [9, 6.5], z = 12, label = "Tooltip (20000)", fill = "hatch" },
  { id = "flyout", at = [1.2, -0.8], size = [9, 6.5], z = 15, label = "OS Flyout Window", accent = true },
]
wires = [
  { from = "flyout", to = "app", at = [8, 2.2], style = "signal" },
]
notes = [
  { to = "flyout", at = [26, 5.3], text = "Escapes window bounds (WorkArea clamp)" },
  { to = "tip", at = [26, 8.5], text = "kit/overlay.Tooltip · ModalExempt" },
  { to = "toast", at = [26, 11.5], text = "kit/overlay.Toaster · ModalExempt" },
  { to = "modal", at = [26, 14.5], text = "Blocks pointer below; add FocusTrap for Tab" },
  { to = "portal", at = [26, 17.5], text = "Viewport-relative when Inset* is set" },
  { to = "app", at = [26, 20.5], text = "Base ui.View surface" },
]
+++
::

## When to Choose Flyout vs. Portal

| Criterion | OS Flyout (`etch.NewFlyout` / `c.OpenFlyout`) | In-Window Portal (`ui.Portal` / `Handle.Portal`) |
| :--- | :--- | :--- |
| **Can overflow parent window edges?** | **Yes** — clamped to the display's `WorkArea`, not the window. | **No** — clamped to the window's DIP viewport. |
| **System tray menus / popovers** | **Yes** (`FlyoutOptions.Tray`). | No (requires an existing window surface). |
| **Native OS shadow & `NSPopover` arrow** | **Yes** (`Shadow: true`, `Popover: true` on macOS). | No — draw shadows and arrows via `ui` styling. |
| **Shared `ui.View` context & [`ui.State`](./views-scopes-and-state.md)** | Separate child `ui.View` (shares GPU/text resources when opened via `c.OpenFlyout`; shares `ui.State` pointers directly). | Same `ui.View`, same `ui.Provide`/`ui.Use` context, single layout & paint pass. |
| **Headless `uitest` / zero-latency animation** | Needs `uitest.MockFlyoutHost` for OS-flyout testing; window creation crosses OS boundary. | Instant single-frame mount, FLIP/Spring animations, and direct `uitest` hit-testing. |
| **Best for** | Context menus, select dropdowns near window edges, tray popovers, hover cards that must escape compact toolbars. | Modal dialogs, sheets, drawers, command palettes, in-app toasts, tooltips that fit inside the window. |

::callout
+++
type = "tip"
title = "Use kit/overlay for standard popovers, menus, tooltips, and dialogs"
+++
Higher-level `kit/overlay` primitives (`Popover`, `Menu`, `Tooltip`, `Dialog`) build on top of these mechanisms so you rarely need to hand-roll dismissal or positioning logic unless building custom surfaces. See [Kit Overlays and Focus](../motion-and-kit/kit-overlays-and-focus.md).
::

## OS-Backed Flyouts

Etch provides two entry points for OS flyouts:

- **`etch.NewFlyout(opts etch.FlyoutOptions) (*etch.Window, error)`** — Top-level API in package `etch` for tray popovers or windows managed outside a `ui.View`.
- **`c.OpenFlyout(spec ui.FlyoutSpec, root func(*ui.Ctx)) *ui.Flyout`** (and `view.OpenFlyout`) — High-level `ui` API that spawns a child flyout anchored to the current `ui.View`'s window (or a parent `*ui.Flyout` for cascading submenus), **automatically sharing GPU and text-shaping resources** with the parent view and enabling `FitContent: true`.

### `etch.NewFlyout` and `FlyoutOptions`

A flyout created by `etch.NewFlyout` returns a regular `*etch.Window` with `IsFlyout() == true`. Internally it is created frameless, transparent, non-resizable, non-minimizable, non-maximizable, non-fullscreenable, and `SkipTaskbar: true`.

Every flyout must specify **exactly one** of `Parent` or `Tray`; passing neither or both returns an error.

::param-field{name="Parent" type="*etch.Window"}
Owner window. Stays above `Parent`, follows move/resize, and closes with it.
::
::param-field{name="Tray" type="*etch.TrayAnchor"}
Anchors to a system tray icon (`shell.Tray.Anchor()`).
::
::param-field{name="Anchor" type="etch.Rectangle"}
Target box in **content-area DIPs** relative to `Parent` (or zero-size rect for a cursor point).
::
::param-field{name="Placement" type="etch.Placement" default="PlacementBottomStart"}
One of 12 constants: `Placement{Bottom,Top,Left,Right}{Start,"",End}`.
::
::param-field{name="Gap" type="int" default="0"}
Distance in DIPs between `Anchor` and the flyout.
::
::param-field{name="Width, Height" type="int" default="200, 200"}
Initial DIP size when `FitContent` is `false`.
::
::param-field{name="FitContent" type="bool" default="false"}
Auto-sizes to `ui.View` measured content and tracks dynamic changes.
::
::param-field{name="MinWidth, MinHeight, MaxWidth, MaxHeight" type="int" default="0"}
DIP bounds clamping `FitContent` (`0` = unbounded; further clamped by `WorkArea`).
::
::param-field{name="Focusable" type="bool" default="false"}
Takes focus and auto-closes on outside press/blur; `false` never steals focus.
::
::param-field{name="Hidden" type="bool" default="false"}
Creates hidden; call `Show()` or `ShowInactive()` later.
::
::param-field{name="Shadow" type="bool" default="false"}
Enables native OS drop shadow (macOS & Windows 11).
::
::param-field{name="Popover" type="bool" default="false"}
macOS `NSPopover` with material, arrow, corners, and open/close animation (ignored elsewhere).
::
::param-field{name="Vibrancy" type="etch.Vibrancy"}
Translucent backdrop material (check `c.Env().ShowsMaterial` before painting `.Bg`).
::
::param-field{name="CornerRadius" type="int" default="0"}
Corner radius in DIPs on macOS (Win 11 uses system rounding; Linux does not round).
::
::param-field{name="FadeIn" type="bool" default="false"}
Fades material, shadow, and content in on macOS (instant when Reduce Motion is on).
::
::param-field{name="Content" type="etch.Content"}
Retained UI handle from `view.Content()`.
::

### Placement, Flipping, and Repositioning

When placing a flyout against `Anchor`, the platform driver applies a four-step fallback chain within the display's `WorkArea`:

1. Try the requested `Placement` (`Side` + `Align`) offset by `Gap`.
2. If it overflows the work area, **flip** to the opposite side (or opposite alignment end) if that side has room.
3. **Slide** back inside the work area along the overflow axis.
4. **Shrink** to fit the work area if the flyout is larger than the screen.

If the anchor element moves (for example, while scrolling or dragging), call `win.SetAnchor(newRect)` (or `flyout.SetAnchor(geom.RectF)` on `*ui.Flyout`) to reposition immediately. When the parent window moves or resizes, Etch automatically re-runs placement for all of its open flyouts.

### `FitContent` Sizing Lifecycle

When `FitContent: true` is enabled on a flyout hosting native `ui.View` content:

1. **Before `Show()` / `ShowInactive()`:** Because hidden windows do not receive display-link frames, `Window.Show()` synchronously invokes `fitBeforeShow`, running one layout measurement pass so the flyout appears on screen at its exact content size on frame 1—never flashing at `200×200`.
2. **During live updates:** On every frame where content changes, `ui.View` measures the root child's max-content width (within `[MinWidth, min(MaxWidth, WorkArea.Width)]`) and resulting height (within `[MinHeight, min(MaxHeight, WorkArea.Height)]`). Floating children (`Float()`) do not inflate fit-content size.
3. **Resize & Re-place:** If the measured size differs by more than `0.25` DIPs, Etch posts a resize + re-placement (`setFlyoutSize`), and the next frame lays out content at the settled size. Scrollable regions (`Scroll()`) inside the flyout naturally scroll once `MaxHeight` or `WorkArea.Height` is reached.

### Flyout Focus and Dismissal

- **`Focusable: true`** (menus, select lists, interactive popovers):
  - Takes keyboard focus when shown (`Show()`).
  - Automatically requests close when the user clicks outside the flyout, another window takes focus, or the app deactivates.
  - Fires `OnClose` (cancelable via `e.PreventDefault()`, except on Wayland where the compositor dismisses popups directly).
  - **Click-outside passthrough:** On Linux and Windows, the outside click only dismisses the flyout (matching native menus). On macOS, the outside click passes through to what is underneath—**except** clicks on `Anchor` itself, which are consumed so clicking the toggle button closes the flyout instead of immediately reopening it.
  - **Parent active appearance:** While a focusable child flyout holds keyboard focus, its parent window continues reporting `c.Env().Active == true` so it does not visually dim.
  - **Child modal windows:** Opening a `WindowOptions{Parent: flyout, Modal: true}` confirmation dialog keeps the parent flyout open until the modal closes.
- **`Focusable: false`** (tooltips, hover cards, autocomplete suggestions):
  - Never steals keyboard focus from the parent window; stays open until you call `Close()`.
- **:kbd[Escape] key (both modes):** If an :kbd[Escape] key press is not handled by any element or shortcut inside the flyout's UI, Etch automatically posts `Close()`.

### Shadows, Corners, and Vibrancy

Platform window managers handle flyout chrome differently, and your UI should adapt using `c.Env()`:

:::tabs{group="os" label="Platform"}
::tab{label="macOS" value="macos" badge="AppKit"}
When `Shadow: true`, AppKit derives the drop shadow from the drawn content shape and adds a subtle hairline outline—avoid drawing a redundant outer border. When `Popover: true` or `Vibrancy` is set, check `c.Env().ShowsMaterial`; when `true`, leave the root container transparent so the system material shows through.
::
::tab{label="Windows 11" value="windows" badge="Win32"}
When `Shadow: true`, Windows 11 rounds flyout corners to match native menus and draws an outline border automatically.
::
::tab{label="Linux" value="linux" badge="Wayland"}
Wayland compositors do not clip flyouts to `CornerRadius` or draw system menu borders; draw your own rounded background, border, and shadow when `!c.Env().ShowsMaterial`.
::
:::

### Opening Flyouts from `ui.Ctx` (`c.OpenFlyout`)

Inside any `ui.View`, prefer `c.OpenFlyout` over calling `etch.NewFlyout` directly. It reuses the parent's GPU/text caches, wires `FitContent: true` automatically, and returns a `*ui.Flyout`{.ts-type} handle (`Show(focus bool)`, `Focus()`, `SetAnchor(geom.RectF)`, `Invalidate()`, `Close()`, `OnClose(func()) (off func())`):

```go [menu_button.go]
type flyoutCloser struct{ state *ui.State[*ui.Flyout] }

func (fc flyoutCloser) Dispose() {
	if f := fc.state.Peek(); f != nil {
		f.Close()
	}
}

func MenuButton(c *ui.Ctx) {
	btnRef := ui.UseRef(c)
	flyout := ui.UseState[*ui.Flyout](c, nil)

	// Close the flyout automatically if this scope unmounts while open.
	ui.Use(c, func() flyoutCloser { return flyoutCloser{state: flyout} })

	ui.Box(c).Ref(btnRef).PadXY(12, 6).Radius(6).Bg(ui.Hex(0x334155)).
		OnClick(func(*ui.InputEvent) {
			if f := flyout.Peek(); f != nil {
				f.Close()
				return
			}
			bounds, ok := btnRef.Bounds()
			if !ok {
				return
			}
			f := c.OpenFlyout(ui.FlyoutSpec{
				Anchor:    bounds,
				Placement: ui.PlacementBottomStart,
				Gap:       6,
				Material:  true,
				Radius:    8,
				FadeIn:    true,
				MinWidth:  180,
				MaxHeight: 320,
			}, func(fc *ui.Ctx) {
				bg := ui.Hex(0x1E293B)
				if fc.Env().ShowsMaterial {
					bg = ui.Transparent() // Let OS vibrancy show through
				}
				ui.Col(fc).Bg(bg).PadAll(6).Gap(2).Body(func() {
					ui.Text(fc, "New File").PadXY(10, 6)
					ui.Text(fc, "Open...").PadXY(10, 6)
				})
			})
			if f == nil {
				return // Headless or unsupported host
			}
			f.OnClose(func() { flyout.Set(nil) })
			flyout.Set(f)
			f.Show(true)
		}).
		Body(func() {
			ui.Text(c, "Actions").Fg(ui.Hex(0xFFFFFF))
		})
}
```

For cascading submenus, pass `Parent: parentFlyout` in `ui.FlyoutSpec` so the submenu stays ordered above its parent flyout and closes automatically when the parent closes.

### Live-Mode Proxying (`etch dev`)

Under [`go tool etch dev`](../tooling-and-testing/live-mode-and-devtools.md) live mode, the app process connects to the host dev daemon over an IPC channel (`internal/devhost/client`). Flyouts are proxied transparently across that boundary:

- `NewWindow` / `NewFlyout` forwards `ParentWinID` and the `driver.Flyout` descriptor to the host process, creating the remote flyout hidden until its first `Show` / `PlaceFlyout` settles.
- `PlaceFlyout` updates cached surface metrics locally and sends a `WinOpPlaceFlyout` message so anchor updates and `FitContent` resizes stay in sync.
- Flyouts are excluded from dev hot-reload window-geometry snapshots (`captureDevReloadSnapshot`) and do not overwrite the active main window tracking ID in the dev client.

## In-Window Portals (`ui.Portal`)

A **Portal** is a floating UI subtree (`ui.Portal(c, opts)` or `Box(c).Portal(opts)`) inside the current `ui.View`. Marking a node as a portal automatically sets both `nodeFlagPortal` and `nodeFlagFloat`, makes it hit-test opaque (`hit.FlagOpaque`), and registers it in the view's managed portal stack.

### `ui.PortalOpts` and `DismissReason`

```go [portal_opts.go]
type DismissReason uint8

const (
	DismissProgrammatic DismissReason = iota
	DismissEscape
	DismissOutside
	DismissSelection
	DismissBlur
)

type PortalOpts struct {
	ZOrder           int32              // Explicit z-order; 0 auto-assigns 1000 + creation seq
	Modal            bool               // Pushes a hit.ModalScope blocking input to lower z-orders
	ModalExempt      bool               // Exempts this portal (e.g. a toast layer) from lower/sibling modal blocking
	DismissOnOutside bool               // Invokes OnDismiss(DismissOutside) on primary-button press outside portal
	DismissOnEscape  bool               // Invokes OnDismiss(DismissEscape) on unhandled Escape key
	FocusTrap        bool               // Automatically calls Handle.FocusTrap() on the portal root
	AnchorRef        *Ref               // Shorthand: calls Handle.AnchorTo(AnchorRef, Anchor)
	Anchor           AnchorOpts         // Positioning options when AnchorRef != nil
	OnDismiss        func(DismissReason)
}
```

### Z-Order, Viewport Insets, and Modal Stack Semantics

- **Stack ordering:** Portals are sorted ascending by `(ZOrder, seq)`. When `ZOrder == 0`, Etch automatically assigns `1000 + seq`, so newly opened portals naturally stack above earlier ones without manual z-index bookkeeping.
- **Viewport-relative positioning:** Unlike ordinary `Float()` nodes (whose `Top`/`Right`/`Bottom`/`Left` insets resolve against their immediate parent), a **Portal with any edge inset** resolves its insets against the **entire window viewport**, even if the portal was declared deep inside a scrolled or clipped subtree!
- **Modal hit-testing & dismissal:**
  - When `Modal: true` and the portal is visible, `syncPortalStack` pushes a `hit.ModalScope` onto the surface router, blocking pointer interaction with everything below `MinZOrder` (except portals marked `ModalExempt: true`, such as toast notifications).
  - On a left-button press (`Button == 0`) outside a portal, Etch walks `portalStack` top-down: each visible portal with `DismissOnOutside: true` receives `OnDismiss(DismissOutside)`, stopping at the first `Modal: true` portal (which consumes the click).
  - On an unhandled :kbd[Escape] key press, Etch walks `portalStack` top-down and invokes `OnDismiss(DismissEscape)` on the topmost visible portal that has `DismissOnEscape: true` (stopping at any visible `Modal: true` portal that opts out of `DismissOnEscape`, and skipping portals whose descendant or `AnchorRef` handled the key).

### Portal & Focus Trap Edge Cases

::callout
+++
type = "important"
title = "Critical Portal & FocusTrap semantics"
+++
- **`DismissOnOutside` is primary-button only:** Outside-click dismissal fires **only on primary button press (`Button == 0`)**—right-clicks and middle-clicks outside the portal do **not** trigger `OnDismiss(DismissOutside)`.
- **`Modal: true` does not trap `Tab` focus:** `Modal: true` blocks pointer input (`hit.ModalScope`) to lower z-orders, but keyboard :kbd[Tab] / :kbd[Shift] + :kbd[Tab] focus is **not** trapped inside the dialog unless you also set **`FocusTrap: true`**.
- **Reserved auto-zOrder bands:** Portals with `ZOrder: 0` auto-assign **`1000 + seq`**. Built-in `kit/overlay` layers reserve **`10000`** for `overlay.Toaster` (modal-exempt) and **`20000`** for `overlay.Tooltip` (modal-exempt). Pick explicit `ZOrder` values intentionally so custom dialogs do not unintentionally cover tooltips or toasts.
- **Positioning rule (`Inset*` switches to viewport):** Declaring **any** `Inset*` modifier (`Inset`, `InsetTop`, `InsetRight`, `InsetBottom`, `InsetLeft`) switches the portal from parent-relative positioning to the **full window viewport**—even when declared deep inside a clipped or scrolled subtree. Without any `Inset*` (and without `AnchorRef`), the portal lays out relative to its parent box.
::

### Modal Dialog Example with `ui.Portal`

```go [confirm_modal.go]
func ConfirmModal(c *ui.Ctx, open *ui.State[bool], onConfirm func()) {
	if !open.Get(c) {
		return
	}
	closeModal := func() { open.Set(false) }

	// Full-viewport backdrop + centered dialog inside a modal Portal.
	ui.Portal(c, ui.PortalOpts{
		Modal:            true,
		DismissOnOutside: true,
		DismissOnEscape:  true,
		FocusTrap:        true,
		OnDismiss:        func(ui.DismissReason) { closeModal() },
	}).Inset(ui.Edge{}).Bg(ui.RGBA(0, 0, 0, 0.45)).Center().Body(func() {
		ui.Col(c).W(ui.Px(380)).Bg(ui.Hex(0x1E293B)).Radius(12).PadAll(20).Gap(16).
			OnClick(func(e *ui.InputEvent) { e.StopPropagation() }).
			Body(func() {
				ui.Text(c, "Delete project?").FontSize(16).Fg(ui.Hex(0xFFFFFF))
				ui.Text(c, "This action cannot be undone.").FontSize(13).Fg(ui.Hex(0x94A3B8))
				ui.Row(c).Justify(ui.AlignEnd).Gap(8).Body(func() {
					ui.Box(c).PadXY(14, 8).Radius(6).Bg(ui.Hex(0x334155)).
						OnClick(func(*ui.InputEvent) { closeModal() }).
						Body(func() { ui.Text(c, "Cancel").Fg(ui.Hex(0xFFFFFF)) })
					ui.Box(c).PadXY(14, 8).Radius(6).Bg(ui.Hex(0xEF4444)).
						OnClick(func(*ui.InputEvent) {
							onConfirm()
							closeModal()
						}).
						Body(func() { ui.Text(c, "Delete").Fg(ui.Hex(0xFFFFFF)) })
				})
			})
	})
}
```

## Anchoring In-Window Overlays (`Handle.AnchorTo` vs. `Handle.Anchor`)

Etch has two distinct anchor methods on `ui.Handle`—do not confuse them:

### 1. `Handle.AnchorTo(target *ui.Ref, opts ...ui.AnchorOpts)`

Positions a floating node (or `ui.Portal` via `PortalOpts.AnchorRef`) next to a target node measured by `*ui.Ref` during the post-layout `resolveAnchors` pass:

```go [anchor_opts.go]
type AnchorOpts struct {
	Side        AnchorSide  // AnchorBottom (default), AnchorTop, AnchorLeft, AnchorRight
	Align       AnchorAlign // AnchorStart (default), AnchorCenter, AnchorEnd
	Offset      float32     // Gap along the primary side axis (DIPs)
	CrossOffset float32     // Shift along the cross axis (DIPs; negated automatically in RTL for Top/Bottom)
	NoFlip      bool        // Disable automatic flip to the opposite side on viewport overflow
	NoClamp     bool        // Disable clamping inside [Margin, viewport - Margin]
	Margin      float32     // Viewport edge padding (DIPs) used by flipping and clamping
}
```

How `resolveAnchors` computes position:

1. Resolves the target's world origin **accounting for ancestor scroll offsets**.
2. Computes the preferred position using `Side`, `Align`, `Offset`, and `CrossOffset` (respecting RTL for `AnchorTop`/`AnchorBottom`: `AnchorStart` and `AnchorEnd` swap and `CrossOffset` negates).
3. Unless `NoFlip: true`, measures primary-axis overflow against `[Margin, viewport - Margin]`. If the opposite side (`Bottom <-> Top`, `Left <-> Right`) overflows less, it flips to the opposite side.
4. Unless `NoClamp: true`, clamps both X and Y inside the viewport inset by `Margin`.

```go [anchored_popover.go]
triggerRef := ui.UseRef(c)
ui.Box(c).Ref(triggerRef).Body(func() {
	ui.Text(c, "Hover or click me")
})

if showTip.Get(c) {
	ui.Portal(c, ui.PortalOpts{
		DismissOnOutside: true,
		DismissOnEscape:  true,
		AnchorRef:        triggerRef,
		Anchor: ui.AnchorOpts{
			Side:   ui.AnchorBottom,
			Align:  ui.AnchorStart,
			Offset: 6,
			Margin: 8,
		},
		OnDismiss: func(ui.DismissReason) { showTip.Set(false) },
	}).Bg(ui.Hex(0x0F172A)).Radius(8).PadAll(10).Body(func() {
		ui.Text(c, "Anchored popover content").Fg(ui.Hex(0xFFFFFF))
	})
}
```

### 2. `Handle.Anchor(fn func(a *ui.NodeAnchor))`

`Handle.Anchor` is an **observation hook**, not a positioning modifier. After layout and scene emission, Etch invokes `fn` whenever the node's resolved `Bounds`, `VisibleRect`, `Scale`, or `Visible` state updates. Assign `a.OnUnmount` inside `fn` to run cleanup when the node unmounts or the callback is cleared (`Handle.Anchor(nil)`).

```go [node_anchor.go]
type NodeAnchor struct {
	OnUnmount   func()
	Bounds      geom.RectF // Resolved viewport bounds in DIPs
	VisibleRect geom.RectF // Clipped visible intersection in DIPs
	Scale       float32    // Display scale factor
	Visible     bool       // Alive, not hidden, and VisibleRect has non-zero area
}
```

Use `Handle.Anchor` when embedding external/native views or syncing an external OS flyout's `SetAnchor(a.Bounds)` continuously as a scrolled element moves.

## Common Pitfalls

1. **Drawing an opaque background inside a vibrant/popover flyout:** Always check `c.Env().ShowsMaterial` inside a flyout built with `Popover: true` or `Vibrancy != ""` and paint `ui.Transparent()` when `true`, falling back to an opaque surface color only when `false` (e.g., Linux or reduced transparency).
2. **Leaking an open `*ui.Flyout` on unmount:** A flyout opened with `c.OpenFlyout` owns a child `ui.View` and OS window. Register a disposer via `ui.Use` (implementing `Dispose()` or `Close() error`) to close it when the triggering scope unmounts.
3. **Forgetting `c.OpenFlyout` can return `nil`:** In headless mode (or tests without `uitest.MockFlyoutHost`), `OpenFlyout` returns `nil`. Guard the returned handle before calling `Show`/`OnClose`.
4. **Confusing `Handle.Anchor` and `Handle.AnchorTo`:** Use `Handle.AnchorTo(ref, opts)` (or `PortalOpts.AnchorRef`) to position an in-window overlay relative to a widget; use `Handle.Anchor(fn)` to observe a widget's resolved `Bounds`/`VisibleRect`.
5. **Modal backdrop click bubbling into dialog content:** When placing a modal card inside a full-viewport `ui.Portal` with `DismissOnOutside: true`, the click-outside check tests whether the clicked node is a descendant of the portal root. If your backdrop *is* the portal root, clicking the backdrop is *inside* the portal—either handle backdrop clicks explicitly on the backdrop (with `e.StopPropagation()` on the card) or put the backdrop in a sibling node below the portal card.

## See Also

- [App & Windows](./app-and-windows.md) · [Views, Scopes & State](./views-scopes-and-state.md) · [Layout](./layout.md)
- [Kit Overlays & Focus](../motion-and-kit/kit-overlays-and-focus.md) · [Testing (`uitest`)](../tooling-and-testing/testing-with-uitest.md) · [`etch` & `ui` API](../../reference/etch-and-ui-api.md)
