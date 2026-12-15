+++
title = "Menus, Dialogs & Clipboard"
nav_title = "Menus, Dialogs & Clipboard"
description = "Native OS menus (sys/menu), file and alert dialogs (sys/dialog), rich and watched clipboard I/O (sys/clipboard), and cross-app drag-and-drop (sys/transfer)."
+++

# Menus, Dialogs & Clipboard

This guide covers Etch's four core user-interaction system packages :badge[sys/menu]{variant="info"} :badge[sys/dialog]{variant="info"} :badge[sys/clipboard]{variant="info"} :badge[sys/transfer]{variant="info"}:

- **`github.com/ekesti/etch/sys/menu`** — Native application menu bars, per-window menu bars, and popup/context menus.
- **`github.com/ekesti/etch/sys/dialog`** — Native file open, file save, directory picker, and alert/confirmation dialogs.
- **`github.com/ekesti/etch/sys/clipboard`** — System clipboard reading, writing, lazy data providers, confidential writes, flushing, and live change watching.
- **`github.com/ekesti/etch/sys/transfer`** — The immutable, format-negotiated data model shared by the clipboard and cross-app native drag-and-drop.

### Imports Used on This Page

```go [imports.go]
import (
	"image"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/sys/clipboard"
	"github.com/ekesti/etch/sys/dialog"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/transfer"
	"github.com/ekesti/etch/ui"
)
```

---

## 1. Native Menus (`sys/menu`)

`sys/menu` builds native OS menus from declarative `*menu.MenuItem` templates. Menus are thread-safe (internally synchronized) and can be used in five places:

1. **Application menu bar**: `menu.SetAppMenu(m)` (screen-top bar on macOS; application default on Windows).
2. **Per-window menu bar**: `menu.SetWindowMenu(win, m)` (Windows).
3. **Context / popup menus**: `m.Popup(win)`, `m.PopupAt(win, x, y)`, or inside a `ui` build callback via `c.PopupMenu(m, x, y)`.
4. **System tray menus**: `shell.TrayOptions{Menu: m}` / `tray.SetMenu(m)`.
5. **macOS Dock menu**: `macos.Dock.SetMenu(m)`.

### Platform Support Matrix

| Feature | macOS | Windows | Linux |
| :--- | :--- | :--- | :--- |
| `AppMenuSupported()` (`SetAppMenu`) | Yes (default menu bar installed if none set) | Yes | No (`SetAppMenu` is a no-op; handle shortcuts in-window) |
| `WindowMenuSupported()` (`SetWindowMenu`) | No (uses single app menu bar) | Yes (`AutoHideMenuBar` supported on [`etch.Window`](../core/app-and-windows.md)) | No (no-op) |
| Context / Popup menus (`Popup`, `PopupAt`, `c.PopupMenu`) | Yes | Yes | Yes |
| Item icons (`NewMenuIcon`) | Every menu (supports monochrome `template` tinting) | Submenus & popups (drawn in check column on Windows 10) | Submenus, popups, and tray menus (where panel supports it; template ignored) |
| `Subtitle` | Second smaller line (macOS 14+); `"Label — Subtitle"` on earlier | Shown as `"Label — Subtitle"` | Shown as `"Label — Subtitle"` |
| `Badge`, `BadgeAlign`, `BadgeShape`, `BadgeColor`, `BadgeTextColor` | Dedicated right-aligned monospaced-digit column; `KeepOpen` supports rounded/pill shapes | Appended after label/subtitle; shape/colors ignored | Appended after label/subtitle; shape/colors ignored |
| `KeepOpen` | Yes (menu stays open after click; custom-drawn) | Ignored | Ignored |
| `Palette` + `Swatch` | Inline color-swatch row in place of submenu | Rendered as normal submenu with swatch icons | Rendered as normal submenu with swatch icons |

::callout
+++
type = "tip"
title = "Runtime capability probing & macOS default menu bar"
+++
Always check `menu.AppMenuSupported()` and `menu.WindowMenuSupported()` when building cross-platform apps. Both are safe to call before `etch.App.Run` and from any goroutine. On macOS, if your app does not call `menu.SetAppMenu`, Etch automatically installs a default menu bar (`RoleAppMenu`, `RoleFileMenu`, `RoleEditMenu`, `RoleViewMenu`, `RoleWindowMenu`) so standard shortcuts like Copy, Paste, and Quit work out of the box.
::

