+++
title = "Overlays & Focus Primitives"
nav_title = "Overlays & Focus"
description = "Transient overlay widgets in kit/overlay (Dialogs, Sheets, Popovers, Tooltips, Menus with OS-backed Flyout windows, Toasts) and reusable kit/focus primitives."
badge = "L3"
+++

# Overlays (`kit/overlay`) & Focus Primitives (`kit/focus`)

This guide covers all transient overlay widgets in `github.com/ekesti/etch/kit/overlay` — including how menus seamlessly upgrade to OS-backed `ui.Flyout` windows — and the reusable focus, selection, typeahead, and hover-coordination primitives in `github.com/ekesti/etch/kit/focus`.

```go [imports.go]
// Imports used on this page
import (
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/ui"
)
```

## Part 1: `kit/overlay`

Every overlay wraps its enter/exit lifecycle in [`ui.Presence`](./presence-and-flip.md) (via `opts.Transition ui.TransitionSpec`) and passes an **`overlay.OverlayState`** snapshot to your render callback:

```go [overlay_state.go]
type OverlayState struct {
	Open        bool     // true while logically open
	Entering    bool     // true during enter transition
	Exiting     bool     // true during exit transition (still mounted until settled)
	Progress    ui.Float // L1 channel in [0..1] for zero-rebuild BindOpacity/BindScale/etc.
	InFlyout    bool     // true when hosted in an OS-backed ui.Flyout window
	HasMaterial bool     // true when the OS flyout surface provides native material vibrancy
}
```

### `Dialog`, `AlertDialog`, and `Sheet`

```go [dialog_sigs.go]
func Dialog(c *ui.Ctx, open *ui.State[bool], render func(*ui.Ctx, DialogParts), opts ...DialogOpts)
func AlertDialog(c *ui.Ctx, open *ui.State[bool], render func(*ui.Ctx, DialogParts), opts ...DialogOpts)
func Sheet(c *ui.Ctx, open *ui.State[bool], side SheetSide, render func(*ui.Ctx, DialogParts), opts ...DialogOpts)
```

- **`Dialog`**: Centered modal (or `NonModal: true`) overlay with a full-viewport backdrop portal (`DialogParts.Backdrop`) and a `RoleDialog` panel (`DialogParts.Panel`).
- **`AlertDialog`**: Sets `Alert: true` (`RoleAlertDialog`) and `NoDismissOnOutside: true` so destructive confirmations require an explicit user choice or :kbd[Esc].
- **`Sheet`**: Edge-docked drawer pinned to `SheetRight`, `SheetLeft`, `SheetTop`, or `SheetBottom`.

#### `DialogOpts` & `DialogParts`

| Field | Type | Default / Behavior |
| --- | --- | --- |
| `Label`, `Description`, `TestID` | `string` | Accessibility attributes on the `RoleDialog`/`RoleAlertDialog` panel. |
| `Alert`, `NonModal` | `bool` | `NonModal: true` makes the backdrop pass-through so background controls stay clickable. |
| `NoDismissOnOutside`, `NoDismissOnEscape` | `bool` | Opt out of default outside-click or :kbd[Esc] dismissal. |
| `NoFocusTrap` | `bool` | Disables default portal focus trapping (`FocusTrap: true` by default). |
| `InitialFocus`, `ReturnFocus` | `*ui.Ref` | Explicit focus target on open (default: panel itself) and on close (default: restores pre-open focus via the focus trap, only if focus is still inside the dialog). You can also set initial focus dynamically inside `render` via `d.SetInitialFocus(ref)`. |
| `ZOrder`, `Transition` | `int32`, `ui.TransitionSpec` | Portal Z-order and enter/exit choreography. |
| `OnBeforeDismiss` | `func(ui.DismissReason) bool` | Veto hook called before :kbd[Esc], outside click, or `d.Close()`. Return `false` to keep the dialog open (e.g. unsaved changes check). |
| `OnDismiss` | `func(ui.DismissReason)` | Fires after the dialog closes with the exact `ui.DismissReason`. |

::callout
+++
type = "note"
title = "One-frame focus-restoration grace period"
+++
Even for instant (`Transition: ui.TransitionSpec{}`) dialogs, `Dialog` holds the invisible, untrapped portal alive for one frame after closing when restoring focus via the focus trap so focus reliably returns to the triggering control before the subtree frees.
::

#### Examples: `Dialog`, `AlertDialog`, and `Sheet`

Inside the render callback, `d.Backdrop` is already mounted and `d.Panel` is already mounted inside it — style `d.Backdrop` directly (without calling `d.Backdrop.Body`) and put your content inside `d.Panel.Body(...)`:

