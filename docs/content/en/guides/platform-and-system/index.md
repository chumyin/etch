+++
title = "Platform, System Services & Localization"
nav_title = "Platform & System"
description = "Zero-CGO OS services (sys/*), compiled localization (i18n), cross-platform parity matrix, and native platform escape hatches (native/*)."
badge = "Zero-CGO"
collapsed = true
+++

# Platform, System Services & Localization

Etch separates portable UI rendering from operating-system integration into three clean layers :badge[CGO_ENABLED=0]{variant="accent"} :badge[sys/*]{variant="info"} :badge[i18n]{variant="tip"} :badge[native/*]{variant="default"}:

- **`sys/*`** — Cross-platform OS services (native menus, file/message dialogs, clipboard, cross-app drag-and-drop transfer, desktop shell integration, standard paths, system theme & accessibility preferences, native spell-checking, locale tracking, and input/accessibility vocabulary types).
- **`i18n`** — Compile-time zero-allocation message catalogs, lazy `i18n.Text` values, CLDR cardinal pluralization, deterministic number/date/relative-time formatting, and QA pseudo-localization (`en-XA` / `ar-XB`).
- **`native/*`** — Explicitly platform-scoped escape hatches (`native/macos`, `native/windows`, `native/linux`) that **compile cleanly on every OS** while exposing native window vibrancy/backdrops, Dock/Taskbar controls, and zero-copy Metal/Vulkan GPU interop handles.

All `sys/*` and `native/*` packages run with **`CGO_ENABLED=0`** via Etch's zero-CGO platform bindings (`c0`). Unless otherwise noted, functions are safe to call from any goroutine and automatically marshal work onto the OS main thread when required.

```mermaid
flowchart TB
    App["Application & ui.View"]
    Sys["sys/* (menu, dialog, clipboard, transfer, shell, paths, theme, spelling, locale, input)"]
    I18n["i18n (Compiled Catalogs, CLDR Plurals, Formatters, Pseudo-Locales)"]
    Native["native/* (macos, windows, linux — universal compilation)"]
    Bindings["Zero-CGO Platform Bindings (c0: AppKit/Metal · Win32/D3D12 · Wayland/Vulkan)"]

    App --> Sys
    App --> I18n
    App --> Native
    I18n --> Sys
    Sys --> Bindings
    Native --> Bindings
```

## Guides in This Section

:::cards{cols=2}
::card{title="Menus, Dialogs & Clipboard" href="/guides/platform-and-system/menus-dialogs-and-clipboard" badge="sys/menu · dialog" description="Declarative app/window/context menus, roles, accelerators, badges & icons, native file/folder/message dialogs, rich/lazy/concealed clipboard I/O, live watching, and cross-app drag-and-drop transfer."}
::
::card{title="Shell & Desktop Integration" href="/guides/platform-and-system/shell-and-desktop" badge="sys/shell · theme" description="Capability probing, system tray icons, notifications, URL schemes & deep links, single-instance locking, recent documents, login items, power/network, OS keychain secrets, global hotkeys, paths, theme, and spell-checking."}
::
::card{title="Internationalization & Localization" href="/guides/platform-and-system/i18n-and-localization" badge="i18n · RTL" description="go tool etch i18n compiled catalogs, lazy i18n.Text & i18n.T, CLDR pluralization, locale-aware number/date/relative formatting, pseudo-localization (en-XA, ar-XB), OS locale detection, and live RTL switching."}
::
::card{title="Native Platform & Input Types" href="/guides/platform-and-system/native-platform" badge="native/*" description="macOS Vibrancy/Liquid Glass, Dock & Metal/IOSurface interop; Windows 11 Mica/Acrylic/Tabbed backdrops, JumpLists & ThumbBars; Linux Vulkan/DMA-BUF interop; and sys/input keycodes, IME, and accessibility vocabulary."}
::
:::

| Guide | Packages Covered | What You'll Learn |
| :--- | :--- | :--- |
| [Menus, Dialogs & Clipboard](./menus-dialogs-and-clipboard.md) | `sys/menu`, `sys/dialog`, `sys/clipboard`, `sys/transfer` | Declarative app/window/context menus, roles, accelerators, badges & icons, native file/folder/message dialogs, rich/lazy/concealed clipboard I/O, live clipboard watching, and cross-app drag-and-drop data transfer. |
| [Shell & Desktop Integration](./shell-and-desktop.md) | `sys/shell`, `sys/paths`, `sys/theme`, `sys/spelling` | Capability probing, system tray icons, desktop notifications, URL schemes & deep links, single-instance locking, recent documents, login items, power/network monitoring, OS keychain secrets, global hotkeys, standard OS paths, theme/accessibility observation, and macOS spell-checking. |
| [Internationalization & Localization](./i18n-and-localization.md) | `i18n`, `sys/locale` | `go tool etch i18n` compiled catalogs, `i18n.Text` & `i18n.T`, CLDR pluralization, locale-aware number/date/relative-time formatting, pseudo-localization (`en-XA`, `ar-XB`), OS locale/region detection, and live locale/RTL switching via `ui` and `go tool etch ctl i18n`. |
| [Native Platform Escape Hatches & Input Types](./native-platform.md) | `native/macos`, `native/windows`, `native/linux`, `sys/input` | macOS Vibrancy/Liquid Glass, Dock & activation policy, Metal/IOSurface interop; Windows 11 Mica/Acrylic/Tabbed backdrops, JumpLists & ThumbBars; Linux Vulkan/DMA-BUF interop; and `sys/input` keycodes, platform modifiers, `TextInputClient`, and accessibility vocabulary. |

## Design Conventions Across `sys/*` and `native/*`

1. **Zero-CGO, Universal Compilation**: Every `native/*` package compiles on all desktop targets (`darwin`, `windows`, `linux`) without requiring build tags in application code. Unsupported platform APIs degrade to documented no-ops, `false` capability checks, or `0` handles.
2. **Runtime Capability Probing**: Because desktop environments vary—especially across Linux Wayland compositors (XDG portal availability, D-Bus session status, notification daemons) and macOS sandboxed vs. bundled runs—probe runtime support with `menu.AppMenuSupported()`, `menu.WindowMenuSupported()`, `clipboard.WatchSupported()`, `shell.*Supported()`, `spelling.Available()`, `windows.JumpList.Supported()`, and `linux.SupportsDMABuf()`.
3. **App Lifecycle Preconditions**: Most OS-backed calls require an initialized `etch.App` (inside or after `etch.App.WhenReady` / `etch.App.Run`). Functions safe to call before `App.Run`—such as `sys/paths.Get`, `sys/locale.SetLanguages`, `sys/menu.NewMenu`, `sys/menu.SetAppMenu`, `sys/menu.AppMenuSupported`, `sys/spelling.Available`, and `native/macos.Dock.SetMenu`—are explicitly noted in each guide.
4. **Main-Thread Marshaling**: Callbacks delivered by the OS (`MenuItem.Click`, `Tray.OnClick`, `Notification.OnClick`, `GlobalShortcut.Register`, `Power.OnSuspend`, `Network.OnChanged`, `locale.OnLocaleChanged`, `clipboard.Watch`, `DragOptions.Done`) always run on the main thread. Blocking dialogs (`sys/dialog`) and OS credential queries (`sys/shell.Secrets`) are safe from any goroutine; see each section for re-entrancy details.

::callout
+++
type = "important"
title = "Linux requires Wayland"
+++
Etch's Linux windowing backend is **Wayland-only** (`wlx` / `xdg-shell`, requiring `WAYLAND_DISPLAY`). Pure X11 sessions and `Xvfb` fail at `etch.App.Run`. For headless CI tests without a Wayland compositor, use [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) with the deterministic Software backend.
::

## Consolidated Cross-Platform OS Parity & Gotchas Matrix

Use this matrix as a quick reference for platform differences across Etch 1.0's four runtime targets:

| Capability | macOS (Metal) | Windows (Direct3D 12) | Linux (Wayland / Vulkan) | Software (CPU / `uitest`) |
| :--- | :--- | :--- | :--- | :--- |
| **Windowing & Display Server** | AppKit (`NSWindow` + `CAMetalLayer`) | Win32 + `DirectComposition` (`dcomp.dll`) | **Wayland-only** (`wlx` / `xdg-shell`, requires `WAYLAND_DISPLAY`; pure X11 / `Xvfb` fails at `App.Run`) | Headless `ui/uitest` or GPU-fallback host blit |
| **Vibrancy / Mica / Liquid Glass** | `NSVisualEffectView` (`macos.Vibrancy*`) + macOS 26+ Liquid Glass (`VibrancyGlass`, `VibrancyGlassClear`); honors `c.Env().ShowsMaterial` | Windows 11 22H2+ DWM backdrops (`windows.VibrancyMica`, `Acrylic`, `Tabbed`); honors `c.Env().ShowsMaterial` | No native OS backdrop material (`ShowsMaterial` false); draw your own surface or `BackdropBlur` | No OS material; CPU `BackdropBlur` supported |
| **Frameless Chrome & Titlebar Buttons** | `TitleBarHidden` / `TitleBarHiddenInset` keeps traffic lights on start edge; `SetWindowButtonsTheme` ignored | `TitleBarHidden` + `TitleBarHeight` + `SetWindowButtonsTheme` draws controls on end edge; `HideWindowButtons` keeps top resize edge | Client-side buttons via `theme.WindowButtons()` (may be empty on tiling WMs); `SetWindowButtonsTheme` supported | No OS chrome |
| **App & Window Menus (`sys/menu`)** | `SetAppMenu` supported (default menu bar auto-installed); `SetWindowMenu` unsupported (no-op) | Both `SetAppMenu` and `SetWindowMenu` (`AutoHideMenuBar`) supported | Both `SetAppMenu` and `SetWindowMenu` are no-ops; handle shortcuts in-window or use [`kit/overlay`](../motion-and-kit/kit-overlays-and-focus.md) | No OS menu bar |
| **Flyouts & Popups** | Native shadow & optional `NSPopover`; outside clicks **pass through** (except on `Anchor`); `OnClose` cancelable | Win11 rounded shadow & outline; outside clicks consumed; `OnClose` cancelable | Outside clicks consumed; **compositor dismisses popups directly (`OnClose` is non-cancelable)**; draw your own rounded border/shadow | Headless `ui/uitest` requires `tv.EnableFlyouts()` (else `c.OpenFlyout` returns `nil`) |
| **Window Icon (`win.SetIcon`)** | No-op (macOS windows use bundle icon; override Dock icon via `macos.Dock.SetIcon`) | Supported (titlebar + taskbar icon) | **Returns `ErrUnsupported`** (Wayland uses the app's `.desktop` icon) | N/A |
| **Native Spell-Checking (`sys/spelling`)** | Supported (`NSSpellChecker`, grammar, user dictionary, inline predictions) | Unsupported (`Available() == false`; all calls are safe no-ops) | Unsupported (`Available() == false`; all calls are safe no-ops) | Unsupported (`Available() == false`) |
| **External GPU Textures (`ExternalTextureDesc`)** | `IOSurface` (`RGBA8Premul`, `BGRA8Premul`, `NV12`, `I420`) & `MTLTexture` + `MTLSharedEvent` | `DXGIShared` (`RGBA8Premul`, `BGRA8Premul`, `NV12`) + `ID3D12Fence`; **no `I420`**, **`HasKeyedMutex` unwired in 1.0** | `VkImage` & **single-plane `DMABuf` only** (`RGBA8Premul`/`BGRA8Premul`; no multi-plane `NV12`/`I420`, successful import transfers POSIX FD ownership) + timeline `VkSemaphore` | `ExternalHandleSoftwareBuffer` (`RGBA8Premul`, `BGRA8Premul`, `NV12`, `I420`) |

## See Also

- [Getting Started](../getting-started/index.md) — Installation, Quickstart, and Etch 1.0 architecture
- [Core App & UI](../core/index.md) — `etch.App`, `etch.Window`, `Flyout`, input, focus, and UI drag-and-drop
- [External Textures & GPU I/O](../graphics-and-shaders/external-textures-gpu-io.md) — Importing `IOSurface` / `Vulkan` / `DMA-BUF` handles via `gfx/gpu.ExternalTextureDesc`
- [Automation, Control Plane & Probing (`etch ctl`)](../tooling-and-testing/ctl-automation-and-probing.md) — Live inspection and `go tool etch ctl i18n` / `go tool etch ctl env` overrides
- [API Reference: `gfx`, `sys`, `native`, `i18n`](../../reference/gfx-sys-native-api.md) — Complete exported symbol tables
