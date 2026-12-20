+++
title = "Platform, System Services & Localization"
nav_title = "Platform & System"
description = "Zero-CGO OS services (sys/*), compiled localization (i18n), cross-platform parity matrix, and native platform escape hatches (native/*)."
badge = "Zero-CGO"
collapsed = true
+++

# Platform, System Services & Localization

Etch splits OS integration into three :badge[CGO_ENABLED=0]{variant="accent"} layers—portable system services (:badge[sys/*]{variant="info"}), compiled localization (:badge[i18n]{variant="tip"}), and platform-scoped escape hatches (:badge[native/*]{variant="default"}). All three compile on every desktop target and marshal OS callbacks onto the :hl[main thread]{color="accent" variant="soft"} automatically.

::blueprint
+++
label = "Platform layer stack: app code calls portable sys/* services, compiled i18n catalogs, or OS-scoped native/* escape hatches, all backed by zero-CGO bindings to macOS, Windows, Linux Wayland, or the Software backend."
grid = [56, 19]
parts = [
  { id = "app", at = [19, 1], size = [18, 3], label = "App & ui.Root", note = "any goroutine", accent = true },
  { id = "mid", kind = "region", at = [2, 6], size = [52, 5.5], label = "zero-CGO platform layer" },
  { id = "sys", at = [4, 7.2], size = [15, 3.2], label = "sys/*", note = "menus · shell · paths · input" },
  { id = "i18n", at = [20.5, 7.2], size = [15, 3.2], label = "i18n & sys/locale", note = "catalogs · plurals · RTL" },
  { id = "native", at = [37, 7.2], size = [15, 3.2], label = "native/*", note = "no build tags needed", fill = "dots" },
  { id = "os", at = [10, 14], size = [36, 3.5], label = "Zero-CGO OS Bindings (c0)", note = "AppKit/Metal · Win32/D3D12 · Wayland/Vulkan · Software", fill = "solid" },
]
wires = [
  { from = "app.s:0.2", to = "sys.n", style = "signal" },
  { from = "app.s:0.5", to = "i18n.n", style = "signal" },
  { from = "app.s:0.8", to = "native.n", style = "dashed" },
  { from = "sys.s", to = "os.n:0.22" },
  { from = "i18n.s", to = "os.n:0.5" },
  { from = "native.s", to = "os.n:0.78", style = "dashed" },
]
dims = [
  { from = [10, 17.5], to = [46, 17.5], label = "macOS · Windows · Linux Wayland · Software", offset = 0.9 },
]
+++
::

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

## Design Conventions

| Convention | Rule |
| :--- | :--- |
| **Universal compilation** | `native/macos`, `native/windows`, and `native/linux` compile on every OS with zero build tags; unsupported APIs degrade to no-ops, `false`, `0`, or `ErrUnsupported`. |
| **Capability probing** | Probe runtime availability—especially on Linux Wayland compositors and unbundled macOS runs—via `menu.AppMenuSupported()`, `menu.WindowMenuSupported()`, `clipboard.WatchSupported()`, `shell.*Supported()`, `spelling.Available()`, `windows.JumpList.Supported()`, and `linux.SupportsDMABuf()`. |
| **Lifecycle precondition** | Most OS-backed calls require an initialized `etch.App` (`WhenReady` / `Run`). Pre-`Run` safe exceptions (`paths.Get`, `locale.SetLanguages`, `menu.NewMenu`, `menu.SetAppMenu`, `menu.AppMenuSupported`, `spelling.Available`, `macos.Dock.SetMenu`) are noted per guide. |
| **Threading** | OS-delivered callbacks (`MenuItem.Click`, `Tray.OnClick`, `Notification.OnClick`, `GlobalShortcut`, `Power.*`, `Network.OnChanged`, `locale.OnLocaleChanged`, `clipboard.Watch`, `DragOptions.Done`) run on the **main thread**. Blocking dialogs and `shell.Secrets` are safe from any goroutine. |

::callout
+++
type = "important"
title = "Linux requires Wayland"
+++
Etch's Linux windowing backend is :hl[Wayland-only]{color="amber" variant="soft"} (`wlx` / `xdg-shell`, requiring `WAYLAND_DISPLAY`). Pure X11 sessions and `Xvfb` fail at `etch.App.Run`. Use [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) with the Software backend for headless CI tests.
::

## Cross-Platform Parity & Gotchas Matrix

| Capability | macOS (Metal) | Windows (Direct3D 12) | Linux (Wayland / Vulkan) | Software (CPU / `uitest`) |
| :--- | :--- | :--- | :--- | :--- |
| **Windowing** | AppKit (`NSWindow` + `CAMetalLayer`) | Win32 + `DirectComposition` (`dcomp.dll`) | Wayland-only (`wlx` / `xdg-shell`; X11/`Xvfb` fails at `App.Run`) | Headless `ui/uitest` or GPU-fallback blit |
| **Vibrancy / Backdrop** | `NSVisualEffectView` (`macos.Vibrancy*`) + macOS 26+ Liquid Glass (`VibrancyGlass`, `VibrancyGlassClear`); honors `c.Env().ShowsMaterial` | Win11 22H2+ DWM (`windows.VibrancyMica`, `Acrylic`, `Tabbed`); honors `c.Env().ShowsMaterial` | No OS backdrop (`ShowsMaterial` false); draw surface or `BackdropFilters(ui.FilterBlur(...))` | No OS material; CPU `BackdropFilters(ui.FilterBlur(...))` supported |
| **Frameless Chrome** | `TitleBarHidden` / `TitleBarHiddenInset` keeps traffic lights on start edge; `SetWindowButtonsTheme` ignored | `TitleBarHidden` + `TitleBarHeight` + `SetWindowButtonsTheme` on end edge; `HideWindowButtons` keeps top resize edge | Client-side buttons via `theme.WindowButtons()` (may be empty on tiling WMs); `SetWindowButtonsTheme` supported | No OS chrome |
| **Menus (`sys/menu`)** | `SetAppMenu` supported (default bar auto-installed); `SetWindowMenu` is a no-op | `SetAppMenu` + `SetWindowMenu` (`AutoHideMenuBar`) supported | Both are no-ops; handle shortcuts in-window or use [`kit/overlay`](../motion-and-kit/kit-overlays-and-focus.md) | No OS menu bar |
| **Flyouts & Popups** | Native shadow & optional `NSPopover`; outside clicks **pass through** (except `Anchor`); `OnClose` cancelable | Win11 rounded shadow & outline; outside clicks consumed; `OnClose` cancelable | Outside clicks consumed; compositor dismisses directly (`OnClose` non-cancelable); draw own border/shadow | Requires `tv.EnableFlyouts()` (else `c.OpenFlyout` returns `nil`) |
| **Window Icon (`SetIcon`)** | No-op (uses bundle icon; override Dock via `macos.Dock.SetIcon`) | Supported (titlebar + taskbar) | Returns `ErrUnsupported` (uses `.desktop` icon) | N/A |
| **Spell-Check (`sys/spelling`)** | Supported (`NSSpellChecker`, grammar, dictionary, inline predictions) | `Available() == false`; safe no-ops | `Available() == false`; safe no-ops | `Available() == false` |
| **External GPU Textures** | `IOSurface` (`RGBA8Premul`, `BGRA8Premul`, `NV12`, `I420`) & `MTLTexture` + `MTLSharedEvent` | `DXGIShared` (`RGBA8Premul`, `BGRA8Premul`, `NV12`) + `ID3D12Fence`; no `I420`, `HasKeyedMutex` unwired in 1.0 | `VkImage` & single-plane `DMABuf` only (`RGBA8Premul`/`BGRA8Premul`; no `NV12`/`I420`, import transfers FD ownership) + timeline `VkSemaphore` | `ExternalHandleSoftwareBuffer` (`RGBA8Premul`, `BGRA8Premul`, `NV12`, `I420`) |

## See Also

- [Core App & UI](../core/index.md) — `etch.App`, `etch.Window`, `Flyout`, input, focus, and drag-and-drop
- [External Textures & GPU I/O](../graphics-and-shaders/external-textures-gpu-io.md) — `gfx/gpu.ExternalTextureDesc` interop
- [`etch ctl` Automation & Probing](../tooling-and-testing/ctl-automation-and-probing.md) — Live `ctl i18n` and `ctl env` overrides
- [API Reference: `gfx`, `sys`, `native`, `i18n`](../../reference/gfx-sys-native-api.md) — Complete exported symbol tables