::code-group

```go [dialog.go]
// Animated modal Dialog with explicit initial focus
dialogOpen := ui.UseState(c, false)
cancelRef := ui.UseRef(c)

overlay.Dialog(c, dialogOpen, func(c *ui.Ctx, d overlay.DialogParts) {
	d.Backdrop.Bg(ui.WithAlpha(c, ui.Hex(0x000000), ui.Lerp(c, 0, 0.55, d.State.Progress)))
	d.SetInitialFocus(cancelRef)

	d.Panel.W(ui.Px(380)).PadAll(20).Gap(12).Radius(12).
		Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155))).
		Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 24, OffsetY: 10}).
		BindOpacity(d.State.Progress).
		BindScale(ui.Lerp(c, 0.96, 1.0, d.State.Progress)).
		Body(func() {
			ui.Text(c, "Rename Project", ui.TextStyle{Size: 16, Weight: 600})
			ui.Text(c, "Choose a new display name for this workspace.", ui.TextStyle{Size: 13}).Fg(ui.Hex(0x94A3B8))
			ui.Row(c).W(ui.Fill).Justify(ui.AlignEnd).Gap(8).Body(func() {
				control.Button(c, d.Close, control.ButtonOpts{Label: "Cancel"}).
					Ref(cancelRef).PadXY(12, 7).Radius(6).Bg(ui.Hex(0x1E293B)).
					Body(func() { ui.Text(c, "Cancel", ui.TextStyle{Size: 13}) })
				control.Button(c, func() { saveName(); d.Close() }, control.ButtonOpts{Label: "Save"}).
					PadXY(12, 7).Radius(6).Bg(ui.Hex(0x2563EB)).
					Body(func() { ui.Text(c, "Save", ui.TextStyle{Size: 13}).Fg(ui.Hex(0xFFFFFF)) })
			})
		})
}, overlay.DialogOpts{
	Label:      "Rename Project",
	Transition: ui.TransitionDefault(),
})
```

```go [alert_dialog.go]
// Destructive AlertDialog (RoleAlertDialog; outside clicks do not dismiss)
confirmDelete := ui.UseState(c, false)
overlay.AlertDialog(c, confirmDelete, func(c *ui.Ctx, d overlay.DialogParts) {
	d.Backdrop.Bg(ui.WithAlpha(c, ui.Hex(0x000000), ui.Lerp(c, 0, 0.6, d.State.Progress)))
	d.Panel.W(ui.Px(340)).PadAll(20).Gap(12).Radius(12).
		Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x7F1D1D))).
		BindOpacity(d.State.Progress).
		Body(func() {
			ui.Text(c, "Delete file permanently?", ui.TextStyle{Size: 15, Weight: 600})
			ui.Row(c).W(ui.Fill).Justify(ui.AlignEnd).Gap(8).Body(func() {
				control.Button(c, d.Close, control.ButtonOpts{Label: "Cancel"}).
					PadXY(12, 7).Radius(6).Bg(ui.Hex(0x1E293B)).
					Body(func() { ui.Text(c, "Cancel", ui.TextStyle{Size: 13}) })
				control.Button(c, func() { deleteFile(); d.Close() }, control.ButtonOpts{Label: "Delete"}).
					PadXY(12, 7).Radius(6).Bg(ui.Hex(0xDC2626)).
					Body(func() { ui.Text(c, "Delete", ui.TextStyle{Size: 13}).Fg(ui.Hex(0xFFFFFF)) })
			})
		})
}, overlay.DialogOpts{
	Label:      "Confirm deletion",
	Transition: ui.TransitionDefault(),
})
```

```go [sheet.go]
// Right-docked slide-over Sheet drawer
inspectorOpen := ui.UseState(c, false)
overlay.Sheet(c, inspectorOpen, overlay.SheetRight, func(c *ui.Ctx, d overlay.DialogParts) {
	d.Backdrop.Bg(ui.WithAlpha(c, ui.Hex(0x000000), ui.Lerp(c, 0, 0.4, d.State.Progress)))
	d.Panel.W(ui.Px(320)).PadAll(16).Gap(12).
		Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x1E293B))).
		BindTranslateX(ui.Lerp(c, 320, 0, d.State.Progress)).
		Body(func() {
			ui.Text(c, "Inspector", ui.TextStyle{Size: 15, Weight: 600})
			renderInspectorFields(c)
		})
}, overlay.DialogOpts{
	Label:      "Inspector",
	Transition: ui.TransitionDefault(),
})
```

::

