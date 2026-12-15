+++
title = "Native Platform Escape Hatches & Input Types"
nav_title = "Native & Input Types"
description = "Platform-scoped escape hatches (native/macos, native/windows, native/linux) that compile on every OS, plus low-level sys/input keycodes, IME, and accessibility vocabulary."
+++

# Native Platform Escape Hatches & Input Types

When cross-platform abstractions aren't enough—for macOS Liquid Glass and Dock menus, Windows 11 Mica backdrops and taskbar toolbars, or zero-copy Metal/Vulkan GPU interop—Etch exposes explicitly scoped packages under `native/*`, alongside the low-level input and accessibility vocabulary in `sys/input` :badge[native/macos]{variant="default"} :badge[native/windows]{variant="default"} :badge[native/linux]{variant="default"} :badge[sys/input]{variant="info"}:

- **`github.com/ekesti/etch/native/macos`** — macOS Vibrancy & Liquid Glass materials, Dock controller, activation policy, window active-appearance override, and Metal/IOSurface interop.
- **`github.com/ekesti/etch/native/windows`** — Windows 11 DWM backdrops (Mica, Acrylic, Tabbed), Taskbar JumpList, and Taskbar Thumbnail Toolbars.
- **`github.com/ekesti/etch/native/linux`** — Shared Vulkan handles (`VkInstance`, `VkPhysicalDevice`, `VkDevice`, `VkQueue`), queue mutex helper, and DMA-BUF support probing.
- **`github.com/ekesti/etch/sys/input`** — Layout-aware `Key`, physical USB HID `KeyCode`, platform-normalized `ModPrimary`, pointer/scroll/cursor enums, `TextInputState` & `TextInputClient` (IME), and `Access*` accessibility vocabulary.

::callout
+++
type = "important"
title = "Universal compilation — zero build tags required"
+++
All three `native/*` packages compile cleanly on macOS, Windows, and Linux with zero build tags required in your application code. On non-target operating systems, functions safely act as documented no-ops or return `0` / `false` / `ErrUnsupported`.
::

### Imports Used on This Page

```go [imports.go]
import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/native/linux"
	"github.com/ekesti/etch/native/macos"
	"github.com/ekesti/etch/native/windows"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/paths"
)
```

---

## 1. macOS Native Integration (`native/macos`)

### Window Vibrancy & Liquid Glass (`vibrancy.go`)

`macos.Vibrancy` is an alias for `etch.Vibrancy`. Pass these constants to `etch.WindowOptions.Vibrancy`, `etch.FlyoutOptions.Vibrancy`, or `win.SetVibrancy(...)` on transparent windows (optionally tinted via `VibrancyTint` / `win.SetVibrancyTint(...)`).

| Category | Constants | Notes |
| :--- | :--- | :--- |
| **Window Areas** (`NSVisualEffectView`) | `VibrancyNone`, `VibrancyWindow`, `VibrancyContent`, `VibrancySidebar`, `VibrancyHeader`, `VibrancyTitlebar`, `VibrancyUnderWindow`, `VibrancyUnderPage` | Translucent AppKit materials behind window regions. `VibrancyUnderWindow` and `VibrancyUnderPage` are macOS-specific. |
| **Transient UI** (`NSVisualEffectView`) | `VibrancyMenu`, `VibrancyPopover`, `VibrancyHUD`, `VibrancySheet`, `VibrancyTooltip`, `VibrancySelection`, `VibrancyFullScreenUI` | Materials for floating panels, menus, tooltips, and fullscreen HUDs. |
| **Liquid Glass** (`NSGlassEffectView`, macOS 26+) | `VibrancyGlass`, `VibrancyGlassClear` | Frosted & edge-refracted glass with a lit rim (`VibrancyGlass` for legible bars/panels; `VibrancyGlassClear` over media/photos). |

```go [macos_vibrancy.go]
win, err := etch.NewWindow(etch.WindowOptions{
	Title:        "Inspector",
	Transparent:  true,
	Vibrancy:     macos.VibrancySidebar,
	VibrancyTint: "rgba(30, 30, 40, 0.15)",
})
```

### Dock Control & Activation Policy (`dock.go`)

