+++
title = "Native Platform API Reference (native/*)"
nav_title = "Native (native/*)"
description = "Symbol reference for OS-scoped escape hatches in ekesti.dev/etch/native/{macos,windows,linux}. All packages compile on every OS with zero build tags."
badge = "native/*"
+++

# Native Platform API Reference (`native/*`)

OS-scoped escape hatches for macOS, Windows, and Linux. Every package compiles on all desktop targets with zero build tags; unsupported APIs return safe no-ops or `ErrUnsupported`.

| Package | Key Symbols |
| :--- | :--- |
| [`native/macos`](#nativemacos) | `Dock`, `ActivationPolicy`, `Vibrancy*`, `MetalDevice`, `CreateIOSurface*` |
| [`native/windows`](#nativewindows) | `VibrancyMica`, `VibrancyAcrylic`, `VibrancyTabbed`, `JumpList`, `SetThumbBar` |
| [`native/linux`](#nativelinux) | `VulkanHandles`, `SupportsDMABuf`, `WithVulkanQueue` |

---

## `native/macos`

`ekesti.dev/etch/native/macos` · macOS · Stubs Elsewhere · [Native Platform](../guides/platform-and-system/native-platform.md)

AppKit Dock/activation policy controls, macOS `Vibrancy` constants, and Metal/`IOSurfaceRef` interop (compiles as safe stubs on other OSes).

::callout
+++
type = "warning"
title = "Mac App Store restriction"
+++
**`SetWindowActiveAppearance` uses private AppKit SPI (`_setForceMainAppearance:`)** and is **not permitted** in Mac App Store submissions.
::

```go [native_macos.go]
var Dock = &DockController{} // Hide, Show, SetIcon(png) error, SetMenu(*menu.Menu), Menu() *menu.Menu, Bounce(critical) int, CancelBounce(id)
type ActivationPolicy string // Regular ("regular"), Accessory ("accessory"), Prohibited ("prohibited")
func CurrentActivationPolicy() ActivationPolicy; func SetActivationPolicy(ActivationPolicy)
func SetWindowActiveAppearance(w *etch.Window, active bool) // private AppKit SPI — non-App-Store
func MetalDevice() uintptr; func MetalCommandQueue() uintptr
func CreateIOSurfaceRGBA(w, h int) uintptr; func CreateIOSurfaceBGRA(w, h int) uintptr
func IOSurfaceInUse(surface uintptr) bool; func ReleaseIOSurface(surface uintptr)
type Vibrancy = etch.Vibrancy // VibrancyNone, Window, Content, Sidebar, Header, Titlebar, UnderWindow, UnderPage,
                              // Menu, Popover, HUD, Sheet, Tooltip, Selection, FullScreenUI, Glass, GlassClear
```

---

## `native/windows`

`ekesti.dev/etch/native/windows` · Windows · Stubs Elsewhere · [Native Platform](../guides/platform-and-system/native-platform.md)

Windows taskbar `JumpList`, thumbnail toolbar buttons (`SetThumbBar`), and DWM Mica/Acrylic/Tabbed vibrancy constants (safe stubs elsewhere).

```go [native_windows.go]
var JumpList = &JumpListController{} // Supported() bool, SetTasks([]JumpListTask) error, Tasks() []JumpListTask
type JumpListTask struct { Title, Description, Path string; Args []string; WorkingDir, IconPath string; IconIndex int }
type ThumbButton struct { Icon []byte; ToolTip string; Disabled, Hidden bool; Click func(*ThumbButton, *etch.Window) }
func SetThumbBar(win *etch.Window, buttons []ThumbButton) error
type Vibrancy = etch.Vibrancy // VibrancyNone, VibrancyMica ("mica"), VibrancyAcrylic ("acrylic"), VibrancyTabbed ("tabbed")
```

---

## `native/linux`

`ekesti.dev/etch/native/linux` · Linux · Stubs Elsewhere · [Native Platform](../guides/platform-and-system/native-platform.md)

Active Vulkan instance/device/queue handles, DMA-BUF capability probe, and serialized queue execution helper (safe stubs elsewhere).

```go [native_linux.go]
type VulkanContext struct { Instance, PhysicalDevice, Device, Queue uintptr; QueueFamily uint32 }
func VulkanHandles() (VulkanContext, bool)
func SupportsDMABuf() bool
func WithVulkanQueue(fn func()) error
```

---


## See Also

- [Overview and Conventions](./index.md) · [Package Map](./packages.md) · [System and i18n API](./sys-api.md) · [Graphics API](./gfx-api.md)
- [Native Platform Guide](../guides/platform-and-system/native-platform.md)