### `Popover` and `AttachPopover`

```go [popover_sigs.go]
func Popover(c *ui.Ctx, open *ui.State[bool], renderTrigger func(*ui.Ctx, ui.Handle, bool), renderContent func(*ui.Ctx, PopoverContent), opts ...PopoverOpts) ui.Handle
func AttachPopover(c *ui.Ctx, el ui.Handle, open *ui.State[bool], renderContent func(*ui.Ctx, PopoverContent), opts ...PopoverOpts) ui.Handle
```

Anchored overlay (`ui.AnchorOpts` defaults to `AnchorBottom`, `AnchorStart`, `Offset: 4`, `Margin: 8`) with `RoleButton` + `AccessExpanded` + `HasPopup` + `Controls` on the trigger, toggle on click / :kbd[Enter] / :kbd[Space] / `AccessPress`, outside-click suppression (so clicking the trigger while open closes cleanly without immediately reopening), and focus return to the trigger on :kbd[Esc].

- **`PopoverOpts`**: `Anchor`, `ZOrder`, `Modal`, `Disabled`, `NoDismissOnOutside`, `NoDismissOnEscape`, `FocusTrap`, `HasPopup` (default `PopupDialog`; selects content ARIA role automatically: `RoleMenu`, `RoleList`, `RoleTree`, `RoleGrid`, `RoleDialog`, or `RolePopup`), `Label`, `Description`, `TestID`, `Transition`, `OnBeforeDismiss`, `OnDismiss`.
- **`PopoverContent`**: `{Handle ui.Handle, State OverlayState, TriggerKey ui.NodeKey, Close func()}`.
- Use **`AttachPopover`** to attach popover behavior directly onto an existing handle (such as a `control.Button` or custom icon) in the same build pass that created `el`.

#### Examples: `Popover` and `AttachPopover`

::code-group

```go [popover.go]
// Standalone Popover with custom trigger
filterOpen := ui.UseState(c, false)
overlay.Popover(c, filterOpen,
	func(c *ui.Ctx, h ui.Handle, open bool) {
		h.PadXY(10, 6).Radius(6).Bg(ui.Hex(0x1E293B)).Body(func() {
			ui.Text(c, "Filters", ui.TextStyle{Size: 13})
		})
	},
	func(c *ui.Ctx, p overlay.PopoverContent) {
		p.Handle.W(ui.Px(220)).PadAll(12).Gap(8).Radius(8).
			Bg(ui.Hex(0x1E293B)).Border(ui.Stroke(1, ui.Hex(0x334155))).
			Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 14, OffsetY: 6}).
			BindOpacity(p.State.Progress).
			Body(func() {
				ui.Text(c, "Filter by status", ui.TextStyle{Size: 12, Weight: 600})
				control.Button(c, p.Close, control.ButtonOpts{Label: "Apply"}).
					PadXY(10, 5).Radius(5).Bg(ui.Hex(0x2563EB)).
					Body(func() { ui.Text(c, "Apply", ui.TextStyle{Size: 12}).Fg(ui.Hex(0xFFFFFF)) })
			})
	},
	overlay.PopoverOpts{Label: "Filters", Transition: ui.TransitionDefault()},
)
```

```go [attach_popover.go]
// AttachPopover onto an already-created Handle in the same build pass
infoOpen := ui.UseState(c, false)
badge := ui.Row(c).PadXY(8, 4).Radius(6).Bg(ui.Hex(0x1E293B)).Body(func() {
	ui.Text(c, "ℹ", ui.TextStyle{Size: 13})
})
overlay.AttachPopover(c, badge, infoOpen, func(c *ui.Ctx, p overlay.PopoverContent) {
	p.Handle.W(ui.Px(200)).PadAll(10).Radius(8).
		Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155))).
		BindOpacity(p.State.Progress).
		Body(func() {
			ui.Text(c, "Synced 2 seconds ago.", ui.TextStyle{Size: 12})
		})
}, overlay.PopoverOpts{Label: "Sync status", Transition: ui.TransitionDefault()})
```

::

### `Tooltip`, `AttachTooltip`, and `ProvideTooltipGroup`

```go [tooltip_sigs.go]
func Tooltip(c *ui.Ctx, renderTrigger func(*ui.Ctx, ui.Handle), renderTip func(*ui.Ctx, ui.Handle, OverlayState), opts ...TooltipOpts) ui.Handle
func AttachTooltip(c *ui.Ctx, el ui.Handle, renderTip func(*ui.Ctx, ui.Handle, OverlayState), opts ...TooltipOpts) ui.Handle
func ProvideTooltipGroup(c *ui.Ctx, opts focus.HoverDelayOpts, body func())
```