### Building Menus & Standard Roles

Use `menu.NewMenu([]*menu.MenuItem{...})` and `menu.Separator()` to build a menu tree. If `MenuItem.Type` is left empty, Etch infers `MenuItemSubmenu` when `Submenu` is non-nil and `MenuItemNormal` otherwise.

```go [app_menu.go]
package main

import (
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/sys/menu"
)

func buildAppMenu(onNew func(*etch.Window), onToggleSidebar func(bool)) *menu.Menu {
	return menu.NewMenu([]*menu.MenuItem{
		{Role: menu.RoleAppMenu}, // Automatically hidden on Windows & Linux
		{
			Label: "File",
			Submenu: []*menu.MenuItem{
				{
					ID:          "file.new",
					Label:       "New Document",
					Accelerator: "CmdOrCtrl+N",
					Click: func(it *menu.MenuItem, win *etch.Window) {
						onNew(win)
					},
				},
				{Role: menu.RoleOpenRecent}, // Syncs with sys/shell.RecentDocuments()
				menu.Separator(),
				{Role: menu.RoleClose},
				{Role: menu.RoleQuit},
			},
		},
		{Role: menu.RoleEditMenu},
		{
			Label: "View",
			Submenu: []*menu.MenuItem{
				{
					ID:          "view.sidebar",
					Label:       "Show Sidebar",
					Type:        menu.MenuItemCheckbox,
					Checked:     true,
					Accelerator: "CmdOrCtrl+\\",
					Click: func(it *menu.MenuItem, _ *etch.Window) {
						// Checked is already toggled before Click runs.
						onToggleSidebar(it.IsChecked())
					},
				},
				menu.Separator(),
				{ID: "density.compact", Label: "Compact", Type: menu.MenuItemRadio},
				{ID: "density.comfortable", Label: "Comfortable", Type: menu.MenuItemRadio, Checked: true},
				menu.Separator(),
				{Role: menu.RoleToggleFullScreen},
			},
		},
		{Role: menu.RoleWindowMenu},
	})
}
```

#### Item Types (`MenuItemType`)

| Constant | Behavior |
| :--- | :--- |
| `MenuItemNormal` | Standard clickable action item (default when `Submenu == nil`). |
| `MenuItemSeparator` | Visual divider (`menu.Separator()`). |
| `MenuItemSubmenu` | Expands `Submenu` (default when `Submenu != nil`). |
| `MenuItemCheckbox` | Toggles `Checked` automatically before `Click` is invoked. |
| `MenuItemRadio` | Checks the clicked item and unchecks all adjacent `MenuItemRadio` siblings (delimited by non-radio items or separators) before `Click` is invoked. |

#### Standard Menu Roles (`MenuRole`)

Assigning a `Role` supplies a localized default `Label` (which automatically updates when [`sys/locale`](./i18n-and-localization.md) changes, unless you supplied a custom `Label`), a platform-appropriate `Accelerator`, built-in execution behavior, and—for container roles—a default `Submenu`. Roles marked **macOS only** are automatically set to `Hidden: true` on Windows and Linux.