Use `macos.Dock` (package-level `*macos.DockController`) and `macos.SetActivationPolicy(...)` to control how your app appears in the Dock and macOS app switcher:

```go [macos_dock.go]
import (
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/native/macos"
	"github.com/ekesti/etch/sys/menu"
)

func configureMacOSDock(customPNG []byte) {
	// Configure a custom Dock right-click menu (safe to call before etch.App.Run):
	dockMenu := menu.NewMenu([]*menu.MenuItem{
		{Label: "New Window", Click: func(*menu.MenuItem, *etch.Window) { openNewWindow() }},
	})
	macos.Dock.SetMenu(dockMenu)

	// Bounce the Dock icon (critical=true keeps bouncing until the user activates the app):
	bounceID := macos.Dock.Bounce(false)
	macos.Dock.CancelBounce(bounceID)

	// Temporarily replace the Dock icon with a custom PNG (nil restores the bundle icon):
	_ = macos.Dock.SetIcon(customPNG)

	// Menu-bar / tray-only app mode (hides Dock icon, windows can still open):
	macos.SetActivationPolicy(macos.Accessory) // Equivalently: macos.Dock.Hide()
	// Restore normal Dock icon & menu bar:
	macos.SetActivationPolicy(macos.Regular)   // Equivalently: macos.Dock.Show()
	// Also available: macos.Prohibited (hides app entirely), macos.CurrentActivationPolicy()
}
```

::callout
+++
type = "tip"
title = "Cross-platform Dock & Taskbar badges"
+++
Application icon badges are cross-platform and live directly on [`etch.App`](../core/app-and-windows.md) rather than `native/macos`: use `etch.App.SetBadge("3")`, `etch.App.Badge()`, or `etch.App.SetBadgeCount(3)` (`0` or `""` clears the badge).
::

### Active Window Appearance Override (`window.go`)

```go [macos_appearance.go]
// Keep floating panels styled as active even while unfocused (e.g., VibrancyGlassClear panels):
macos.SetWindowActiveAppearance(panelWin, true)
```

::callout
+++
type = "caution"
title = "Private AppKit SPI — incompatible with Mac App Store"
+++
`macos.SetWindowActiveAppearance` calls AppKit's private SPI (`_setForceMainAppearance:`). Future macOS updates may remove it, and **Mac App Store submissions disallow private SPIs**. Use only in directly distributed apps where inactive material desaturation is unacceptable. Ignored on non-macOS platforms.
::

### Zero-Copy Metal & IOSurface Interop (`gpu_darwin.go`)

For custom Metal rendering pipelines, video decoders, or cross-process GPU sharing, `native/macos` exposes Etch's shared Metal device, command queue, and `IOSurfaceRef` lifecycle helpers (all return `0` / `false` / no-op on non-macOS):

```go [macos_metal.go]
mtlDev := macos.MetalDevice()         // id<MTLDevice> (0 if Metal unavailable)
mtlQueue := macos.MetalCommandQueue() // id<MTLCommandQueue>

// Allocate a shared BGRA8 or RGBA8 IOSurfaceRef for zero-copy texture import:
surf := macos.CreateIOSurfaceBGRA(1920, 1080) // or macos.CreateIOSurfaceRGBA(w, h)
defer macos.ReleaseIOSurface(surf)

// Check before recycling a surface buffer in a ring:
if !macos.IOSurfaceInUse(surf) {
	// Safe to write next frame into surf, then pass surf as gfx/gpu.ExternalTextureDesc.Handle
}
```

Pair `surf` with `gfx/gpu.ExternalTextureDesc` to composite zero-copy frames directly inside an Etch `ui.View` (see [External Textures & GPU I/O](../graphics-and-shaders/external-textures-gpu-io.md)).

---

## 2. Windows Native Integration (`native/windows`)

### Windows 11 DWM Backdrops (`backdrop.go`)

`windows.Vibrancy` aliases `etch.Vibrancy` and defines Windows 11 (22H2+) Desktop Window Manager backdrop materials for transparent windows:

| Constant | Value | Effect |
| :--- | :--- | :--- |
| `windows.VibrancyNone` | `""` | Removes system backdrop material. |
| `windows.VibrancyMica` | `"mica"` | Tints the window surface with the desktop wallpaper. |
| `windows.VibrancyAcrylic` | `"acrylic"` | Translucent blur of content behind the window. |
| `windows.VibrancyTabbed` | `"tabbed"` | Tabbed-titlebar variant of Mica. |

```go [windows_backdrop.go]
win, err := etch.NewWindow(etch.WindowOptions{
	Title:       "Notes",
	Transparent: true,
	Vibrancy:    windows.VibrancyMica,
})
// Or update dynamically:
win.SetVibrancy(windows.VibrancyTabbed)
```

### Taskbar JumpList (`jumplist.go`)

Use `windows.JumpList` to populate the **Tasks** category when users right-click your app on the Windows Taskbar:

```go [windows_jumplist.go]
if windows.JumpList.Supported() {
	exe, _ := paths.Get(paths.Exe)
	err := windows.JumpList.SetTasks([]windows.JumpListTask{
		{
			Title:       "New Note",
			Description: "Create a blank note",
			Path:        exe,
			Args:        []string{"--new-note"},
			WorkingDir:  "",
			IconPath:    exe,
			IconIndex:   0,
		},
	})
	if err != nil {
		log.Printf("jumplist error: %v", err)
	}
	current := windows.JumpList.Tasks()
	_ = current
}
```

Every `JumpListTask` must have a non-empty `Title`; if the OS call fails, `JumpList.Tasks()` automatically rolls back to the previous task list.

### Taskbar Thumbnail Toolbar (`thumbbar.go`)

`windows.SetThumbBar(win, buttons)` installs interactive buttons (such as media playback controls) inside the window's Windows Taskbar hover preview:

```go [windows_thumbbar.go]
err := windows.SetThumbBar(win, []windows.ThumbButton{
	{
		Icon:    prevPNG,
		ToolTip: "Previous Track",
		Click:   func(b *windows.ThumbButton, w *etch.Window) { player.Prev() },
	},
	{
		Icon:    pausePNG,
		ToolTip: "Pause",
		Click:   func(b *windows.ThumbButton, w *etch.Window) { player.Toggle() },
	},
	{
		Icon:     nextPNG,
		ToolTip:  "Next Track",
		Disabled: !player.HasNext(),
		Click:    func(b *windows.ThumbButton, w *etch.Window) { player.Next() },
	},
})
```

::callout
+++
type = "important"
title = "Windows ThumbBar constraints enforced by SetThumbBar"
+++
- Must contain between **1 and 7 buttons** (inclusive); returns `etch.ErrWindowClosed` if `win` is nil or destroyed.
- Every button must provide `Icon` bytes on the **first** call.
- Once installed on a window, the **button count cannot change** (Win32 `ITaskbarList3` limitation). Subsequent calls to `SetThumbBar` with the same slice length update icons, tooltips, `Disabled`, `Hidden`, and `Click` handlers in place—and omitting `Icon` on an update reuses that button's previous icon.
::

---

## 3. Linux Native Integration (`native/linux`)

`native/linux` exposes Etch's shared Vulkan device context for zero-copy Vulkan rendering and DMA-BUF texture import (active on `linux && !android && (amd64 || arm64)`; returns `false` / `ErrUnsupported` elsewhere):

```go [linux_vulkan.go]
if vk, ok := linux.VulkanHandles(); ok {
	// vk is linux.VulkanContext:
	//   vk.Instance       uintptr  (VkInstance)
	//   vk.PhysicalDevice uintptr  (VkPhysicalDevice)
	//   vk.Device         uintptr  (VkDevice)
	//   vk.Queue          uintptr  (graphics VkQueue)
	//   vk.QueueFamily    uint32   (graphics queue family index)

	if linux.SupportsDMABuf() {
		// VK_KHR_external_memory_fd + VK_EXT_external_memory_dma_buf are enabled;
		// safe to import DMA-BUF FDs via gfx/gpu.ExternalTextureDesc.
	}

	// Synchronize external VkQueue submissions with Etch's renderer:
	err := linux.WithVulkanQueue(func() {
		submitExternalCommandBuffer(vk.Queue)
	})
	_ = err
}
```