Virtual-clock hover and keyboard-focus tooltips (`RoleTooltip`, `ModalExempt: true`, default `ZOrder: 20000`, `DescribedBy` linkage on the trigger). Opens after `OpenDelay` (`400ms` default) on hover, immediately on visible keyboard focus, and dismisses immediately on pointer down, blur, or :kbd[Esc].

- **Warmup / Cooldown Coordination**: Wrap a toolbar or button cluster in `overlay.ProvideTooltipGroup(c, focus.HoverDelayOpts{OpenDelay: 400 * time.Millisecond, SkipDelay: 300 * time.Millisecond}, func() { ... })`. Once any tooltip in the group opens, moving the pointer to sibling triggers opens their tooltips instantaneously (`0ms`) within the `SkipDelay` cooldown window, while ensuring only one tooltip in the group is open at a time.
- **Interactive Tooltips**: Set `TooltipOpts{Interactive: true, BridgeGrace: 100 * time.Millisecond}` to allow the pointer to move into the tooltip portal without closing it (non-interactive tooltips are `.PassThrough()`).
- **Explicit Zero Delays**: Set `HasOpenDelay: true` / `HasCloseDelay: true` to explicitly pass `0` and override group defaults.

#### Example: `ProvideTooltipGroup` with `Tooltip` & `AttachTooltip`

```go [tooltip_group.go]
overlay.ProvideTooltipGroup(c, focus.HoverDelayOpts{
	OpenDelay: 400 * time.Millisecond,
	SkipDelay: 300 * time.Millisecond, // Sibling tooltips open in 0ms while warm
}, func() {
	ui.Row(c).Gap(6).Body(func() {
		// 1. Standalone Tooltip wrapper
		overlay.Tooltip(c,
			func(c *ui.Ctx, h ui.Handle) {
				h.PadXY(8, 6).Radius(6).Bg(ui.Hex(0x1E293B)).Body(func() {
					ui.Text(c, "⌘S", ui.TextStyle{Size: 12})
				})
			},
			func(c *ui.Ctx, h ui.Handle, st overlay.OverlayState) {
				h.PadXY(8, 5).Radius(6).Bg(ui.Hex(0x020617)).
					Border(ui.Stroke(1, ui.Hex(0x334155))).
					BindOpacity(st.Progress).
					Body(func() {
						ui.Text(c, "Save document", ui.TextStyle{Size: 12}).Fg(ui.Hex(0xF8FAFC))
					})
			},
			overlay.TooltipOpts{Label: "Save document", Transition: ui.TransitionDefault()},
		)

		// 2. AttachTooltip directly onto an existing control.Button
		shareBtn := control.Button(c, onShare, control.ButtonOpts{Label: "Share"}).
			PadXY(8, 6).Radius(6).Bg(ui.Hex(0x1E293B)).
			Body(func() { ui.Text(c, "Share", ui.TextStyle{Size: 12}) })

		overlay.AttachTooltip(c, shareBtn, func(c *ui.Ctx, h ui.Handle, st overlay.OverlayState) {
			h.PadXY(8, 5).Radius(6).Bg(ui.Hex(0x020617)).
				Border(ui.Stroke(1, ui.Hex(0x334155))).
				BindOpacity(st.Progress).
				Body(func() {
					ui.Text(c, "Copy shareable link", ui.TextStyle{Size: 12}).Fg(ui.Hex(0xF8FAFC))
				})
		}, overlay.TooltipOpts{Label: "Copy shareable link", Transition: ui.TransitionDefault()})
	})
})
```

### `Menu`, `ContextMenu`, `MenuBar`, and OS-Backed `MenuFlyout`

Etch's menu family shares one full-featured menu engine (`menu.go`) supporting:

- **7 `MenuItemKind` entries**: `MenuAction`, `MenuCheckbox`, `MenuRadio`, `MenuSeparator`, `MenuGroup` (supports nested `Children` flattened automatically beneath a `RoleHeading` header), `MenuSubmenu`, and **`MenuPalette`** (horizontal color/swatch picker row navigated with :kbd[←] / :kbd[→] and activated via :kbd[Enter] / :kbd[Space] or `MenuRenderItemState.SelectSwatch(idx)`).
- **Safe-triangle submenu hover intent**: Moving diagonally from a parent submenu row toward its open submenu receives a `600ms` safe-triangle grace window (`220ms` standard sibling close delay) so users never accidentally close submenus while crossing sibling rows.
- **`MenuCloseMode`**: `MenuCloseDefault` (closes on `MenuAction`, stays open on checkboxes/radios), `MenuCloseAlways`, or `MenuCloseNever`.
- **Full keyboard & typeahead**: :kbd[↑] / :kbd[↓] / :kbd[Home] / :kbd[End] / :kbd[PageUp] / :kbd[PageDown], :kbd[→] opens submenus (or advances `MenuPalette` swatch / `MenuBar` section), :kbd[←] closes submenus (or moves to previous `MenuPalette` swatch / `MenuBar` section), :kbd[Enter] / :kbd[Space] activates, :kbd[Esc] closes current level, and printable characters trigger `focus.Typeahead`.