| Role Constant | Default Accelerator | Scope / Behavior |
| :--- | :--- | :--- |
| `RoleUndo` | `CmdOrCtrl+Z` | Sends `"undo"` content command to active window |
| `RoleRedo` | `Ctrl+Y` (Win) / `Shift+CmdOrCtrl+Z` | Sends `"redo"` content command |
| `RoleCut`, `RoleCopy`, `RolePaste` | `CmdOrCtrl+X/C/V` | Sends `"cut"`, `"copy"`, `"paste"` |
| `RolePasteAndMatchStyle` | `Shift+Alt+CmdOrCtrl+V` | **macOS only**; sends `"pasteAndMatchStyle"` |
| `RoleDelete` | *(none)* | Sends `"delete"` |
| `RoleSelectAll` | `CmdOrCtrl+A` | Sends `"selectAll"` |
| `RoleToggleFullScreen` | `Ctrl+Cmd+F` (macOS) / `F11` | Toggles window fullscreen |
| `RoleMinimize` | `CmdOrCtrl+M` | Minimizes target window |
| `RoleZoom` | *(none)* | Toggles window maximize/unmaximize |
| `RoleClose` | `CmdOrCtrl+W` | Closes target window |
| `RoleOpenRecent` | *(none)* | Dynamic submenu populated from `sys/shell.RecentDocuments()` + "Clear Menu" |
| `RoleQuit` | `Cmd+Q` (macOS) / `Ctrl+Q` (Linux) / *(none on Win)* | Calls `etch.App.Quit()` |
| `RoleAbout`, `RoleHide` (`Cmd+H`), `RoleHideOthers` (`Alt+Cmd+H`), `RoleUnhide`, `RoleFront`, `RoleServices`, `RoleStartSpeaking`, `RoleStopSpeaking`, `RoleWindow`, `RoleHelp` | Per-role | **macOS only** standard AppKit roles & submenus |
| `RoleAppMenu` | *(none)* | **macOS only** full application submenu (`About`, `Services`, `Hide*`, `Quit`) |
| `RoleFileMenu` | *(none)* | Default File menu (`Close` on macOS, `Quit` elsewhere) |
| `RoleEditMenu` | *(none)* | Default Edit menu (`Undo`, `Redo`, `Cut`, `Copy`, `Paste`, `Delete`, `Select All`, + macOS `Paste and Match Style` & `Speech`) |
| `RoleViewMenu` | *(none)* | Default View menu (`Toggle Full Screen`) |
| `RoleWindowMenu` | *(none)* | Default Window menu (`Minimize`, `Zoom`, `Front` on macOS; `Minimize`, `Close` elsewhere) |

::callout
+++
type = "note"
title = "Main-thread Click callbacks & target window"
+++
`Click` callbacks run on the **main thread**. On Windows and Linux, the `win *etch.Window` argument is the window whose menu bar or context menu was triggered; for application-level or tray menus, `win` is the currently focused window (which may be `nil`).
::

### Accelerator Syntax