::callout
+++
type = "warning"
title = "Always synchronize external VkQueue submissions"
+++
Always wrap external submissions to `vk.Queue` inside `linux.WithVulkanQueue(...)`. Vulkan requires host-synchronized access to a shared `VkQueue`; submitting without the lock causes undefined behavior or validation errors.
::

---

## 4. Low-Level Input & Accessibility Vocabulary (`sys/input`)

`sys/input` defines pure, dependency-light data types shared across `etch`, `ui`, [`kit/*`](../motion-and-kit/kit-overview.md), and OS backends.

### Layout-Aware `Key` vs. Physical `KeyCode`

Etch distinguishes between **what a key types** (`input.Key`) and **where a key sits physically** (`input.KeyCode`):

| Type | Representation | When to Use |
| :--- | :--- | :--- |
| **`input.Key`** (`uint16`) | Layout-aware key (`KeyA`–`KeyZ`, `Key0`–`Key9`, `KeyEnter`, `KeyEscape`, `KeyBackspace`, `KeyTab`, `KeySpace`, `KeyDelete`, `KeyInsert`, `KeyHome`, `KeyEnd`, `KeyPageUp`, `KeyPageDown`, `KeyLeft`/`Right`/`Up`/`Down`, `KeyF1`–`KeyF12`, punctuation, `KeyContextMenu`, `KeyBack`, `KeyForward`). | Keyboard shortcuts (`Cmd+Z`, `Ctrl+S`), menu navigation, text editing commands—follows QWERTY/AZERTY/Dvorak layouts naturally. |
| **`input.KeyCode`** (`uint16`) | Physical USB HID Keyboard Usage ID (`0x07` page, named after W3C `KeyboardEvent.code`: `CodeKeyA`, `CodeDigit1`, `CodeNumpad0`–`9`, `CodeNumpadEnter`, `CodeF1`–`CodeF24`, `CodeControlLeft`/`Right`, `CodeShiftLeft`/`Right`, `CodeAltLeft`/`Right`, `CodeSuperLeft`/`Right`, `CodeIntlRo`, `CodeKanaMode`, etc.). | Position-based controls (WASD game/canvas navigation), distinguishing left vs. right modifiers, or Numpad vs. top-row digits. |

**Key name & rune helpers:**

- `input.KeyForRune(r rune) input.Key` — Maps ASCII letters, digits, space, and common punctuation to unshifted `Key` (or `KeyUnknown`).
- `k.Name() (string, bool)` — Canonical lowercase name (`"a"`, `"enter"`, `"["`, `"left"`, `"f12"`).
- `input.KeyNamed(name string) (input.Key, bool)` — Case-insensitive parser accepting canonical names plus common aliases (`"return"`, `"esc"`, `"del"`, `"ins"`, `"page_up"`, `"page_down"`, `"minus"`, `"equal"`, `"comma"`, `"period"`, `"slash"`, `"semicolon"`, `"quote"`, `"backslash"`, `"backquote"`, `"context_menu"`).

### Platform Modifier Normalization (`Modifiers` & `ModPrimary`)

`input.Modifiers` is a bitmask of `ModShift`, `ModCtrl`, `ModAlt`, and `ModSuper`.

To write portable shortcuts without `runtime.GOOS` switches, use **`input.ModPrimary`**:

:::tabs{group="os" label="Platform"}
::tab{label="macOS" value="macos"}
On **`darwin` and `ios`**: `const ModPrimary = ModSuper` (Command :kbd[⌘]).
::
::tab{label="Windows" value="windows"}
On **Windows**: `const ModPrimary = ModCtrl` — :kbd[Ctrl].
::
::tab{label="Linux" value="linux"}
On **Linux and other targets**: `const ModPrimary = ModCtrl` — :kbd[Ctrl].
::
:::

```go [shortcuts.go]
if ev.Key == input.KeyS && ev.Mods == input.ModPrimary {
	saveDocument()
}
if ev.Key == input.KeyZ && ev.Mods == (input.ModPrimary|input.ModShift) {
	redo()
}
```

### Pointer, Scroll & Cursor Constants (`input.go`)