#### Menu Entry Points

| Function | Use Case |
| --- | --- |
| `overlay.Menu(c, open, items, renderTrigger, renderItem, opts ...MenuOpts) ui.Handle` | Dropdown menu anchored to a trigger button (`RoleButton`, `HasPopup: PopupMenu`, `AccessExpanded`). |
| `overlay.ContextMenu(c, items, renderTarget, renderItem, opts ...ContextMenuOpts) ui.Handle` | Wraps a target region (`RoleGroup`, `ActionShowMenu`); opens at cursor on right-click, optional :kbd[Ctrl] + Click (`CtrlClickAuto` = enabled on macOS), `KeyContextMenu`, or :kbd[⇧] :kbd[F10]. Optional `OnNativeOpen func(x, y float32) bool` lets you intercept with `c.PopupMenu(...)` natively and fall back to the drawn menu when returning `false`. |
| `overlay.AttachContextMenu(c, el, items, renderItem, opts ...ContextMenuOpts) ui.Handle` | Attaches context menu triggers to an existing `ui.Handle` without modifying its accessibility role or focusability. |
| `overlay.PopupContextMenu(c, PopupContextMenuOpts)` | Standalone controlled context menu opened at arbitrary window DIP `(X, Y)` (used by [`kit/edit`](./kit-controls-and-edit.md)'s built-in edit context menu). |
| `overlay.MenuBar(c, sections, renderTrigger, renderItem, opts ...MenuBarOpts) ui.Handle` | Horizontal `RoleMenuBar` with roving :kbd[←] / :kbd[→] navigation and instant hover-switching between sections while any menu is open. |
| `overlay.EditMenuItems(enabled, run)` | Helper returning standard `Cut`, `Copy`, `Paste`, `Select All` `[]MenuItem` with platform shortcuts (`⌘X` on macOS, `Ctrl+X` elsewhere). |

#### Pairing Menus with OS-Backed `Flyout` Windows (`menu_flyout.go`)

Standard in-window [`ui.Portal`](../core/flyouts-and-portals.md) menus are clipped by the host window's bounds. By enabling **`Flyout: true`** on `MenuOpts`, `ContextMenuOpts`, or `MenuBarOpts`, Etch automatically upgrades the menu and all its nested submenus into **real OS-backed child `ui.Flyout` windows** via `c.OpenFlyout(ui.FlyoutSpec{...}, ...)`:

```mermaid
flowchart LR
    MENU["Menu / ContextMenu / MenuBar"] --> CHK{"Flyout: true?"}
    CHK -- "No" --> PORTAL["In-window ui.Portal (InFlyout: false)"]
    CHK -- "Yes" --> OPEN["c.OpenFlyout(FlyoutSpec)"]
    OPEN -- "Supported" --> OS["OS-backed ui.Flyout Window (InFlyout: true, HasMaterial)"]
    OPEN -- "Returns nil (headless / unsupported)" --> PORTAL
```

| Flyout Option | Type | Description |
| --- | --- | --- |
| `Flyout` | `bool` | Hosts the root menu and every nested submenu in OS-backed `ui.Flyout` windows that can extend beyond the parent window frame and receive native window shadows. |
| `FlyoutMaterial` | `bool` | Requests OS-native translucent vibrancy/blur material behind the flyout surface (check `st.HasMaterial` in `RenderContainer` to avoid painting an opaque background over native material). |
| `FlyoutRadius` | `float32` | Corner radius in DIPs applied to the native flyout window clip/material mask. |
| `FlyoutFadeIn` | `bool` | Enables native OS flyout fade-in animation. |
| `FlyoutSubmenuPad` | `float32` | Vertical anchor padding in DIPs so submenu first items align cleanly with their parent menu row. |

::callout
+++
type = "tip"
title = "Automatic Graceful Fallback"
+++
In headless `uitest` runs (unless testing flyouts via `uitest`'s flyout support) or environments where `c.OpenFlyout` returns `nil`, `renderMenuFlyout` automatically falls back to the in-window `ui.Portal` path with zero code changes. When running inside a flyout, `OverlayState.InFlyout` is `true` and `OverlayState.HasMaterial` reflects `fc.Env().ShowsMaterial`, allowing your `RenderContainer` to adapt seamlessly.
::

```go [menu_flyout.go]
overlay.Menu(c, menuOpen, items, renderTrigger, renderItem, overlay.MenuOpts{
	Label:          "File actions",
	Flyout:         true,
	FlyoutMaterial: true,
	FlyoutRadius:   8,
	FlyoutFadeIn:   true,
	RenderContainer: func(c *ui.Ctx, h ui.Handle, st overlay.OverlayState) {
		h = h.Radius(8).PadAll(4)
		if !st.HasMaterial {
			h = h.Bg(ui.Hex(0x1E293B)).Border(ui.Stroke(1, ui.Hex(0x334155)))
		}
		if !st.InFlyout {
			// Only paint software shadow when rendered inside an in-window Portal;
			// OS Flyout windows provide native window shadows.
			h = h.Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 16, OffsetY: 6})
		}
	},
})
```

#### Examples: `ContextMenu` (`Flyout: true` vs Portal) and `AttachContextMenu`

::code-group

```go [context_menu_flyout.go]
menuItems := []overlay.MenuItem{
	{ID: "rename", Kind: overlay.MenuAction, Label: "Rename", Shortcut: "F2", OnSelect: onRename},
	{ID: "dup", Kind: overlay.MenuAction, Label: "Duplicate", OnSelect: onDuplicate},
	{Kind: overlay.MenuSeparator},
	{ID: "del", Kind: overlay.MenuAction, Label: "Delete", OnSelect: onDelete},
}

renderMenuItem := func(c *ui.Ctx, h ui.Handle, it overlay.MenuItem, st overlay.MenuRenderItemState) {
	if it.Kind == overlay.MenuSeparator {
		h.W(ui.Fill).H(ui.Px(1)).Bg(ui.RGBA(1, 1, 1, 0.12))
		return
	}
	bg := ui.Transparent()
	if st.Highlighted {
		bg = ui.Hex(0x2563EB)
	}
	h.W(ui.Fill).PadXY(10, 6).Radius(4).Justify(ui.AlignSpaceBetween).Bg(bg).Body(func() {
		ui.Text(c, it.Label, ui.TextStyle{Size: 13})
		if it.Shortcut != "" {
			ui.Text(c, it.Shortcut, ui.TextStyle{Size: 11}).Fg(ui.Hex(0x94A3B8))
		}
	})
}

// ContextMenu with OS-backed Flyout: true (auto-falls back to Portal when unavailable)
overlay.ContextMenu(c, menuItems,
	func(c *ui.Ctx, h ui.Handle) {
		h.Size(ui.Px(260), ui.Px(120)).PadAll(12).Radius(8).Bg(ui.Hex(0x0F172A)).Body(func() {
			ui.Text(c, "Right-click anywhere on this card", ui.TextStyle{Size: 13})
		})
	},
	renderMenuItem,
	overlay.ContextMenuOpts{
		Label:          "Card actions",
		Flyout:         true, // Set false to always stay inside an in-window ui.Portal
		FlyoutMaterial: true,
		FlyoutRadius:   8,
		RenderContainer: func(c *ui.Ctx, h ui.Handle, st overlay.OverlayState) {
			h = h.W(ui.Px(180)).PadAll(4).Radius(8)
			if !st.HasMaterial {
				h = h.Bg(ui.Hex(0x1E293B)).Border(ui.Stroke(1, ui.Hex(0x334155)))
			}
			if !st.InFlyout {
				h = h.Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 14, OffsetY: 6})
			}
		},
	},
)
```

```go [attach_context_menu.go]
// AttachContextMenu onto an existing row Handle without altering its ARIA role
row := ui.Row(c).W(ui.Fill).PadXY(10, 6).Radius(6).Body(func() {
	ui.Text(c, "Quarterly Report.pdf", ui.TextStyle{Size: 13})
})
overlay.AttachContextMenu(c, row, menuItems, renderMenuItem, overlay.ContextMenuOpts{
	Label: "File actions", // Flyout defaults to false (in-window ui.Portal)
	RenderContainer: func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
		h.W(ui.Px(180)).PadAll(4).Radius(8).
			Bg(ui.Hex(0x1E293B)).Border(ui.Stroke(1, ui.Hex(0x334155))).
			Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 14, OffsetY: 6})
	},
})
```

::

### `ToastStore` and `Toaster`

```go [toast_store.go]
store := overlay.NewToastStore() // thread-safe; safe to call Push/Update/Dismiss from goroutines
id := store.Push(overlay.ToastSpec{
	Title:       "Exporting…",
	Description: "Rendering 12 pages",
	Severity:    overlay.ToastInfo,
	Duration:    -1, // persistent until updated or dismissed (0 defaults to 4s)
})
// Later, update in place (restarts countdown and re-announces to screen readers):
store.Update(id, overlay.ToastSpec{
	Title:    "Export complete",
	Severity: overlay.ToastSuccess,
	Duration: 4 * time.Second,
})
```

Mount **`overlay.Toaster(c, store, renderToast, opts ...ToasterOpts)`** once near your app root:

- **Zero 60 Hz polling**: `Toaster` schedules a single keyed `ui.After` timer for the earliest expiring non-paused toast.
- **Hover & Focus Pause**: Hovering or focusing a toast automatically pauses its countdown (`NoPauseOnHover` / `NoPauseOnFocus` to disable).
- **Modal Exemption & Live Regions**: By default (`NoModalExempt: false`, default `ZOrder: 10000`), toasts remain visible, interactive, and accessible even above modal dialogs. `ToastInfo`/`ToastSuccess` use `RoleStatus` + `c.Announce`; `ToastWarning`/`ToastError` use `RoleAlert` + `c.Alert`.
- **Options (`ToasterOpts`)**: `MaxVisible` (default `5`), `ZOrder`, `NoModalExempt`, `NoPauseOnHover`, `NoPauseOnFocus`, `Position` (`ToastBottomRight`, `ToastBottomLeft`, `ToastTopRight`, `ToastTopLeft`, `ToastTopCenter`, `ToastBottomCenter`), `Margin` (default `16` DIP), `Gap` (default `8` DIP), `Label` (default `"Notifications"`), `TestID`, `Transition`.
- **`ToastParts`**: `{Handle, Item ToastItem, State OverlayState, Dismiss func()}`. Pressing :kbd[Esc] on a focused toast or triggering AT `AccessCollapse` dismisses it (unless `NonDismissible: true`).

#### Example: Rendering `overlay.Toaster`

```go [toaster.go]
overlay.Toaster(c, store, func(c *ui.Ctx, p overlay.ToastParts) {
	accent := ui.Hex(0x3B82F6)
	switch p.Item.Spec.Severity {
	case overlay.ToastSuccess:
		accent = ui.Hex(0x22C55E)
	case overlay.ToastWarning:
		accent = ui.Hex(0xF59E0B)
	case overlay.ToastError:
		accent = ui.Hex(0xEF4444)
	}

	p.Handle.W(ui.Px(300)).PadXY(14, 10).Gap(10).Radius(8).Cross(ui.AlignCenter).
		Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, accent)).
		Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 14, OffsetY: 6}).
		BindOpacity(p.State.Progress).
		BindTranslateY(ui.Lerp(c, 10, 0, p.State.Progress)).
		Body(func() {
			ui.Col(c).W(ui.Flex(1)).Gap(2).Body(func() {
				ui.Text(c, p.Item.Spec.Title, ui.TextStyle{Size: 13, Weight: 600}).Fg(ui.Hex(0xF8FAFC))
				if p.Item.Spec.Description != "" {
					ui.Text(c, p.Item.Spec.Description, ui.TextStyle{Size: 12}).Fg(ui.Hex(0x94A3B8))
				}
			})
			if !p.Item.Spec.NonDismissible {
				control.Button(c, p.Dismiss, control.ButtonOpts{Label: "Dismiss"}).
					PadXY(6, 4).Radius(4).Body(func() {
						ui.Text(c, "×", ui.TextStyle{Size: 14}).Fg(ui.Hex(0x94A3B8))
					})
			}
		})
}, overlay.ToasterOpts{
	Position:   overlay.ToastBottomRight,
	Margin:     ui.PadAll(16),
	Gap:        8,
	MaxVisible: 5,
	Transition: ui.TransitionDefault(),
})
```

## Part 2: `kit/focus`

Package `github.com/ekesti/etch/kit/focus` provides the standalone headless building blocks you can use directly when authoring custom accessible widgets.

### `focus.RovingController`

Implements WAI-ARIA roving tabindex (`0` on the active enabled item, `-1` on all others). Retain via [`ui.Use`](../core/views-scopes-and-state.md).

| Method | Description |
| --- | --- |
| `NewRovingController(opts RovingOpts, activeIndex ...int)` | `RovingOpts{Orientation (Horizontal/Vertical/Both), Loop, RTL, PageStep (default 5)}`. |
| `Begin(count)` / `Register(i, ref, disabled)` | Standard registration per build pass. |
| `BeginVirtual(count, isDisabled func(int) bool)` | Virtualized `O(1)`-memory mode for [`ui.Viewport`](../core/layout.md) lists. |
| `TabIndex(c, i) int` | Returns `0` for the active item and `-1` otherwise (subscribes `c` when non-nil). |
| `ActiveIndex()` / `TrackActive(c)` / `SetActive(i)` / `FocusItem(i)` | Read, subscribe, update, or move focus to item `i`. |
| `Move(cur, step)` / `FirstEnabled()` / `LastEnabled()` | Pure index computation skipping disabled items. |
| `HandleKey(c, cur, ev) (nextIdx int, handled bool)` | Processes Arrows (RTL-aware), :kbd[Home], :kbd[End], :kbd[PageUp], :kbd[PageDown], focuses target, and stops propagation. |

### `focus.SelectionModel[T]`

Reactive single- or multi-item selection store with range-anchor tracking and zero-allocation membership checks.

- **Constructors**: `NewSelectionModel[T](mode, initial...)` (comparable `T`) or `NewKeyedSelectionModel[T](mode, keyFn, initial...)` (any `T`). Modes: `SelectionSingle`, `SelectionMultiple`, `SelectionNone`.
- **Reactivity**: Call `sel.Version(c)` inside a `ui.Scope` to subscribe to mutations; register `sel.SetOnChange(func([]T))` for imperative callbacks.
- **Queries**: `IsSelected(item)` (zero allocations), `Count()`, `First()`, `Items()`, `Mode()`, `HasKey()`.
- **Mutations**: `Select`, `Deselect`, `Toggle`, `SetSelected`, `SelectAll(ordered, disabled)`, `SelectRange(ordered, from, to)`, `SelectFromAnchor(ordered, target, disabled)`, `Clear`, and **`HandleClick(ordered, target, mods, disabled)`** (implements OS Shift-range / Cmd-or-Ctrl-toggle / plain-click semantics).

::callout
+++
type = "tip"
title = "O(1) Dense Integer Range Fast Path"
+++
On a `SelectionModel[int]` without a custom key, calling `SelectRange(nil, from, to)` stores `[from, to]` plus an exclusion set in **`O(1)` memory**, enabling Shift-selecting hundreds of thousands of virtualized rows instantaneously.
::

### `focus.Typeahead`

WAI-ARIA buffered prefix matcher with automatic repeated-character cycling (`"bbb"` cycles through all enabled items beginning with `'b'`).

- **`ResetDelay`** (default `500ms`): Clears the accumulated buffer after idle time based on event timestamps (deterministic under `uitest`).
- **`MatchKey(ev, count, start, label, disabled)`**: Extracts printable non-space keys (ignoring :kbd[Ctrl] / :kbd[Alt] / :kbd[Super] shortcuts) and delegates to `MatchText`.
- **`MatchText(s, now, count, start, label, disabled)`** and **`Clear()`**.

### `focus.DismissReason` & `focus.HoverDelayGroup`

::param-field
+++
name = "focus.DismissReason"
type = 'type DismissReason = ui.DismissReason'
+++
Type alias of `ui.DismissReason` with constants `DismissProgrammatic`, `DismissEscape`, `DismissOutside`, `DismissSelection`, and `DismissBlur`.
::

::param-field
+++
name = "focus.HoverDelayGroup"
type = 'struct'
+++
Virtual-clock warmup/cooldown coordinator: `NewHoverDelayGroup(HoverDelayOpts{OpenDelay, CloseDelay, SkipDelay})`, `AllocID`, `EffectiveOpenDelay`, `IsWarm`, `ActiveID(c)`, `Activate`, and `Deactivate`.
::

## See Also

- [L3 Kit Overview](./kit-overview.md) — Composing `kit/*` widgets with custom design systems
- [Presence & Layout Transitions (FLIP)](./presence-and-flip.md) — How `ui.Presence` powers overlay enter/exit transitions
- [Flyouts & Portals](../core/flyouts-and-portals.md) — Deep dive into `ui.Portal`, `ui.AnchorOpts`, and `Ctx.OpenFlyout`
- [Testing with `uitest`](../tooling-and-testing/testing-with-uitest.md) — Testing overlays, focus traps, announcements, and OS-backed flyouts
- [Kit API Reference](../../reference/kit-api.md) — Complete `kit/overlay` and `kit/focus` symbol and option reference