Accelerators use Electron-style `+`-separated strings (parsed by Etch's internal accelerator parser, shared with `sys/shell.GlobalShortcut`):

- **Modifiers**: `CmdOrCtrl` / `CommandOrControl` (resolves to `Super`/Command :kbd[⌘] on macOS/iOS, `Ctrl` :kbd[Ctrl] on Windows/Linux), `Cmd` / `Command` / `Super`, `Ctrl` / `Control`, `Alt` / `Option`, `Shift`.
- **Keys**: Single characters (`A`–`Z`, `0`–`9`, `,`, `.`, `=`, `+`/`Plus`, etc.) or named keys: `F1`–`F24`, `Enter`/`Return`, `Tab`, `Space`, `Backspace`, `Delete`/`Del`, `Insert`/`Ins`, `Escape`/`Esc`, `Up`, `Down`, `Left`, `Right`, `Home`, `End`, `PageUp`, `PageDown`, `Num0`–`Num9`, `NumDec`, `NumAdd`, `NumSub`, `NumMult`, `NumDiv`, `CapsLock`, `NumLock`, `ScrollLock`, `PrintScreen`, `VolumeUp`, `VolumeDown`, `VolumeMute`, `MediaNextTrack`, `MediaPreviousTrack`, `MediaStop`, `MediaPlayPause`.

### Icons, Badges, Subtitles & Swatch Palettes

Use `menu.NewMenuIcon(pngBytes, template)` to create reusable menu icons:

```go [menu_icon.go]
icon, err := menu.NewMenuIcon(folderPNG, true) // template=true tints to menu text color on macOS
if err == nil {
	item.SetIcon(icon)
}
```

- Provide PNG data at least **32×32 px** (fitted into a 16×16 pt box preserving aspect ratio for HiDPI screens).
- `NewMenuIcon` deduplicates icons internally by FNV-1a content hash + `template` flag using weak references, so re-creating menus or sharing icons across many items decodes each PNG only once and frees it automatically when no longer referenced.
- Badges support `BadgeAlign` (`BadgeAlignLeft`, `BadgeAlignCenter`, `BadgeAlignRight`), `BadgeShape` (`BadgeShapeSquare`, `BadgeShapeRounded`, `BadgeShapePill`), `BadgeColor`, and `BadgeTextColor` (CSS color strings).
- Setting `Palette: true` on a parent item renders its `Submenu` items' `Swatch` CSS colors as an inline color-swatch strip on macOS (falling back to normal submenu items with generated swatch icons elsewhere).

### Live Updates, Structural Mutations & Snapshotting

After a `MenuItem` is added to a `Menu`, **always mutate it via its setter methods** rather than writing struct fields directly:

- `SetEnabled(bool)` / `IsEnabled() bool`
- `SetVisible(bool)` / `IsVisible() bool`
- `SetChecked(bool)` / `IsChecked() bool` (automatically unchecks radio siblings and pushes updates for every affected sibling)
- `SetLabel(string)` / `GetLabel() string`
- `SetSubtitle(string)` / `GetSubtitle() string`
- `SetBadge(string)` / `GetBadge() string`, `SetBadgeAlign`, `SetBadgeShape`, `SetBadgeColor`, `SetBadgeTextColor`
- `SetAccelerator(string)`
- `SetIcon(*MenuIcon)`

**How Etch updates native menus efficiently:**

- **Property updates** (`SetEnabled`, `SetChecked`, `SetLabel`, etc.) acquire the internal menu lock, snapshot only the modified item (or radio group), and dispatch a targeted `UpdateMenuItem` call to the OS backend—avoiding a full menu bar rebuild.
- **Structural mutations** (`m.Append(...)`, `m.Insert(pos, item)`, `m.Remove(ids...)`) re-snapshot and re-install active app/window menus automatically. Look up any item anywhere in a menu tree with `m.ItemByID(id)` or inspect shallow copies via `m.Items()`.
- **Popup menus** take an immutable snapshot with fresh per-popup item IDs mapped back to your `*MenuItem`s, so concurrent or back-to-back popups never collide.

### Attaching Menus to `etch.Window` and Presenting Context Menus

```go [attach_menus.go]
import (
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/ui"
)

func attachMenus(win *etch.Window, appMenu, docMenu, ctxMenu *menu.Menu) {
	// Application-wide menu bar (macOS + Windows)
	menu.SetAppMenu(appMenu)
	_ = menu.AppMenu()

	// Per-window menu bar (Windows; automatically cleaned up on win.OnClosed)
	if menu.WindowMenuSupported() {
		menu.SetWindowMenu(win, docMenu)
		win.SetAutoHideMenuBar(true) // Reveal on Alt (Windows)
	}

	// Programmatic popup relative to a window:
	ctxMenu.Popup(win)            // At current pointer position; blocks until closed
	ctxMenu.PopupAt(win, 120, 80) // At (120, 80) DIPs from window's top-left page area
}

// Inside a ui.View builder (recommended for UI context menus):
func ContextArea(c *ui.Ctx, ctxMenu *menu.Menu) ui.Handle {
	return ui.Box(c).Input(ui.Input{
		OnPointerDown: func(ev *ui.InputEvent) {
			if ev.Button == input.ButtonSecondary {
				c.PopupMenu(ctxMenu, float64(ev.WindowX), float64(ev.WindowY))
			}
		},
	})
}
```

### Choosing Native `sys/menu` vs. Headless `kit/overlay.Menu` / `ContextMenu`

| Dimension | Native `sys/menu` | Headless `kit/overlay.Menu` / `ContextMenu` (`Flyout: true`) |
| :--- | :--- | :--- |
| **OS Menu Bars & Tray / Dock** | **Yes** (`SetAppMenu`, `SetWindowMenu`, `shell.Tray`, `macos.Dock`) | No (renders inside your window or an OS flyout) |
| **Look & Custom Content** | Native OS look, standard roles (`RoleEditMenu`, `RoleOpenRecent`), macOS badges & swatches | 100% custom Etch styling, search inputs, rich previews, arbitrary `ui` widgets |
| **Window-Edge Escape** | Native OS popup surface | Set `Flyout: true` to render in an OS-backed [`ui.Flyout`](../core/flyouts-and-portals.md) that escapes window bounds |
| **Linux Parity** | Popup/tray menus work; `SetAppMenu`/`SetWindowMenu` are no-ops | Identical behavior & styling across macOS, Windows, and Linux Wayland |
| **Headless `ui/uitest`** | Not rendered in `ui.View` scene | Fully testable via `ui/uitest` (enable `tv.EnableFlyouts()` when `Flyout: true`) |

---

## 2. Native Dialogs (`sys/dialog`)

`sys/dialog` presents OS-native file open, directory picker, file save, and alert/confirmation dialogs.

### Threading & Re-Entrancy Semantics

::callout
+++
type = "important"
title = "Blocking & re-entrancy behavior"
+++
Every function in `sys/dialog` **blocks until the user dismisses the dialog** and is **safe to call from any goroutine**:

- If called from the **main thread**, Etch pumps native OS events while awaiting the dialog result (so windows keep painting and remain responsive, but other UI events may run re-entrantly).
- If re-entrant event delivery is undesirable in your handler, invoke `dialog.*` inside a **background goroutine** (or a [`ui.Task`](../core/views-scopes-and-state.md)) and publish the result back via thread-safe `(*ui.State[T]).Set` / `Update`, `v.Post(...)`, or `etch.RunOnMain(...)`.
- If the application loop stops while a dialog is open, dialog calls return `etch.ErrLoopStopped`.
::

### File Open & Directory Picker (`dialog.Open`)

```go [open_dialog.go]
paths, err := dialog.Open(dialog.OpenOptions{
	Parent:            win, // Sheet on macOS; modal owner on Windows/Linux
	Title:             "Open Project Files",
	DefaultPath:       lastDir,
	ButtonLabel:       "Import",
	Message:           "Choose Markdown or image files to import.", // macOS header
	Multiple:          true,
	ShowHiddenFiles:   false,
	CreateDirectories: true, // macOS "New Folder" button
	Filters: []dialog.FileFilter{
		{Name: "Documents", Extensions: []string{"md", "txt"}},
		{Name: "Images", MIMETypes: []string{"image/*"}},
	},
})
if err != nil {
	return err
}
if len(paths) == 0 {
	return nil // User canceled (paths is nil, err is nil)
}
```

To pick a folder instead of files, set `Directory: true` in `OpenOptions`. On Windows, selecting a Windows Library (e.g., *Documents*) resolves to its backing save folder. On macOS, set `TreatPackagesAsDirectories: true` if users need to navigate inside `.app` or document package bundles.

**`FileFilter` details:**

- `Extensions` accepts extensions with or without a leading dot (`"png"` or `".png"`), or `"*"` for all files.
- `MIMETypes` accepts exact types (`"image/png"`) or wildcards (`"image/*"`, `"audio/*"`, `"video/*"`, `"text/*"`, `"font/*"`), mapped natively to `UTType` on macOS 11+, GTK MIME patterns on Linux, and Windows registry/PerceivedType extensions.

### File Save & Save Copy (`dialog.Save`, `dialog.SaveCopy`)

```go [save_dialog.go]
dst, err := dialog.Save(dialog.SaveOptions{
	Parent:         win,
	Title:          "Export Report",
	DefaultPath:    "report.pdf",
	ButtonLabel:    "Export",
	NameFieldLabel: "Export As:", // macOS label before filename field
	Filters: []dialog.FileFilter{
		{Name: "PDF Document", Extensions: []string{"pdf"}},
	},
})
if err != nil || dst == "" {
	return err // Empty string means canceled
}
```

For copying an existing file (such as an export artifact or attachment) to a user-chosen path, `dialog.SaveCopy(srcPath, suggestedName, dialog.SaveCopyOptions{Parent: win, Title: "Save Copy"})` opens a save dialog, copies the file preserving permissions, handles same-file no-ops safely, and returns the destination path (or `""` on cancel).

### Alert, Confirm & Error Dialogs (`dialog.Message`, `dialog.Error`)

```go [message_dialog.go]
res, err := dialog.Message(dialog.MessageOptions{
	Parent:             win,
	Type:               dialog.MessageWarning, // None, Info, Warning, Error, Question
	Title:              "Unsaved Changes",
	Message:            "Discard changes to notes.md?",
	Detail:             "Your edits since 10:15 AM will be permanently lost.",
	Buttons:            []string{"Discard", "Cancel", "Save"},
	DefaultButton:      2,          // Activated by Enter ("Save")
	CancelButton:       1,          // Activated by Escape / Cmd+. ("Cancel")
	DestructiveButtons: []int{0},   // Styled destructively on macOS 11+ & Linux
	CheckboxLabel:      "Apply to all open documents",
	CheckboxChecked:    false,
})
if err == nil && res.Button == 0 {
	discardChanges(res.CheckboxChecked)
}

// Convenience wrapper for a single-button modal error alert:
dialog.Error("Could Not Save File", err.Error(), dialog.ErrorOptions{Parent: win})
```

::callout
+++
type = "note"
title = "Important MessageOptions nuances"
+++
- If `Buttons` is empty, Etch supplies a single localized `"OK"` button.
- If `CancelButton == 0` and `HasCancelButton == false`, Etch automatically selects the first button labeled `"Cancel"`, `"No"`, or the localized cancel string (falling back to button `0`). Set `HasCancelButton: true` to explicitly bind button `0` as Cancel, or set `CancelButton: -1` for no cancel button (dismissing via window close then returns `Button: -1` on Windows/Linux; :kbd[Esc] does nothing on macOS).
- `DefaultButton: -1` disables :kbd[Enter] activation on macOS (Windows maps `-1` to button `0`; GTK routes :kbd[Enter] to the focused control).
- On macOS 11+, `DestructiveButtons` may prevent :kbd[Enter] from activating a destructive default button.
::

---

## 3. System Clipboard (`sys/clipboard`)

`sys/clipboard` provides both high-level convenience helpers and full multi-format, lazy-provider clipboard access built on `sys/transfer`.

### Quick Convenience API

| Function | Description |
| :--- | :--- |
| `clipboard.ReadText() string` | Reads plain text. On Windows, converts `CRLF` to `LF` (use `Read(transfer.Text)` to preserve raw bytes). |
| `clipboard.WriteText(text string) error` | Writes `text/plain`. |
| `clipboard.ReadHTML() string` | Reads `text/html`. |
| `clipboard.WriteHTML(markup string) error` | Writes `text/html` only. Use `clipboard.Write(...)` to provide both HTML and plain-text fallbacks together. |
| `clipboard.ReadImage() []byte` | Reads clipboard image encoded as PNG, or `nil`. |
| `clipboard.WriteImage(pngBytes []byte) error` | Validates PNG header and writes `image/png`. |
| `clipboard.ReadFiles() ([]string, error)` | Returns local file paths from `FileList`/`URIList` (ignores remote URLs; never touches disk). |
| `clipboard.WriteFiles(paths ...string) error` | Copies absolute file paths as native file URLs/lists. |
| `clipboard.Formats() []transfer.Format` | Lists currently advertised formats **without** invoking lazy providers in other apps. |
| `clipboard.ReadFormat(format) ([]byte, error)` | Reads a single format, returning `transfer.ErrFormat` if absent. |
| `clipboard.Clear()` | Empties the system clipboard. |

### Rich, Multi-Format, Lazy & Concealed Writes (`clipboard.Write`, `clipboard.Read`)

Use `clipboard.Write(data, opts...)` when offering multiple representations (for example, custom JSON + HTML + plain text), lazy generation for large exports, or confidential data like passwords:

::code-group

```go [rich_write.go]
var customNoteFormat = transfer.Format("application/vnd.myapp.note+json")

data := transfer.New(transfer.NewItem(
	transfer.Bytes(customNoteFormat, serializedJSON),
	transfer.Lazy(transfer.HTML, func() ([]byte, error) {
		return renderNoteToHTML(note), nil
	}),
	transfer.Bytes(transfer.Text, []byte(note.PlainText)),
))

err := clipboard.Write(data, clipboard.Options{
	OnRelease: func() {
		// Runs once on the main thread when replaced, cleared, flushed, or on app quit.
		// Safe to release scratch buffers or even write a new clipboard here.
	},
})
```

```go [concealed.go]
err := clipboard.Write(transfer.TextData(secretToken), clipboard.Options{
	Concealed: true,
})
```

```go [negotiate_read.go]
// Negotiate on read without triggering unnecessary lazy providers:
offered := clipboard.Formats()
if fmt, ok := transfer.PreferredFormat(offered, customNoteFormat, transfer.HTML, transfer.Text); ok {
	raw, err := clipboard.ReadFormat(fmt)
	if err == nil {
		handlePaste(fmt, raw)
	}
}
```

::

Setting `Options.Concealed = true` attaches the platform's confidential marker so clipboard managers and cloud sync exclude it:

:::tabs{group="os" label="Platform"}
::tab{label="macOS" value="macos"}
Adds `org.nspasteboard.ConcealedType` and writes for the current host only (excludes Universal Clipboard).
::
::tab{label="Windows" value="windows"}
Adds `ExcludeClipboardContentFromMonitorProcessing` (excludes Windows Clipboard History and cross-device sync).
::
::tab{label="Linux" value="linux"}
Offers KDE's `x-kde-passwordManagerHint`.
::
:::

### Flushing, Persistence & Errors

`clipboard.Flush() error` materializes all lazy providers for Etch's current clipboard ownership and hands the bytes to the OS so data survives after your app exits. `etch.App.Quit()` calls `Flush` automatically on a best-effort basis; closing a window does not release clipboard ownership.

::param-field
+++
name = "clipboard.ErrReentrant"
type = 'error'
+++
Returned if a `transfer.Lazy` provider attempts to read or write the clipboard while the OS is requesting its bytes.
::

::param-field
+++
name = "clipboard.ErrChanged"
type = 'error'
+++
Ownership changed mid-read; Etch fails rather than mixing bytes from two different owners.
::

::param-field
+++
name = "clipboard.ErrPersistence"
type = 'error'
+++
On Linux without a running clipboard manager, `Flush` still materializes providers but returns `ErrPersistence` because Wayland cannot persist clipboard data after process exit.
::

### Live Clipboard Watching (`sys/clipboard/clipboard_watch.go`)

```go [clipboard_watch.go]
if clipboard.WatchSupported() {
	off := clipboard.Watch(func() {
		// Runs on the main thread after the system clipboard changes.
		// Coalesced while clipboard operations are in flight.
		formats := clipboard.Formats()
		updatePasteButtonState(formats)
	})
	defer off()
}
```

`clipboard.Watch` starts OS observation lazily when the first listener is added and stops it automatically when the last listener is removed (or on app quit).

---

## 4. Transfer Data & Cross-App Drag-and-Drop (`sys/transfer`)

`sys/transfer` defines the immutable payload and negotiation types shared by `sys/clipboard`, `etch.Window`, and `ui` drag-and-drop. Payloads carry explicit byte representations—never raw Go object pointers—across OS boundaries.

### Standard Formats & Builders

| Constant | MIME String | Notes |
| :--- | :--- | :--- |
| `transfer.Text` | `"text/plain"` | Plain UTF-8 text |
| `transfer.HTML` | `"text/html"` | HTML markup |
| `transfer.Markdown` | `"text/markdown"` | RFC 7763 Markdown (`net.daringfireball.markdown` on macOS) |
| `transfer.PNG` | `"image/png"` | PNG image bytes |
| `transfer.URIList` | `"text/uri-list"` | CRLF-separated URIs |
| `transfer.FileList` | `"application/x-etch-file-list"` | Local file URI list; exposed natively as OS file lists + `text/uri-list` |

**Core types & helpers:**

- `transfer.Bytes(format, b)` / `transfer.Lazy(format, provider)` — Create a `Representation`. Lazy providers run **at most once per snapshot** on the main thread, must return promptly without blocking on main-thread operations, and have panics caught and converted to `transfer.ErrProviderPanic`.
- `transfer.NewItem(reps...)` — Combines alternative representations of a single item (panics on duplicate formats or zero representations).
- `transfer.New(items...)` — Builds an immutable `transfer.Data`. Helpers: `transfer.TextData(s)`, `transfer.URLData(rawURL)`, `transfer.FileData(absPaths...)`.
- Inspection & extraction: `d.Items()`, `d.Formats()`, `d.Preferred(formats...)`, `transfer.PreferredFormat(offered, preferred...)`, `d.Read(format)`, `d.URLs()`, `d.Files()` (filters to local `file://` URLs only—remote authorities are ignored), `d.Snapshot()`, and `d.Materialize(formats)`.

### Drag Operations & Negotiation

- `transfer.Operation` bitmask: `transfer.None` (`0`), `transfer.Copy` (`1`), `transfer.Move` (`2`).
- `op.Allowed()` normalizes `None` to `Copy` and strips unsupported bits.
- `transfer.Negotiate(source, destination, suggested)` chooses a single effect: the user's modifier-key `suggested` effect wins if allowed by both sides, otherwise `Copy` precedes `Move`, else `None`.

### Cross-App Drag Sources & Drop Targets

You can start a native OS drag either directly from an `etch.Window` or declaratively inside `ui` (which automatically handles movement thresholds and optional process-local Go values):

::code-group

```go [window_drag.go]
// Starting a native drag from etch.Window:
data, err := transfer.FileData("/Users/alex/notes/spec.md")
if err != nil {
	return err
}
err = win.StartDataDrag(data, transfer.DragOptions{
	Operations: transfer.Copy | transfer.Move,
	Preview:    thumbnailRGBA,        // 1..4096 px; displayed at 1 px per DIP
	Hotspot:    image.Pt(16, 16),     // In preview image pixels
	Done: func(res transfer.Result) {
		// Guaranteed to run on the main thread exactly once.
		if res.Err != nil || res.Canceled {
			return
		}
		if res.Operation == transfer.Move {
			// Etch never deletes source files; remove only on confirmed Move.
			removeItemFromList()
		}
	},
})
// Cancel programmatically from any goroutine if needed:
// win.CancelDataDrag() // Sets Result.Canceled=true, Result.Escaped=true
```

```go [ui_dnd.go]
// Declarative ui Drag Source (in-app + cross-app via Native: true):
ui.Box(c).DragSource(ui.DragSource{
	OnDragStart: func(ev *ui.InputEvent) (ui.DragPayload, bool) {
		return ui.DragPayload{
			Data:       transfer.TextData(note.Markdown),
			Local:      note.ID, // Resolved only inside this process via random session token
			Operations: transfer.Copy | transfer.Move,
			Native:     true,
		}, true
	},
	OnDragEnd: func(res transfer.Result) { /* ... */ },
})

// Drop target accepts external files or text using transfer.Format:
ui.Box(c).DropTarget(ui.DropTarget{
	AcceptFormats: []transfer.Format{transfer.FileList, transfer.Text},
	OnDragOver: func(ev *ui.DragEvent) transfer.Operation {
		return transfer.Negotiate(ev.Allowed, transfer.Copy, ev.Effect)
	},
	OnDrop: func(ev *ui.DragEvent) bool {
		if files, err := ev.Data.Files(); err == nil && len(files) > 0 {
			importFiles(files)
			return true
		}
		return false
	},
})
```

::

For simple whole-window OS file drops (e.g., dragging files from Finder or Explorer onto the window), you can also subscribe to `win.OnFileDrop(func(e *etch.FileDropEvent) { ... })`.

## See Also

- [Shell & Desktop Integration](./shell-and-desktop.md) — Tray menus (`shell.Tray`), recent documents (`RoleOpenRecent`), and file opening
- [Internationalization & Localization](./i18n-and-localization.md) — How menu role labels and dialog buttons localize automatically
- [Core: Input, Focus & DnD](../core/input-focus-and-dnd.md) — Full `ui.DragSource` / `ui.DropTarget` lifecycle and hit-testing
- [Core: Flyouts & Portals](../core/flyouts-and-portals.md) — Custom OS-backed popovers when a native menu isn't flexible enough
- [API Reference: `sys/menu`, `sys/dialog`, `sys/clipboard` & `sys/transfer`](../../reference/gfx-sys-native-api.md) — Complete symbol tables
- [Notes App Tutorial](../getting-started/tutorial-notes-app.md) — Wiring native menus and save/open dialogs in a full app