- **Mouse buttons**: `ButtonPrimary` (`0`), `ButtonSecondary` (`1`), `ButtonMiddle` (`2`).
- **Pointer devices (`PointerKind`)**: `PointerMouse`, `PointerPen`, `PointerTouch`.
- **Scroll gesture phases (`ScrollPhase`)**: `ScrollPhaseNone`, `ScrollPhaseMayBegin`, `ScrollPhaseBegan`, `ScrollPhaseChanged`, `ScrollPhaseEnded`, `ScrollPhaseCancelled`.
- **Cursors (`Cursor`)**: 31 standard pointer shapes (`CursorDefault`, `CursorPointer`, `CursorText`, `CursorMove`, `CursorResizeEW`/`NS`/`NWSE`/`NESW`/`N`/`E`/`S`/`W`/`Column`/`Row`, `CursorNotAllowed`, `CursorCrosshair`, `CursorGrab`, `CursorGrabbing`, `CursorVerticalText`, `CursorCopy`, `CursorAlias`, `CursorContextMenu`, `CursorNone`, `CursorProgress`, `CursorWait`, `CursorHelp`, `CursorCell`, `CursorZoomIn`, `CursorZoomOut`, `CursorAllScroll`, `CursorNoDrop`).

### IME & Text Input Protocol (`text_input.go`, `input.go`)

Custom text editors integrate with native OS Input Method Editors (CJK, emoji pickers, dictation, dead keys) through `input.TextInputState` and `input.TextInputClient`:

- **`input.TextInputPurpose`**: `TextPurposeNormal`, `TextPurposePassword`, `TextPurposeEmail`, `TextPurposeURL`, `TextPurposeNumber`, `TextPurposeSearch`, `TextPurposeMultiline`.
- **`input.TextInputState`**: Reports active focus (`Active`), `Purpose`, `Caret` (`geom.RectF` for positioning the IME candidate window), `Text`, `Start`/`End` selection, optional `Client` (`TextInputClient`), and `NoInputMethod` (suppresses IME composition, e.g., for shortcut recorders or passwords).
- **`input.CompositionClause`**: Marks IME clause sub-ranges (`Start`, `End` rune offsets, `Selected bool`).
- **UTF-16 Conversion Helpers**: `input.UTF16Len(s)`, `input.RunesInUTF16(s, units)`, `input.UTF16ByteOffset(s, offset)` (safely rounds down inside surrogate pairs), and `input.NormalizeTextRange(r)`.

#### `input.TextInputClient` Interface :badge[Frozen 1.x]{variant="accent"}

Synchronous main-thread callbacks queried by the OS using **UTF-16 code-unit offsets** (`TextRange{Start, End}`, `TextSelection{Range, Reversed}` with `Caret() int`):

::param-field
+++
name = "TextForRange"
type = 'func(TextRange) (string, TextRange)'
+++
Returns the text covering the requested UTF-16 range along with the actual clamped range returned.
::

::param-field
+++
name = "Selection"
type = 'func() TextSelection'
+++
Returns the current selection (`Range` and `Reversed`, with `Caret() int`).
::

::param-field
+++
name = "MarkedRange"
type = 'func() (TextRange, bool)'
+++
Returns the active IME composition (marked text) range and whether composition is currently active.
::

::param-field
+++
name = "ReplaceText"
type = 'func(*TextRange, string)'
+++
Replaces the specified range with committed text (a `nil` range replaces marked text if active, otherwise the current selection).
::

::param-field
+++
name = "SetMarkedText"
type = 'func(*TextRange, string, TextRange)'
+++
Updates in-progress IME composition text and its internal selection range.
::

::param-field
+++
name = "UnmarkText"
type = 'func()'
+++
Commits and clears any active marked text range.
::

::param-field
+++
name = "BoundsForRange"
type = 'func(TextRange) (geom.RectF, TextRange, bool)'
+++
Returns window-space bounding geometry for positioning IME candidate windows and inline previews.
::

::param-field
+++
name = "IndexForPoint"
type = 'func(x, y float64) (int, bool)'
+++
Maps a window-space point to the nearest UTF-16 character offset.
::

### Accessibility Vocabulary (`access.go`)

`sys/input` defines the complete cross-platform assistive-tree vocabulary mapped to macOS NSAccessibility, Windows UI Automation, and Linux AT-SPI:

| Type | Purpose & Key Members |
| :--- | :--- |
| **`AccessRole`** | 55+ semantic roles (`RoleButton`, `RoleCheckBox`, `RoleSwitch`, `RoleSlider`, `RoleTextField`, `RoleDialog`, `RoleAlertDialog`, `RoleMenu`/`MenuBar`/`MenuItem*`, `RoleTabList`/`Tab`/`TabPanel`, `RoleTable`/`Grid`/`TreeGrid`/`Row`/`Cell`/`ColumnHeader`/`RowHeader`, `RoleTree`/`TreeItem`, `RoleHeading`, `RoleRegion`, `RoleMain`/`Banner`/`Navigation`/`Search`/`Form`/`ContentInfo`/`Complementary`, live regions `RoleStatus`/`RoleLog`/`RoleTimer`/`RoleAlert`, etc.). Helper methods: `r.Tabular()`, `r.Ranged()`, `r.Live() (live string, atomic bool)`. |
| **`AccessStates`** | Bitmask of 22 element states (`AccessFocusable`, `AccessDisabled`, `AccessChecked`, `AccessMixed`, `AccessSelected`, `AccessExpanded`, `AccessExpandable`, `AccessMultiline`, `AccessPassword`, `AccessReadOnly`, `AccessSelectable`, `AccessMultiselectable`, `AccessOffscreen`, `AccessSegment`, `AccessSearch`, `AccessInvalid`, `AccessSortAscending`/`Descending`/`Other`, `AccessVertical`/`Horizontal`, `AccessBusy`). |
| **`AccessPopup`** | `PopupNone`, `PopupMenu`, `PopupListBox`, `PopupTree`, `PopupGrid`, `PopupDialog` (with `String()` matching ARIA `aria-haspopup`). |
| **`AccessCurrent`** | `CurrentNone`, `CurrentItem`, `CurrentPage`, `CurrentStep`, `CurrentLocation`, `CurrentDate`, `CurrentTime` (with `String()` matching ARIA `aria-current`). |
| **`AccessAutoComplete`** | `AutoCompleteNone`, `AutoCompleteInline`, `AutoCompleteList`, `AutoCompleteBoth` (with `String()` matching ARIA `aria-autocomplete`). |
| **`AccessActions` & `AccessActionKind`** | Advertised action bitmask (`ActionPress`, `ActionFocus`, `ActionIncrement`, `ActionDecrement`, `ActionSetValue`, `ActionScrollIntoView`, `ActionExpand`, `ActionCollapse`, `ActionShowMenu`) and dispatched action kinds (`AccessPress` ... `AccessSelectText`, `AccessInsertText`, `AccessShowMenu`) with `AccessActionEvent{Text, From, To}`. |
| **`AccessLineBox` & `AccessTextRun`** | Rich text geometry (`Line`, `Count`, `Bounds`) and styled text run attributes (`Family`, `Link`, `Start`, `End`, `Weight`, `Heading`, `Size`, `Color`, `Background`, `Italic`, `Underline`, `Strikethrough`) exposed to screen readers. |

## See Also

- [Shell & Desktop Integration](./shell-and-desktop.md) — Cross-platform tray, notifications, secrets, and capability probing
- [Core: App & Windows](../core/app-and-windows.md) — `etch.WindowOptions.Vibrancy`, `etch.App.SetBadge`, and window lifecycle
- [Core: Input, Focus & DnD](../core/input-focus-and-dnd.md) — Using `sys/input` types in `ui.Input`, `ui.Access`, and `Handle.TextInput` (`ui.TextInputOpts`)
- [External Textures & GPU I/O](../graphics-and-shaders/external-textures-gpu-io.md) — Importing `IOSurfaceRef` and Vulkan/DMA-BUF textures into `ui.View`
- [API Reference: `native/macos`, `native/windows`, `native/linux` & `sys/input`](../../reference/gfx-sys-native-api.md) — Full exported symbol tables
