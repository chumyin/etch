+++
title = "Core & UI API Reference"
nav_title = "Core & UI (etch · ui)"
description = "Complete exported symbol reference for github.com/ekesti/etch and github.com/ekesti/etch/ui — application lifecycle, windows, flyouts, scopes, state, layout, styling, input, Canvas, motion, and DevView."
badge = "etch · ui"
+++

# Core & UI API Reference

Symbol reference for [`github.com/ekesti/etch`](#package-etch) and [`github.com/ekesti/etch/ui`](#package-ui) :badge[Stable 1.x]{variant="tip"} :badge[CGO_ENABLED=0]{variant="info"}.
For `motion` and `ui/uitest`, see [Motion & UITest API Reference](./motion-and-testing-api.md). Guides: [Core App & UI](../guides/core/index.md), [Motion & Kit](../guides/motion-and-kit/index.md).

## Section & Symbol Quick Index

| Section | Key Symbols |
| :--- | :--- |
| [`etch` Top-Level](#constants-errors-singletons--top-level-functions) | `App`, `Screen`, `RunOnMain`, `NewWindow`, `NewFlyout`, `Windows`, `ErrUnsupported`, `ErrWindowClosed` |
| [`etch.Application`](#application-etchapp) | `Run`, `Quit`, `Exit`, `Relaunch`, `WhenReady`, `OnReady`, `OnBeforeQuit`, `OnWillQuit`, `OnQuit`, `OnMemoryWarning` |
| [`etch.Window`](#window-windowoptions-content--windowstate) | `WindowOptions`, `TitleBarStyle`, `Vibrancy`, `WindowState`, `Window` (`Update`, `Invalidate`, `SetBounds`, `OnClose`) |
| [`etch` Flyouts & Screens](#flyouts-newflyout-flyoutoptions-placement) | `FlyoutOptions`, `Placement`, `TrayAnchor`, `ScreenModule`, `Display`, `Point`, `Size`, `Rectangle` |
| [`ui` View, Ctx & Scopes](#view-ctx-scopes-identity--lifecycle) | `New`, `View`, `Ctx`, `Scope`, `Memo`, `Key`, `For`, `Use`, `Task`, `After`, `Every`, `Ref`, `NodeAnchor` |
| [`ui` State & Context](#reactive-state--context-cascade) | `State[T]`, `NewState`, `UseState`, `ContextKey[T]`, `Provide`, `ProvideState`, `WithFg`, `WithTextStyle`, `Env` |
| [`ui` Elements](#element-constructors-all-return-handle) | `Box`, `Row`, `Col`, `Wrap`, `ZStack`, `Grid`, `Spacer`, `Viewport`, `Portal`, `Presence`, `Text`, `Image`, `SVG`, `Shader`, `Draw` |
| [`ui` Layout & Portals](#layout-sizing-grid-sticky-portals--viewport) | `Size`, `Px`, `Pct`, `Flex`, `Edge`, `Align`, `Track`, `CustomLayout`, `StickyOpts`, `PortalOpts`, `ViewportSource` |
| [`ui` Styling & Materials](#styling-colors-chrome-filters--materials) | `Color`, `Transparent`, `RGBA`, `Hex`, `Brush`, `Border`, `Shadow`, `Filter`, `Material`, `Style`, `InteractiveOpts` |
| [`ui` Text & Rich Text](#text--rich-text) | `TextStyle` (`= text.Style`), `TextAlign`, `TextOpts`, `TextSpan`, `SelectableOpts` |
| [`ui` Input, Focus & A11y](#input-focus-shortcuts-dnd-ime--accessibility) | `InputEvent`, `Input`, `OnWindowShortcut`, `FocusNode`, `TextInputOpts`, `DragSource`, `DropTarget`, `Access` |
| [`ui` Drawing & Shaders](#drawing-images-svg-external-textures--shaders) | `ImageOpts`, `AsyncImageOpts`, `TextureOpts`, `SVGOpts`, `ShaderOpts`, `Canvas` |
| [`ui` Motion & Scroll](#motion-presence-flip-scroll-pan--flyouts) | `Float`, `Spring`, `Transition`, `Tween`, `Pulse`, `SpringState`, `PresenceSpec`, `ScrollState`, `PanOpts`, `FlyoutSpec` |
| [`ui` Diagnostics (`DevView`)](#dev--diagnostics-devview) | `DevView`, `DevWarning`, `DevDiagnostics`, `DevNodeInfo` |

---

## Package `etch`

Import path: `github.com/ekesti/etch` :badge[App / Windowing]{variant="accent"} :badge[Main-Thread Marshaled]{variant="tip"} · Guides: [App & Windows](../guides/core/app-and-windows.md), [Flyouts & Portals](../guides/core/flyouts-and-portals.md)

### Constants, Errors, Singletons & Top-Level Functions

::param-field
+++
name = "etch.RunOnMain"
lang = "go"
type = 'func(fn func())'
+++
Executes `fn` synchronously on the OS main thread. Goroutine-safe; calls issued after application quit are dropped.
::

::param-field
+++
name = "etch.NewWindow"
lang = "go"
type = 'func(opts WindowOptions) (*Window, error)'
+++
Creates a native OS window once `etch.App` is ready (call inside `etch.App.WhenReady`).
::

::param-field
+++
name = "etch.NewFlyout"
lang = "go"
type = 'func(opts FlyoutOptions) (*Window, error)'
+++
Creates a frameless OS-backed flyout window anchored to a parent window or tray anchor.
::

```go [etch_top_level.go]
const Version = version.Version
var ErrLoopStopped, ErrUnsupported, ErrWindowClosed error // match with errors.Is
var App *Application; var Screen *ScreenModule

func RunOnMain(fn func()) // sync main-thread execution; dropped after quit
func PostOnMain(fn func()) bool // async main-thread execution; non-blocking, false after quit
func NewWindow(opts WindowOptions) (*Window, error) // native window once App is ready
func NewFlyout(opts FlyoutOptions) (*Window, error) // frameless anchored flyout window
func FocusedWindow() *Window; func WindowByID(id int) *Window; func Windows() []*Window
```

### `Application` (`etch.App`)

::callout
+++
type = "important"
title = "Main-thread & quit-hook semantics"
+++
`etch.App.Run()` **must** be called from `main()` (which `etch`'s `init()` pins via `runtime.LockOSThread()`). Use `App.Quit()` for graceful shutdown that fires `OnBeforeQuit` / `OnWillQuit` / `OnQuit`; `App.Exit(code)` terminates immediately and skips all quit hooks and `view.WaitTasks`.
::

::param-field
+++
name = "App.Run"
lang = "go"
type = 'func (a *Application) Run() error'
+++
Starts the native OS event loop on the main thread and blocks until the application quits. Must be called from `main()`.
::

::param-field
+++
name = "App.Quit"
lang = "go"
type = 'func (a *Application) Quit()'
+++
Requests a graceful, cancelable shutdown that runs `OnBeforeQuit`, `OnWillQuit`, and `OnQuit` hooks (unless `QuitEvent.PreventDefault()` is called when `SessionEnding` is `false`).
::

::param-field
+++
name = "App.Exit"
lang = "go"
type = 'func (a *Application) Exit(code int)'
+++
Terminates the process immediately with exit status `code`, bypassing quit hooks and `view.WaitTasks`.
::

::param-field
+++
name = "App.WhenReady"
lang = "go"
type = 'func (a *Application) WhenReady(fn func())'
+++
Runs `fn` on the main thread once the native application runtime is initialized (or immediately if `IsReady()` is already `true`). Create initial windows inside `WhenReady`.
::

```go [etch_application.go]
type AboutPanelOptions struct { ApplicationName, ApplicationVersion, Version, Copyright, Credits string }
type Preventable struct { /* unexported */ } // PreventDefault(); DefaultPrevented() bool
type QuitEvent struct {
	Preventable
	SessionEnding bool // OS logout/shutdown; cannot be canceled
	Reloading     bool // true during `go tool etch dev` hot-reload swap
}

// *Application method set (accessed via etch.App):
type Application interface { // (concrete *Application)
	Run() error // starts OS event loop on main(); blocks until quit
	Quit() // graceful cancelable quit (runs quit hooks)
	Exit(code int) // immediate exit; skips quit hooks & WaitTasks
	Relaunch(args ...string) // quits and spawns a fresh instance
	IsReady() bool; WhenReady(fn func()); IsPackaged() bool; IsDev() bool
	Name() string; SetName(name string); Version() string; SetVersion(v string); Identifier() string
	Focus(); IsActive() bool; Hide(); Show(); IsHidden() bool
	Badge() string; SetBadge(text string); SetBadgeCount(n int); ShowAboutPanel(opts AboutPanelOptions)
	SetWindowStateStore(s WindowStateStore); ClearWindowStates() error
	// Events (all return unsubscribe `off func()`):
	OnReady(func()) func(); OnWindowCreated(func(*Window)) func(); OnWindowAllClosed(func()) func()
	OnActivate(func(hasVisibleWindows bool)) func()
	OnDidBecomeActive(func()) func(); OnDidResignActive(func()) func()
	OnBeforeQuit(func(*QuitEvent)) func(); OnWillQuit(func(*QuitEvent)) func()
	OnQuitCanceled(func()) func(); OnQuit(func()) func()
	OnOpenFile(func(path string)) func(); OnOpenURL(func(url string)) func()
	OnNotificationClick(func(id string)) func(); OnMemoryWarning(func()) func()
}
```

### `Window`, `WindowOptions`, `Content` & `WindowState`

Key `WindowOptions` defaults: zero value creates a visible, resizable `800×600` centered native window. Set `StateKey` to persist and restore geometry across runs and `go tool etch dev` reloads.

::param-field
+++
name = "etch.WindowOptions"
lang = "go"
type = 'struct { Title string; Content Content; StateKey string; Width, Height int; ... }'
+++
Configuration struct passed to `etch.NewWindow`. Controls initial geometry (`Width`, `Height`, `Position`, `UseContentSize`, min/max bounds), persistence (`StateKey`), chrome (`Frameless`, `TitleBarStyle`, `TrafficLightPosition`, `Vibrancy`, `Transparent`, `CornerRadius`), capabilities (`DisableResize`/`Move`/`Close`, `AlwaysOnTop`, `Panel`, `Modal`), and attached `Content`.
::

::param-field
+++
name = "Window.Update"
lang = "go"
type = 'func (w *Window) Update(fn func())'
+++
Marshals `fn` onto the window's UI thread and triggers a repaint if needed. Safe to call from background goroutines.
::

::param-field
+++
name = "Window.Invalidate"
lang = "go"
type = 'func (w *Window) Invalidate()'
+++
Marks the window surface dirty and schedules a new frame on the next vsync.
::

::param-field
+++
name = "Window.SetBounds"
lang = "go"
type = 'func (w *Window) SetBounds(r Rectangle)'
+++
Sets the window's outer screen rectangle (position and size in logical DIPs). Use `SetContentBounds` to target the drawable client area instead.
::

::param-field
+++
name = "Window.OnClose"
lang = "go"
type = 'func (w *Window) OnClose(fn func(*CloseEvent)) (off func())'
+++
Subscribes to cancelable window close requests. Call `ev.PreventDefault()` inside `fn` to veto closing; returns an `off` unsubscribe function.
::

```go [etch_window.go]
type Content struct { /* unexported */ } // Valid() bool
type CloseEvent struct { Preventable; Window *Window }
type FileDropEvent struct { Paths []string; X, Y int }

type TitleBarStyle string      // TitleBarDefault ("default"), TitleBarHidden ("hidden"), TitleBarHiddenInset ("hiddenInset")
type WindowButtonsTheme string // ButtonsThemeSystem ("system"), ButtonsThemeLight ("light"), ButtonsThemeDark ("dark")
type Vibrancy string           // VibrancyNone (""), VibrancyWindow, VibrancyContent, VibrancySidebar, VibrancyHeader,
                               // VibrancyTitlebar, VibrancyMenu, VibrancyPopover, VibrancyHUD, VibrancySheet,
                               // VibrancyGlass ("glass"), VibrancyGlassClear ("glass-clear")
type ProgressState string      // ProgressNone (""), ProgressNormal, ProgressIndeterminate, ProgressPaused, ProgressError
type ProgressBar struct { State ProgressState; Value float64 }

type WindowState struct {
	X, Y, Width, Height int; Maximized, FullScreen bool; PixelX, PixelY, PixelWidth, PixelHeight int
}
type WindowStateStore interface {
	LoadWindowStates() (map[string]WindowState, error)
	SaveWindowStates(states map[string]WindowState) error
}

// WindowOptions (zero value = visible, resizable 800x600 centered window):
type WindowOptions struct {
	Title string; Content Content; StateKey string
	Width, Height int; UseContentSize bool; Position *Point
	MinWidth, MinHeight, MaxWidth, MaxHeight int; Maximized, FullScreen bool
	Frameless bool; TitleBarStyle TitleBarStyle; TrafficLightPosition *Point
	TitleBarHeight int; HideWindowButtons, AutoHideMenuBar bool; CornerRadius int; DisableShadow bool
	Transparent bool; BackgroundColor string; Vibrancy Vibrancy; VibrancyTint string; Opacity *float64
	Hidden, ConsumeActivationClick, DisableResize, DisableMove bool
	DisableMinimize, DisableMaximize, DisableClose, DisableFullScreen bool
	AlwaysOnTop, SkipTaskbar, IgnoreMouseEvents bool; Parent *Window; Modal, Panel bool
}

// *Window method set:
type Window interface { // (concrete *Window)
	// Identity, Lifecycle, Visibility & Focus:
	ID() int; NativeHandle() uintptr; Parent() *Window
	IsFlyout() bool; IsPanel() bool; IsDestroyed() bool; Close(); Destroy()
	Show(); ShowInactive(); Hide(); IsVisible() bool; Focus(); Blur(); IsFocused() bool; FlashFrame(flash bool)
	// Geometry & Window State:
	Bounds() Rectangle; SetBounds(Rectangle); ContentBounds() Rectangle; SetContentBounds(Rectangle)
	Position() (x, y int); SetPosition(x, y int); Size() (w, h int); SetSize(w, h int)
	ContentSize() (w, h int); SetContentSize(w, h int); Center()
	SetMinimumSize(w, h int); SetMaximumSize(w, h int); CornerRadius() float64; SetAnchor(Rectangle)
	Minimize(); Restore(); IsMinimized() bool; Maximize(); Unmaximize(); ToggleMaximize(); IsMaximized() bool
	SetFullScreen(bool); ToggleFullScreen(); IsFullScreen() bool
	// Capabilities & Flags:
	SetResizable(bool); IsResizable() bool; SetMovable(bool); IsMovable() bool
	SetMinimizable(bool); IsMinimizable() bool; SetMaximizable(bool); IsMaximizable() bool
	SetClosable(bool); IsClosable() bool; SetAlwaysOnTop(bool); IsAlwaysOnTop() bool
	SetSkipTaskbar(bool); SetVisibleOnAllWorkspaces(bool); SetContentProtection(bool); SetAutoHideMenuBar(bool)
	// Appearance, Chrome, Input, DnD & Rendering:
	Title() string; SetTitle(string); SetBackgroundColor(string) error
	SetVibrancy(Vibrancy); SetVibrancyTint(string) error; Opacity() float64; SetOpacity(float64)
	HasShadow() bool; SetHasShadow(bool); SetIcon(png []byte) error; SetWindowButtonsTheme(WindowButtonsTheme)
	SetDocumentEdited(bool); IsDocumentEdited() bool; SetRepresentedFile(string); RepresentedFile() string
	SetProgressBar(ProgressBar); IgnoresMouseEvents() bool; SetIgnoreMouseEvents(bool)
	SetInputRegion([]Rectangle); StartDataDrag(transfer.Data, transfer.DragOptions) error; CancelDataDrag()
	Invalidate(); Update(fn func()); Capture() ([]byte, error)
	// Events (all return unsubscribe `off func()`): OnReadyToShow, OnShow, OnHide, OnFocus, OnBlur, OnMove,
	// OnResize, OnMinimize, OnRestore, OnMaximize, OnUnmaximize, OnEnterFullScreen, OnLeaveFullScreen,
	// OnClose(func(*CloseEvent)), OnClosed, OnFileDrop(func(*FileDropEvent)).
}
```

### Flyouts (`NewFlyout`, `FlyoutOptions`, `Placement`)

::param-field
+++
name = "etch.FlyoutOptions"
lang = "go"
type = 'struct { Parent *Window; Tray *TrayAnchor; Anchor Rectangle; Placement Placement; ... }'
+++
Configures a frameless OS-backed flyout window created by `etch.NewFlyout`. Supports anchoring to either a `Parent` window rectangle or a system `Tray` anchor, auto-sizing via `FitContent`, `Popover` dismissal semantics, `Vibrancy`, `CornerRadius`, and `FadeIn`.
::

```go [etch_flyout.go]
type TrayAnchor struct { /* unexported */ } // returned by shell.Tray.Anchor
type Placement string // Placement{Bottom,Top,Right,Left}{Start,"",End}
type FlyoutOptions struct {
	Parent *Window; Tray *TrayAnchor; Anchor Rectangle; Placement Placement
	Gap, Width, Height int; FitContent bool; MinWidth, MinHeight, MaxWidth, MaxHeight int
	Focusable, Hidden, Shadow, Popover bool; Vibrancy Vibrancy; CornerRadius int; FadeIn bool; Content Content
}
```

### Screens & Geometry (`ScreenModule`, `Display`)

::param-field
+++
name = "etch.ScreenModule"
lang = "go"
type = 'struct (singleton etch.Screen)'
+++
Multi-monitor topology and cursor query module exposed as `etch.Screen`. Enumerates connected `Display` bounds, work areas, and DPI `ScaleFactor`, queries `CursorScreenPoint()`, and notifies on topology changes via `OnDisplaysChanged`.
::

```go [etch_screen.go]
type Point struct{ X, Y int }; type Size struct{ Width, Height int }
type Rectangle struct{ X, Y, Width, Height int }
type Display struct { ID int64; Label string; Bounds, WorkArea Rectangle; ScaleFactor float64; Rotation int; Internal, Primary bool }
// *ScreenModule methods (etch.Screen): Displays() []Display; PrimaryDisplay() Display;
// DisplayNearestPoint(Point) Display; DisplayMatching(Rectangle) Display;
// CursorScreenPoint() Point; OnDisplaysChanged(func()) (off func())
```

---

## Package `ui`

Import path: `github.com/ekesti/etch/ui` :badge[L2 Retained UI]{variant="accent"} :badge[UI-Thread Builders]{variant="warning"} · Guides: [Core App & UI](../guides/core/index.md), [Motion](../guides/motion-and-kit/motion.md), [Canvas & Shaders](../guides/graphics-and-shaders/index.md)

### View, Ctx, Scopes, Identity & Lifecycle

::param-field
+++
name = "ui.New"
lang = "go"
type = 'func(root func(*Ctx), opts ...ViewOptions) *View'
+++
Creates a retained L2 `ui.View` bound to the `root` builder function. Pass `v.Content()` into `etch.WindowOptions.Content` to mount it into a native window.
::

::param-field
+++
name = "ui.Scope"
lang = "go"
type = 'func(c *Ctx, fn func(*Ctx))'
+++
Reactive isolation boundary: isolates inner `State[T]`{.ts-type} subscriptions so child updates do not rebuild parent scopes, while always re-running `fn` when the parent rebuilds (safe for reading plain Go props). Multi-child `Scope` inside `Row`/`Col` inherits the enclosing container's direction and matching gap (when unset) while preserving its relayout and retained-segment boundary.
::

::param-field
+++
name = "ui.Memo[K comparable]"
lang = "go"
type = 'func(c *Ctx, deps K, fn func(*Ctx))'
+++
Memoized reactive scope: skips rebuilding `fn` whenever `deps == prevDeps` and inner `State[T]`{.ts-type}, context keys, and auto-subscribed `c.Env()` / `c.Scale()` / `c.TextScale()` / `c.HighContrast()` / `c.Viewport()` are clean.
::

::param-field
+++
name = "ui.Key[K comparable]"
lang = "go"
type = 'func(c *Ctx, k K, fn func())'
+++
Assigns a stable identity key `k` to nodes, hooks (`Use`, `UseState`, `UseRef`), and animations mounted inside `fn` so state survives sibling reordering and conditional branches.
::

::param-field
+++
name = "ui.For[T any, K comparable]"
lang = "go"
type = 'func(c *Ctx, items []T, keyFn func(T) K, render func(*Ctx, T), opts ...ForOpts)'
+++
Unified keyed list builder with automatic scroll virtualization (`ForVirtualizeAuto`, `ForVirtualizeAlways`, `ForVirtualizeNever`). Clean keyed item scopes skip `render` if key/deps do not change.
::

::param-field
+++
name = "ui.Use[T any]"
lang = "go"
type = 'func(c *Ctx, init func() T) T'
+++
Retains a scope-owned value across rebuilds and automatically invokes `Dispose()` or `Close()` (in LIFO order) when the enclosing scope unmounts or the `View` detaches.
::

::param-field
+++
name = "ui.Task[K comparable]"
lang = "go"
type = 'func(c *Ctx, key K, fn func(ctx context.Context))'
+++
Launches a scope-bound background goroutine that auto-cancels whenever `key` changes or the owning scope unmounts.
::

::param-field
+++
name = "ui.After"
lang = "go"
type = 'func(c *Ctx, active bool, delay time.Duration, onDone func(), key ...uint64)'
+++
Schedules a scope-bound one-shot timer on the UI thread that fires `onDone` after `delay` while `active` is `true`. Changing optional `key` resets the countdown; unmounting or setting `active = false` cancels it.
::

::param-field
+++
name = "ui.Every"
lang = "go"
type = 'func(c *Ctx, active bool, interval time.Duration, onTick func())'
+++
Runs a scope-bound repeating timer on the UI thread every `interval` while `active` is `true`, automatically stopping when `active` becomes `false` or the scope unmounts.
::

::param-field
+++
name = "ui.Ref"
lang = "go"
type = 'func NewRef() *Ref / func UseRef(c *Ctx) *Ref'
+++
Stable handle to a mounted element attached via `Handle.Ref(ref)`. Exposes `Bounds()`, `Focus()`, `Blur()`, `IsFocused()`, `IsFocusVisible()`, `FocusWithin()`, `ScrollIntoView()`, and goroutine-safe `RequestDraw()`. All other methods are UI-thread-only.
::

```go [ui_view_ctx_scopes.go]
type NodeID uint32; type NodeKey uint64
type ViewOptions struct {
	ReducedMotion, RespectTextScale *bool; Context context.Context; DisableTasks, DisableDevControl bool
}
func New(root func(*Ctx), opts ...ViewOptions) *View

// *View methods (1 signature per line):
func (v *View) Content() etch.Content
func (v *View) Detach()
func (v *View) Dev() DevView
func (v *View) Now() time.Duration
func (v *View) Post(fn func()) // goroutine-safe; no root rebuild
func (v *View) RequestFrame() // goroutine-safe
func (v *View) RequestDraw(key NodeKey)
func (v *View) ActiveTasks() int // goroutine-safe
func (v *View) WaitTasks(ctx context.Context) error // goroutine-safe
func (v *View) ActiveDrag() (DragState, bool)
func (v *View) OpenFlyout(spec FlyoutSpec, root func(*Ctx)) *Flyout
func (v *View) WindowFocused() bool
func (v *View) Focus(key NodeKey, opts ...FocusOpts) // UI-thread-only; O(N) scan (prefer Ref.Focus)
func (v *View) Blur() // UI-thread-only
func (v *View) FocusedKey() (NodeKey, bool)
func (v *View) IsFocused(key NodeKey) bool
func (v *View) IsFocusVisible(k NodeKey) bool
func (v *View) FocusWithin(key NodeKey) bool
func (v *View) FocusTakesText() bool
func (v *View) ScrollIntoView(key NodeKey, opts ScrollIntoOpts)
func (v *View) SyncTextInput() // UI-thread-only
func (v *View) Announce(msg string)
func (v *View) Alert(msg string)
func (v *View) UploadImage(img image.Image) (gpu.ImageHandle, error)
func (v *View) UploadImageBytes(w, h int, data []byte, format gpu.TextureFormat) (gpu.ImageHandle, error)
func (v *View) DeleteImage(h gpu.ImageHandle) bool
func (v *View) RegisterMaterial(desc gpu.MaterialDesc) (gpu.MaterialHandle, error)
func (v *View) UpdateMaterial(h gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, error)
func (v *View) DeleteMaterial(h gpu.MaterialHandle) bool
func (v *View) RegisterTexture(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error)
func (v *View) UpdateTexture(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error)
func (v *View) DeleteTexture(h gpu.TextureHandle) bool
func (v *View) UseShader(asset gpu.ShaderAsset) gpu.MaterialHandle

// *Ctx methods (build-time only; never store across frames):
func (c *Ctx) Env() Env // subscribes active Scope/Memo
func (c *Ctx) Scale() float32 // subscribes active Scope/Memo
func (c *Ctx) TextScale() float32 // subscribes active Scope/Memo
func (c *Ctx) HighContrast() bool // subscribes active Scope/Memo
func (c *Ctx) Viewport() geom.RectF // subscribes active Scope/Memo
func (c *Ctx) Now() time.Duration
func (c *Ctx) WindowFocused() bool
func (c *Ctx) RequestFrame()
func (c *Ctx) WakeAfter(delay time.Duration) // re-wakes active Scope once after delay (earliest wins)
func (c *Ctx) Resources() Resources // goroutine-safe GPU resource handle for c's View
func (c *Ctx) TextSystem() *text.System
func (c *Ctx) Blur()
func (c *Ctx) FocusTakesText() bool
func (c *Ctx) SyncTextInput()
func (c *Ctx) Announce(msg string)
func (c *Ctx) Alert(msg string)
func (c *Ctx) ActiveDrag() (DragState, bool)
func (c *Ctx) OpenFlyout(spec FlyoutSpec, root func(*Ctx)) *Flyout
func (c *Ctx) PopupMenu(m *menu.Menu, x, y float64) bool
func (c *Ctx) CanShowDefinition() bool
func (c *Ctx) ShowDefinition(word string, x, y float64, style text.Style) bool
// Access GPU/image/material/texture/shader lifecycle methods via c.Resources() (returns Resources,
// which mirrors *View's UploadImage*, DeleteImage, Register/Update/DeleteMaterial,
// Register/Update/DeleteTexture, and UseShader methods and is safe to retain across frames/goroutines).

// Scopes, Keys, Slots, Tasks & Timers:
type ForVirtualizeMode uint8 // ForVirtualizeAuto, ForVirtualizeAlways, ForVirtualizeNever
type ForOpts struct { EstimatedExtent, UniformExtent float32; Virtualize ForVirtualizeMode }
func Scope(c *Ctx, fn func(*Ctx)) // reactive isolation boundary (re-runs on parent rebuild)
func Memo[K comparable](c *Ctx, deps K, fn func(*Ctx)) // memoized scope (skips when deps & subscriptions clean)
func Key[K comparable](c *Ctx, k K, fn func())
func For[T any, K comparable](c *Ctx, items []T, keyFn func(T) K, render func(*Ctx, T), opts ...ForOpts)
func Use[T any](c *Ctx, init func() T) T // auto-calls Dispose() or Close() on unmount
func Task[K comparable](c *Ctx, key K, fn func(ctx context.Context))
func After(c *Ctx, active bool, delay time.Duration, onDone func(), key ...uint64)
func Every(c *Ctx, active bool, interval time.Duration, onTick func())

// *Ref (ONLY RequestDraw is goroutine-safe; all other methods are UI-thread-only):
func NewRef() *Ref; func UseRef(c *Ctx) *Ref
// *Ref methods: Key() NodeKey; Bounds() (geom.RectF, bool); Focus(opts ...FocusOpts); Blur();
// IsFocused() bool; IsFocusVisible() bool; FocusWithin() bool; ScrollIntoView(opts ...ScrollIntoOpts);
// RequestDraw() // goroutine-safe
type NodeAnchor struct { OnUnmount func(); Bounds, VisibleRect geom.RectF; Scale float32; Visible bool }
```

### Reactive State & Context Cascade

::param-field
+++
name = "ui.NewState / ui.UseState"
lang = "go"
type = 'func NewState[T any](initial T) *State[T] / func UseState[T any](c *Ctx, initial T) *State[T]'
+++
Creates a reactive `State[T]` cell initialized to `initial`. Use `NewState` for long-lived model/store state outside a builder and `UseState` for scope-retained local component state.
::

::param-field
+++
name = "State[T].Get / Peek / Set / Update / Touch"
lang = "go"
type = '(*State[T])'
+++
- `Get(c *Ctx) T` :badge[UI-thread]{variant="warning"} — subscribes the active `Scope`/`Memo` and returns the current value.
- `Peek() T`, `Set(v T)`, `Update(fn func(*T))`, `Touch()` :badge[Goroutine-safe]{variant="tip"} — safe from any goroutine. **Never** call `Peek`/`Set`/`Update`/`Touch` on the same `State` inside `Update(fn)` (immediate self-deadlock).
::

::param-field
+++
name = "ui.Provide / ui.ProvideState"
lang = "go"
type = 'func Provide[T any](c *Ctx, key ContextKey[T], val T, body func()) / func ProvideState[T any](c *Ctx, key ContextKey[T], st *State[T], body func())'
+++
Pushes a contextual value or reactive `*State[T]` for `key` down into all descendants built inside `body`. `ProvideState` lets descendants auto-subscribe without rebuilding intermediate scopes.
::

::param-field
+++
name = "ContextKey[T].Get"
lang = "go"
type = 'func (k ContextKey[T]) Get(c *Ctx) T'
+++
Reads the nearest ancestor `Provide` or `ProvideState` value for `k` (or `k`'s fallback) and auto-subscribes the active scope when backed by `ProvideState`.
::

::param-field
+++
name = "Ctx.Env"
lang = "go"
type = 'func (c *Ctx) Env() Env'
+++
Returns the current window and OS environment snapshot (`Dark`, `RightToLeft`, `Active`, `Focused`, `Scale`, `Preferences`, `Locale`, `TitleBar`) and auto-subscribes the active `Scope`/`Memo` to environment changes.
::

```go [ui_state_context.go]
type State[T any] struct { /* unexported */ }
func NewState[T any](initial T) *State[T]; func UseState[T any](c *Ctx, initial T) *State[T]
// *State[T] methods: Get(c *Ctx) T (UI thread; subscribes scope); Peek() T; Set(v T);
// Update(fn func(*T)) (holds lock — never re-enter same State); Touch() (all goroutine-safe except Get)

type ContextKey[T any] struct { /* unexported */ }
func NewContext[T any](fallback T) ContextKey[T]; func (k ContextKey[T]) Get(c *Ctx) T
func Provide[T any](c *Ctx, key ContextKey[T], val T, body func())
func ProvideState[T any](c *Ctx, key ContextKey[T], st *State[T], body func())

func EnvDisabled() ContextKey[bool]; func EnvFg() ContextKey[Color]; func EnvTextStyle() ContextKey[TextStyle]
func WithDisabled(c *Ctx, disabled bool, body func()); func WithFg(c *Ctx, fg Color, body func())
func WithTextStyle(c *Ctx, style TextStyle, body func())

type TitleBar struct{ Height, Left, Right, Bottom int }
type EnvPreferences struct { ReduceMotion, ReduceTransparency, HighContrast bool; TextScale float64 }
type Env struct {
	Dark, RightToLeft, Active, Focused, Occluded, AccessibilityOn, HideWindowButtons, WideGamut, ShowsMaterial bool
	Preferences EnvPreferences; Locale, UIFont string; Scale, ContentCorners float64
	RefreshPeriod time.Duration; TitleBar TitleBar
}
```

### Element Constructors (All Return `Handle`)

All element constructors mount immediately into the active parent node and return a chainable `ui.Handle`{.ts-type}. Nest children inside `.Body(func() { ... })`.

::param-field
+++
name = "ui.Box / ui.Row / ui.Col / ui.Wrap"
lang = "go"
type = 'func(c *Ctx) Handle'
+++
Core flex container constructors: generic `Box`, horizontal `Row`, vertical `Col`, and multi-line wrapping `Wrap`. Configure spacing, alignment, padding, and sizing on the returned `Handle`.
::

::param-field
+++
name = "ui.Grid / ui.ZStack"
lang = "go"
type = 'func(c *Ctx) Handle'
+++
2D track layout (`Grid`, configured via `.GridCols`/`.GridRows`/`.GridAutoFlow` and child `.Span`/`.GridPlacement`) and overlapping layer stack (`ZStack`, stacking children in paint order).
::

::param-field
+++
name = "ui.Viewport"
lang = "go"
type = 'func(c *Ctx, scroll *ScrollState, src ViewportSource, opts ...ViewportOpts) Handle'
+++
Scroll-virtualized container backed by a `ViewportSource` (or `FixedViewportSource`). Only materializes visible rows plus `Overscan` around `scroll`.
::

::param-field
+++
name = "ui.Portal"
lang = "go"
type = 'func(c *Ctx, opts PortalOpts) Handle'
+++
Renders children into an elevated overlay layer outside ancestor clipping/transform bounds with optional `ZOrder`, `Modal` backdrop, `FocusTrap`, `AnchorRef`, and `DismissOnOutside` / `DismissOnEscape` handling.
::

::param-field
+++
name = "ui.Presence"
lang = "go"
type = 'func(c *Ctx, visible bool, spec PresenceSpec, fn func(*Ctx, PresenceState)) Handle'
+++
Coordinates enter/exit animations while keeping exiting subtrees mounted until `spec.Exit` settles, exposing a zero-rebuild `PresenceState.Progress` `Float`.
::

::param-field
+++
name = "ui.Text / ui.TextState / ui.TextSource / ui.RichText"
lang = "go"
type = 'func Text(c *Ctx, s string, styles ...TextStyle) Handle'
+++
Text element constructors: static/rebuilt `Text`, reactive `TextState` (subscribes internally), incremental document-backed `TextSource`, and multi-span interactive `RichText`.
::

::param-field
+++
name = "ui.Image / ui.AsyncImage / ui.Texture"
lang = "go"
type = 'func Image(c *Ctx, img gpu.ImageHandle, opts ...ImageOpts) Handle'
+++
Raster and GPU texture elements: uploaded `gpu.ImageHandle` (`Image`), task-loaded image with `Placeholder`/`Error` states (`AsyncImage`), and zero-copy external `gpu.TextureHandle` (`Texture`).
::

::param-field
+++
name = "ui.SVG"
lang = "go"
type = 'func(c *Ctx, doc *svg.Doc, opts ...SVGOpts) Handle'
+++
Renders a parsed `gfx/svg` vector document with `Fit`, `CurrentColor`, `Tint`, and dark-mode color-scheme selection.
::

::param-field
+++
name = "ui.Shader"
lang = "go"
type = 'func(c *Ctx, shader gpu.ShaderSource, opts ...ShaderOpts) Handle'
+++
Mounts a custom fragment shader quad (`gpu.ShaderAsset` or registered `gpu.MaterialHandle`) with up to 3 `vec4` uniform rows, 4 bound textures (`Tex0`..`Tex3`), rounded corners, and optional backdrop sampling.
::

::param-field
+++
name = "ui.Draw"
lang = "go"
type = 'func(c *Ctx, fn func(*Canvas, geom.RectF)) Handle'
+++
Creates a custom 2D immediate-mode drawing surface whose callback `fn` executes at paint time with a `*Canvas` and the element's laid-out bounds.
::

```go [ui_elements.go]
func Box(c *Ctx) Handle; func Row(c *Ctx) Handle; func Col(c *Ctx) Handle
func Wrap(c *Ctx) Handle; func ZStack(c *Ctx) Handle; func Grid(c *Ctx) Handle; func Spacer(c *Ctx) Handle
func Custom(c *Ctx, l CustomLayout) Handle
func Group(c *Ctx, fn func(*Ctx), spec ...SpringSpec) Handle
func Responsive(c *Ctx, fn func(c *Ctx, w, h float32)) Handle
func Viewport(c *Ctx, scroll *ScrollState, src ViewportSource, opts ...ViewportOpts) Handle
func Portal(c *Ctx, opts PortalOpts) Handle
func Presence(c *Ctx, visible bool, spec PresenceSpec, fn func(*Ctx, PresenceState)) Handle
func Text(c *Ctx, s string, styles ...TextStyle) Handle
func TextState(c *Ctx, state *State[string], styles ...TextStyle) Handle
func TextSource(c *Ctx, src *text.Source, styles ...TextStyle) Handle
func RichText(c *Ctx, spans ...TextSpan) Handle
func Image(c *Ctx, img gpu.ImageHandle, opts ...ImageOpts) Handle
func AsyncImage(c *Ctx, key string, load func(context.Context) (image.Image, error), opts ...AsyncImageOpts) Handle
func Texture(c *Ctx, tex gpu.TextureHandle, opts ...TextureOpts) Handle
func SVG(c *Ctx, doc *svg.Doc, opts ...SVGOpts) Handle
func Shader(c *Ctx, shader gpu.ShaderSource, opts ...ShaderOpts) Handle
func Draw(c *Ctx, fn func(*Canvas, geom.RectF)) Handle
```

### Layout, Sizing, Grid, Sticky, Portals & Viewport

::callout
+++
type = "warning"
title = "Critical layout invariants"
+++
- `ui.Pct(frac)` takes a **`[0, 1]` fraction** (`ui.Pct(0.5)` = 50%, **not** `50`).
- `Handle.Shrink(weight)` defaults to **`0`**, unlike CSS flexbox (`1`).
- `Handle.GridPlacement(colStart, rowStart, colSpan, rowSpan)` uses **1-based** track indices (`0` = auto).
::

::param-field
+++
name = "ui.Size"
lang = "go"
type = 'Px(dp float32) | Pct(frac float32) | Flex(weight float32) | Auto | Hug | Fill'
+++
Tagged dimension value passed to `Handle.W`, `Handle.H`, `Handle.Size`, and min/max constraints. Note `Pct` takes a `[0, 1]` fraction (`Pct(0.5)` = 50%).
::

::param-field
+++
name = "ui.Track"
lang = "go"
type = 'TrackAuto() | TrackFixed(dp) | TrackFr(fr) | TrackMinContent() | TrackMaxContent() | TrackFitContent(max) | TrackMinMax(min, max)'
+++
Grid column/row track sizing definition passed to `Handle.GridCols`, `Handle.GridRows`, `Handle.GridAutoCols`, and `Handle.GridAutoRows`.
::

::param-field
+++
name = "ui.PortalOpts"
lang = "go"
type = 'struct { ZOrder int32; Modal, ModalExempt, DismissOnOutside, DismissOnEscape, FocusTrap bool; AnchorRef *Ref; Anchor AnchorOpts; OnDismiss func(DismissReason) }'
+++
Options configuring portal layering, focus trapping, target anchoring (`AnchorRef` + `AnchorOpts`), and dismissal callbacks (`DismissReason`).
::

::param-field
+++
name = "ui.ViewportSource"
lang = "go"
type = 'interface { Count() int; EstimateExtent(index int) float32; Build(c *Ctx, index int) }'
+++
Data source interface for `ui.Viewport` virtualization. Implement `UniformViewportSource` (or use `FixedViewportSource`) when all items share a constant extent for O(1) scroll offset mapping.
::

```go [ui_layout.go]
type SizeKind uint8 // SizeAuto, SizeFixed, SizePercent, SizeHug, SizeFill
type Size uint64; const (Auto Size = ...; Hug Size = ...; Fill Size = ...)
func Px(dp float32) Size
func Pct(frac float32) Size // fraction in [0, 1], e.g. Pct(0.5) = 50% (NOT 50)
func Flex(weight float32) Size
func (s Size) Kind() SizeKind; func (s Size) Value() float32

type Edge struct{ Top, Right, Bottom, Left float32 }
func PadAll(dp float32) Edge; func PadXY(x, y float32) Edge; func PadTRBL(t, r, b, l float32) Edge
type Align uint8 // AlignStart, AlignCenter, AlignEnd, AlignStretch, AlignBaseline, AlignSpaceBetween, AlignSpaceAround, AlignSpaceEvenly
type Dir uint8   // DirAuto, DirLTR, DirRTL

type TrackKind uint8 // TrackKindAuto, TrackKindFixed, TrackKindFr, TrackKindMinContent, TrackKindMaxContent, TrackKindFitContent, TrackKindMinMax
type Track struct { Kind TrackKind; Min, Max float32 }
func TrackAuto() Track; func TrackFixed(dp float32) Track; func TrackFr(fr float32) Track
func TrackMinContent() Track; func TrackMaxContent() Track
func TrackFitContent(max float32) Track; func TrackMinMax(min, max float32) Track
type GridAutoFlow uint8 // GridFlowRow, GridFlowColumn, GridFlowRowDense, GridFlowColumnDense

type Constraints struct { MinW, MaxW, MinH, MaxH float32 }; type Size2D struct { W, H float32 }
type CustomLayout interface { Measure(lc *LayoutCtx, avail Constraints) Size2D; Arrange(lc *LayoutCtx, final Size2D) }
// *LayoutCtx methods: ChildCount() int; MeasureChild(i int, c Constraints) Size2D;
// PlaceChild(i int, x, y, w, h float32); VisibleRect() geom.RectF

type StickyOpts struct { Top, Bottom, Left, Right float32; PinTop, PinBottom, PinLeft, PinRight bool }
func StickyTop(dp float32) StickyOpts; func StickyBottom(dp float32) StickyOpts
func StickyLeft(dp float32) StickyOpts; func StickyRight(dp float32) StickyOpts

type AnchorSide uint8  // AnchorBottom, AnchorTop, AnchorLeft, AnchorRight
type AnchorAlign uint8 // AnchorStart, AnchorCenter, AnchorEnd
type AnchorOpts struct { Side AnchorSide; Align AnchorAlign; Offset, CrossOffset, Margin float32; NoFlip, NoClamp bool }
type DismissReason uint8 // DismissProgrammatic, DismissEscape, DismissOutside, DismissSelection, DismissBlur
type PortalOpts struct {
	ZOrder int32; Modal, ModalExempt, DismissOnOutside, DismissOnEscape, FocusTrap bool
	AnchorRef *Ref; Anchor AnchorOpts; OnDismiss func(DismissReason)
}

type ViewportOpts struct { Overscan, UniformExtent float32; KeyPrefix NodeKey }
type ViewportSource interface { Count() int; EstimateExtent(index int) float32; Build(c *Ctx, index int) }
type UniformViewportSource interface { ViewportSource; UniformExtent() float32 }
func FixedViewportSource(count int, itemHeight float32, build func(*Ctx, int)) ViewportSource

// Handle Layout & Structure methods (return Handle unless noted):
// Structure: Body(func()), Valid() bool, Key() NodeKey, Ref(*Ref), TestID(string),
//   Anchor(func(*NodeAnchor)), OnLayout(func(bounds, visible geom.RectF)), Collapsed(), RelayoutBoundary()
// Sizing: Size(w, h Size), W(Size), H(Size), Fill(), MinSize(w, h Size), MinW(Size), MinH(Size),
//   MaxW(Size), MaxH(Size), Aspect(float32),
//   Shrink(weight float32) // default is 0, unlike CSS flexbox
// Flex & Align: Row(), Col(), Gap(float32), RowColGap(row, col float32), Align(main, cross Align),
//   Justify(Align), Cross(Align), Center(), AlignSelf(Align), AlignContent(Align), Dir(Dir)
// Padding: Pad(Edge), PadAll(float32), PadXY(x, y float32), PadTRBL(t, r, b, l float32),
//   PadLogical(Edge), PadStart(float32), PadEnd(float32)
// Positioning: Float(), Pos(x, y float32), Inset(Edge), InsetTop/Right/Bottom/Left(float32),
//   ZOrder(int32), Sticky(StickyOpts), Portal(PortalOpts), AnchorTo(target *Ref, opts ...AnchorOpts)
// Grid: GridCols(...Track), GridRows(...Track), GridAutoCols(Track), GridAutoRows(Track),
//   GridAutoFlow(GridAutoFlow), Span(cols, rows int),
//   GridPlacement(colStart, rowStart, colSpan, rowSpan int) // 1-based; 0 = auto
```

### Styling, Colors, Chrome, Filters & Materials

::param-field
+++
name = "ui.Style"
lang = "go"
type = 'struct (immutable value type)'
+++
Transient hover-lease style bundle for `Handle.Interactive` and `Handle.InteractiveOpts`. Unlike `ui.Handle`{.ts-type}, `ui.Style`{.ts-type} is an immutable value type — **always assign the return value** (`s = s.Bg(...)`).
::

::param-field
+++
name = "Handle.Interactive / Handle.InteractiveOpts"
lang = "go"
type = 'func (h Handle) Interactive(hover Style, spec ...SpringSpec) Handle'
+++
Attaches a zero-rebuild L1 hover-lease transition to an element so background, foreground, border, and opacity animate smoothly on pointer hover without rebuilding Go scopes. Use `InteractiveOpts` for separate `HoverIn`/`HoverOut` springs or `Pressed` state.
::

::param-field
+++
name = "ui.Material"
lang = "go"
type = 'MaterialNativeGlass(tint ...Color) | MaterialFrosted(blur float32, tint Color) | MaterialShader(shader gpu.ShaderSource, uniforms ...[3][4]float32)'
+++
Surface material descriptor applied via `Handle.Material(...)`, supporting OS-native vibrancy glass, frosted backdrop blur, or custom backdrop-reading GPU shaders.
::

```go [ui_styling.go]
type ColorSpace uint8 // ColorSpaceSRGB, ColorSpaceDisplayP3, ColorSpaceOklab
type MixSpace uint8   // MixOklab, MixSRGB
type Color struct { /* 20 B premultiplied extended-sRGB + space + expr */ }
func Transparent() Color // explicit zero-alpha clear; zero Color{} = unset/inherit
func RGBA(r, g, b, a float32) Color; func PremulRGBA(r, g, b, a float32) Color
func Hex(rgb uint32) Color; func HexA(rgba uint32) Color; func ParseHex(s string) (Color, bool)
func DisplayP3(r, g, b, a float32) Color; func Oklch(l, c, h, a float32) Color
func StateColor(c *Ctx, st *State[Color]) Color; func Mix(c *Ctx, a, b Color, t Float, spaceOpt ...MixSpace) Color
func WithAlpha(c *Ctx, col Color, alpha Float) Color; func ScaleAlpha(c *Ctx, col Color, alpha Float) Color
// Color methods: IsZero() bool; Space() ColorSpace; RGBA() (r, g, b, a float32); Premul() [4]float32;
// Mix(other Color, t float32, space ...MixSpace) Color; WithAlpha(float32) Color; ScaleAlpha(float32) Color

type BrushKind uint8 // BrushNone, BrushLinear, BrushRadial, BrushConic
type GradientSpread uint8 // SpreadPad, SpreadRepeat, SpreadReflect
type GradientStop struct { Offset float32; Color Color }
func ColorStop(offset float32, col Color) GradientStop
func LinearGradient(angleDeg float32, stops ...GradientStop) Brush
func LinearGradientPoints(x0, y0, x1, y1 float32, stops ...GradientStop) Brush
func RadialGradient(cx, cy, innerFrac, outerFrac float32, stops ...GradientStop) Brush
func ConicGradient(cx, cy, startRad, sweepRad float32, stops ...GradientStop) Brush
// Brush methods: Active() bool; StopCount() int; StopAt(i int) GradientStop; WithSpread(GradientSpread) Brush; WithSpace(MixSpace) Brush

type BorderStyle uint8    // BorderSolid, BorderDashed, BorderDotted
type BorderPosition uint8 // BorderInside, BorderCenter, BorderOutside, BorderOverlay
type Border struct {
	Width float32; Sides [4]float32; Color Color; Brush Brush
	Style BorderStyle; Position BorderPosition; DashPeriod, DashLen, DashPhase float32
}
func Stroke(width float32, col Color) Border; func StrokeSides(top, right, bottom, left float32, col Color) Border

type CornerStyle uint8 // CornerCircular, CornerContinuous, CornerBevel
type ClipMode uint8    // ClipNone, ClipRect, ClipRounded
type MaskMode uint8    // MaskNone, MaskAlpha, MaskLuminance, MaskInvertedAlpha
type BlendMode uint8   // BlendNormal, BlendMultiply, BlendScreen, BlendOverlay, BlendDarken, BlendLighten,
                       // BlendColorDodge, BlendColorBurn, BlendHardLight, BlendSoftLight, BlendDifference,
                       // BlendExclusion, BlendHue, BlendSaturation, BlendColor, BlendLuminosity, BlendPlus,
                       // BlendSrcIn, BlendDstIn, BlendSrcOut, BlendPlusLighter
type Shadow struct { Color Color; Blur, Spread, OffsetX, OffsetY float32; Inset bool }

type FilterKind uint8 // FilterKindNone, FilterKindBlur, FilterKindProgressiveBlur,
                      // FilterKindSaturate, FilterKindBrightness, FilterKindContrast, FilterKindGrayscale
type Filter struct { Kind FilterKind; Value, DirX, DirY, StartFrac float32 }
func FilterBlur(radiusDP float32) Filter; func FilterProgressiveBlur(radiusDP, dirX, dirY, startFrac float32) Filter
func FilterSaturate(factor float32) Filter; func FilterBrightness(factor float32) Filter
func FilterContrast(factor float32) Filter; func FilterGrayscale(amount float32) Filter

type MaterialKind uint8 // MaterialKindNone, MaterialKindNativeGlass, MaterialKindFrosted, MaterialKindShader
type Material struct { Kind MaterialKind; Tint Color; BlurRadius, Saturation float32; Shader gpu.MaterialHandle; Uniforms [3][4]float32 }
func MaterialNativeGlass(tint ...Color) Material; func MaterialFrosted(blur float32, tint Color) Material
func MaterialShader(shader gpu.ShaderSource, uniforms ...[3][4]float32) Material

// Transient hover-lease Style bundle for Handle.Interactive / InteractiveOpts:
type Style struct { /* unexported */ } // immutable value type; always assign return value
// Style methods: Bg(Color) Style; Fg(Color) Style; Border(Border) Style; Opacity(float32) Style;
// HoverOut(SpringSpec) Style; SuppressHover(bool) Style; Merge(Style) Style
type InteractiveOpts struct { Hover Style; HoverIn, HoverOut SpringSpec; Pressed bool }

// Handle Styling, Transform & Compositing methods (all return Handle):
// Background & Borders: Bg(Color), BgBrush(Brush), Fg(Color), Border(Border), Radius(float32),
//   Corners(tl, tr, br, bl float32), CornerStyle(CornerStyle), Shadow(...Shadow)
// Layers & Effects: Opacity(float32), Clip(ClipMode), Isolate(BlendMode), BackdropBlur(float32),
//   Filters(...Filter), BackdropFilters(...Filter), Material(Material)
// Transforms & Hover: Translate(x, y float32), TranslateX/Y(float32), Scale(float32), ScaleXY(sx, sy float32),
//   Rotate(rad float32), TransformOrigin(ox, oy float32), Transform3D([16]float32),
//   Interactive(Style, ...SpringSpec), InteractiveOpts(InteractiveOpts)
```

### Text & Rich Text

::param-field
+++
name = "ui.TextOpts"
lang = "go"
type = 'struct { MaxLines int; Ellipsis string; Truncate TruncateMode; NoWrap, NoBreakWords bool; Align TextAlign; Justify, Balance, Pretty bool; Indent float32; Spans []text.Span }'
+++
Paragraph layout and truncation options applied via `Handle.TextOpts(...)`, controlling line wrapping, `TruncateMode`, multi-line balancing (`Balance`/`Pretty`), first-line `Indent`, and inline `text.Span` overrides.
::

::param-field
+++
name = "ui.SelectableOpts"
lang = "go"
type = 'struct { SelectionColor Color; OnCopy func(selected string); WriteClipboard func(string) }'
+++
Enables pointer drag selection and copy shortcuts on `Text`/`RichText` nodes via `Handle.Selectable(opts...)`, with custom highlight tint and copy/clipboard hooks.
::

```go [ui_text.go]
// Aliases to gfx/text (prefer ui.TextStyle in ui code to avoid importing gfx/text):
type TextStyle = text.Style // alias for gfx/text.Style
type TextAlign = text.Align // TextAlignStart, TextAlignCenter, TextAlignEnd, TextAlignLeft, TextAlignRight
type DecorationPattern = text.DecorationPattern // DecoSolid, DecoDotted, DecoDashed, DecoWavy, DecoDouble

type TruncateMode uint8 // TruncateNone, TruncateEnd, TruncateMiddle, TruncateStart
type TextOpts struct {
	MaxLines int; Ellipsis string; Truncate TruncateMode; NoWrap, NoBreakWords bool
	Align TextAlign; Justify, Balance, Pretty bool; Indent float32; Spans []text.Span
}
type TextSpan struct {
	Text string; Color, Bg Color; Font string; FontSize, LetterSpacing float32
	Weight int; Italic, Underline, Strikethrough bool; OnClick func(*InputEvent)
}
type TextColorSpan struct { Start, End int; Color Color }
type SelectableOpts struct { SelectionColor Color; OnCopy func(selected string); WriteClipboard func(string) }
// Handle Text methods: TextStyle(TextStyle), UpdateTextStyle(func(*TextStyle)), FontSize(float32),
// Weight(int), TextAlign(TextAlign), TextOpts(TextOpts), NoWrap(), Ellipsis(), MaxLines(int),
// Truncate(TruncateMode), Selectable(...SelectableOpts)
```

### Input, Focus, Shortcuts, DnD, IME & Accessibility

::param-field
+++
name = "ui.OnWindowShortcut"
lang = "go"
type = 'func(c *Ctx, key input.Key, mods input.Modifiers, fn func(), opts ...ShortcutOpts)'
+++
Registers a scope-bound window-level keyboard shortcut. Suppressed while a text input holds focus unless `ShortcutOpts.AllowInTextInput` is `true`, and blocked behind modal portals unless `ModalExempt` is `true`.
::

::param-field
+++
name = "ui.FocusNode"
lang = "go"
type = 'struct { TabIndex int; Disabled, Trap, RestoreFocus, CaptureShortcuts bool; OnFocus func(bool); OnBlur func() }'
+++
Configures keyboard focus participation on an element via `Handle.FocusNode(...)`: tab order, focus trapping for dialogs/sheets, automatic focus restoration on unmount, and focus/blur callbacks (`OnFocus(visible bool)`).
::

::param-field
+++
name = "ui.TextInputOpts"
lang = "go"
type = 'struct { Client input.TextInputClient; Purpose input.TextInputPurpose; NoInputMethod, CaretInWindow bool }'
+++
Connects an editable element to the OS IME / text-input protocol via `Handle.TextInput(...)`, providing marked-text composition, caret rectangle reporting, and keyboard/input purpose hints.
::

::param-field
+++
name = "ui.Access"
lang = "go"
type = 'struct { Role input.AccessRole; Label, Value, Placeholder, Description, TestID string; States input.AccessStates; Actions input.AccessActions; ... }'
+++
Declares WAI-ARIA semantics on a node via `Handle.Access(...)`, including role, label/value/description, states, range/table/tree metadata, `Controls`/`DescribedBy`/`ErrorMessage` ref relations, and `OnAction` handler for assistive technologies and `ui/uitest`.
::

```go [ui_input_focus_a11y.go]
type EventKind uint8   // EventPointerMove/Down/Up/Cancel/Leave/Scroll/LookUp, EventKeyDown/Up,
                       // EventTextInput, EventCommand, EventCommandEnabled
type EventPhase uint8  // PhaseCapture, PhaseTarget, PhaseBubble
type HoverSource uint8 // HoverPointer, HoverLayout

type InputEvent struct {
	Phase EventPhase; Target, Current NodeKey; Kind EventKind
	LocalX, LocalY, WindowX, WindowY, DX, DY float32
	Button, Clicks int; Buttons uint8; Pointer input.PointerKind
	Key, PhysicalKey input.Key; Code input.KeyCode; Mods input.Modifiers
	Repeat, Precise, Momentum bool; Text string
	ScrollPhase input.ScrollPhase; Timestamp time.Duration; HoverSource HoverSource
}
// *InputEvent methods: StopPropagation(); PreventDefault(); Handled() bool; SetCapture(); ReleaseCapture()

type Input struct {
	OnCapture, OnPointerDown, OnPointerMove, OnPointerUp, OnPointerCancel func(*InputEvent)
	OnClick, OnScroll, OnPointerLookUp, OnKeyDown, OnKeyUp func(*InputEvent)
	OnTextInput, OnCommand, OnCommandEnabled func(*InputEvent)
	OnPointerHover, OnLayoutHover func(entered bool, ev *InputEvent)
	HitSlop Edge; Opaque, PassThrough, PreserveFocus bool; CustomHit func(localX, localY float32) bool
}

type ShortcutOpts struct { AllowInTextInput, ModalExempt bool }
func OnWindowShortcut(c *Ctx, key input.Key, mods input.Modifiers, fn func(), opts ...ShortcutOpts)
type FocusNode struct { TabIndex int; Disabled, Trap, RestoreFocus, CaptureShortcuts bool; OnFocus func(bool); OnBlur func() }
type FocusOpts struct { Quiet, PreventScroll bool }
type TextInputOpts struct { Client input.TextInputClient; Purpose input.TextInputPurpose; NoInputMethod, CaretInWindow bool }

type DragPayload struct { Data transfer.Data; Local any; Operations transfer.Operation; Preview image.Image; HotX, HotY int; Native bool }
type DragSource struct { Threshold float32; OnDragStart func(*InputEvent) (DragPayload, bool); OnDragEnd func(transfer.Result); Preview func(*Ctx) }
type DragState struct { Active bool; SourceKey NodeKey; WindowX, WindowY float32; Payload DragPayload; Effect transfer.Operation }
type DragEvent struct {
	LocalX, LocalY, WindowX, WindowY float32; Data transfer.Data; Local any
	Formats []transfer.Format; Files []string; Allowed, Effect transfer.Operation
} // HasFormat(transfer.Format) bool; Preferred(...transfer.Format) (transfer.Format, bool)
type DropTarget struct {
	AcceptFormats []transfer.Format; OnDragEnter func(*DragEvent)
	OnDragOver func(*DragEvent) transfer.Operation; OnDragLeave func(); OnDrop func(*DragEvent) bool
}

type Access struct {
	Role input.AccessRole; Label, Value, Placeholder, Description, TestID, KeyShortcuts, RoleDescription string
	States input.AccessStates; Actions input.AccessActions; Min, Max, Now, Step float64
	SelStart, SelEnd, Level, PosInSet, SetSize, RowCount, ColCount, RowIndex, ColIndex, RowSpan, ColSpan int
	TextRuns []input.AccessTextRun; LineBoxes []input.AccessLineBox
	Current input.AccessCurrent; AutoComplete input.AccessAutoComplete; HasPopup input.AccessPopup
	Controls, DescribedBy, ErrorMessage []*Ref; OnAction func(input.AccessActionKind, input.AccessActionEvent) bool
}
type AccessChild struct { Access Access; Bounds geom.RectF }
type AccessProvider interface {
	AccessChildCount() int; AccessChild(int) AccessChild
	AccessAction(int, input.AccessActionKind, input.AccessActionEvent) bool
}
type AccessFocusedProvider interface { AccessFocusedChild() (index int, ok bool) }

// Handle Input, Focus, DnD, IME & Access methods (all return Handle):
// Input: Input(Input), OnClick/OnPointerDown/OnKeyDown/OnOutsidePress(func(*InputEvent)),
//   OnHover(func(bool)), OnShortcut(input.Key, input.Modifiers, func(*InputEvent)),
//   Cursor(input.Cursor), HitSlop(Edge), Opaque(), PassThrough(), PassThroughSubtree(...bool), DragWindow(), Disabled(bool), SetInvalid(bool)
// Focus & IME: Focusable(), FocusNode(FocusNode), FocusTrap(), TabIndex(int), PreserveFocus(),
//   CaptureShortcuts(bool), OnFocus(func(bool)), OnBlur(func()), TextInput(TextInputOpts)
// DnD & A11y: DragSource(DragSource), DropTarget(DropTarget), Access(Access), AccessVirtual(AccessProvider),
//   AddControls(...*Ref), AddDescribedBy(...*Ref), AddErrorMessage(...*Ref)
```

### Drawing, Images, SVG, External Textures & Shaders

::param-field
+++
name = "ui.Canvas"
lang = "go"
type = 'struct (2D immediate-mode draw surface passed to Draw / DrawOver)'
+++
Paint-time 2D vector, text, image, SVG, texture, and shader drawing API valid only during `ui.Draw` or `Handle.DrawOver` callbacks. Supports clip, opacity, blend-layer, and affine transform stacks (`Push*`/`Pop*`) plus `Scale()` and `Now()`.
::

::param-field
+++
name = "ui.ShaderOpts"
lang = "go"
type = 'struct { Width, Height, Radius, BackdropBlur float32; Radii [4]float32; Tint Color; Uniforms [3][4]float32; Tex0, Tex1, Tex2, Tex3 gpu.TextureHandle; FilterNearest bool; Alt string }'
+++
Parameters for `ui.Shader` and `Canvas.DrawShader`, supplying explicit dimensions, corner radii, backdrop blur, tint, 3×4 float uniforms, and up to 4 external texture bindings.
::

::param-field
+++
name = "ui.TextureOpts"
lang = "go"
type = 'struct { Fit ImageFit; Tint Color; Radius, Width, Height float32; FilterNearest bool; Alt string }'
+++
Presentation options for external GPU textures rendered via `ui.Texture`, including `ImageFit`, rounding `Radius`, `Tint`, and nearest-neighbor sampling (`FilterNearest`).
::

```go [ui_drawing_shaders.go]
type ImageFit uint8 // ImageFitContain, ImageFitCover, ImageFitFill, ImageFitNone, ImageFitScaleDown
type ImageOpts struct { Fit ImageFit; Tint Color; Radius, Width, Height float32; Alt string }
type AsyncImageOpts struct {
	Fit ImageFit; Tint Color; Radius, Width, Height float32; Alt string
	Placeholder func(*Ctx) Handle; Error func(*Ctx, error) Handle
}
type TextureOpts struct { Fit ImageFit; Tint Color; Radius, Width, Height float32; FilterNearest bool; Alt string }
type SVGOpts struct { Width, Height float32; CurrentColor, Tint Color; Dark bool; Fit svg.FitMode; Alt, TestID string }
type ShaderOpts struct {
	Width, Height, Radius, BackdropBlur float32; Radii [4]float32
	Tint Color; Uniforms [3][4]float32; Tex0, Tex1, Tex2, Tex3 gpu.TextureHandle; FilterNearest bool; Alt string
}

// Handle Drawing methods: Draw(func(*Canvas, geom.RectF)), DrawOver(func(*Canvas, geom.RectF))
// *Canvas method set (valid only inside Draw / DrawOver):
type Canvas interface { // (concrete *Canvas)
	FillRect(r geom.RectF, col Color); FillRoundedRect(r geom.RectF, radii [4]float32, col Color)
	FillBrush(r geom.RectF, radii [4]float32, br Brush); FillCircle(cx, cy, radius float32, col Color)
	Border(r geom.RectF, radii [4]float32, width float32, col Color)
	Shadow(r geom.RectF, radii [4]float32, sh Shadow); Line(p0, p1 [2]float32, width float32, col Color)
	FillPath(p svg.Path, rule svg.FillRule, col Color); FillPathBrush(p svg.Path, rule svg.FillRule, br Brush)
	StrokePath(p svg.Path, st svg.StrokeStyle, col Color); PunchHole(dst geom.RectF, radii [4]float32)
	DrawText(x, y float32, layout *text.Layout, col Color)
	DrawTextColored(x, y float32, layout *text.Layout, defaultCol Color, spans []TextColorSpan)
	DrawImage(dst geom.RectF, img gpu.ImageHandle, uv geom.RectF, tint Color, radius float32)
	DrawTexture(dst geom.RectF, tex gpu.TextureHandle, uv geom.RectF, tint Color, radius float32, filterNearest bool)
	DrawSVG(doc *svg.Doc, dst geom.RectF, opts ...svg.DrawOptions)
	DrawShader(dst geom.RectF, shader gpu.ShaderSource, opts ...ShaderOpts)
	PushClip(r geom.RectF); PushRoundedClip(r geom.RectF, radii [4]float32); PopClip()
	PushOpacity(opacity float32); PopOpacity(); PushLayer(opacity float32, blend BlendMode); PopLayer()
	PushTransform(m geom.Transform2D); PushTranslate(dx, dy float32); PushScale(sx, sy float32)
	PushRotate(rad float32); PopTransform(); Scale() float32; Now() time.Duration
}
```

### Motion, Presence, FLIP, Scroll, Pan & Flyouts

::param-field
+++
name = "ui.Spring"
lang = "go"
type = 'func(c *Ctx, target float32, spec SpringSpec, from ...float32) Float'
+++
Creates a scope-bound spring-driven L1 `ChannelBank` `Float` targeting `target`. Bind it directly to `Handle.Bind*` (`BindOpacity`, `BindTranslate`, `BindScale`, `BindSize`, etc.) for 120+ Hz GPU animation with zero Go UI rebuilds.
::

::param-field
+++
name = "ui.Transition"
lang = "go"
type = 'func(c *Ctx, target float32, spec TransitionSpec, from ...float32) Float'
+++
Creates a duration/bezier-eased L1 `ChannelBank` `Float` targeting `target` with proportional reverse timing and zero Go UI rebuilds when bound via `Handle.Bind*`.
::

::param-field
+++
name = "ui.Tween"
lang = "go"
type = 'func(c *Ctx, active bool, from, to float32, spec motion.TweenSpec, resetKey uint64) Float'
+++
Drives a repeating, reversing, or ambient-paced L1 `Float` tween between `from` and `to` while `active` is `true`; changing `resetKey` restarts the tween from `from`.
::

::param-field
+++
name = "ui.Pulse"
lang = "go"
type = 'func(c *Ctx, opts PulseOpts) Float'
+++
Convenience oscillating `Float` channel (`From` ↔ `To` over `Period`) with optional `Cadence` / `MaxFPS` ambient pacing for skeletons, spinners, and breathing indicators.
::

::param-field
+++
name = "ui.AnimateFloat"
lang = "go"
type = 'func(c *Ctx, target float32, spec SpringSpec, from ...float32) float32'
+++
Advances a spring toward `target` and returns its current Go `float32` value each frame for layout or custom `Canvas` code that cannot bind an L1 `Float` directly.
::

::param-field
+++
name = "ui.Group + ui.GroupHover"
lang = "go"
type = 'func(c *Ctx, fn func(*Ctx), spec ...SpringSpec) Handle'
+++
Exposes a shared hover `ui.Float`{.ts-type} (`ui.GroupHover(c)`) to descendants driven on L1 `ChannelBank` without rebuilding Go scopes on pointer enter/leave.
::

::param-field
+++
name = "ui.ScrollState"
lang = "go"
type = 'func NewScrollState() *ScrollState / func UseScrollState(c *Ctx) *ScrollState'
+++
Goroutine-safe scroll controller shared between `Handle.Scroll(ScrollOpts{State: s})` and `ui.Viewport`. Exposes reactive L1 `OffsetX`/`OffsetY`/`ProgressX`/`ProgressY` `Float` channels, programmatic `ScrollTo`/`ScrollBy`/`AnimateTo`, and `Dispose()`.
::

::param-field
+++
name = "ui.PanOpts"
lang = "go"
type = 'struct { Button int; Slop float32; Disabled bool; Cursor, DragCursor input.Cursor; OnPan func(*PanEvent); OnClick func(*InputEvent); OnHover func(bool) }'
+++
Pointer pan-gesture configuration attached via `Handle.OnPan(...)` with configurable drag `Slop`, velocity tracking (`PanEvent.VelX`/`VelY`), click disambiguation (`OnClick`), and active drag cursor.
::

::param-field
+++
name = "ui.FlyoutSpec"
lang = "go"
type = 'struct { Parent *Flyout; Anchor geom.RectF; Placement etch.Placement; Gap int; Material, FadeIn bool; Radius float32; NoFocus, Popover, NoShadow bool; MinWidth, MinHeight, MaxWidth, MaxHeight int }'
+++
Declarative flyout window specification passed to `View.OpenFlyout` / `Ctx.OpenFlyout` for OS-backed popovers, submenus, and cascades that escape parent window bounds.
::

```go [ui_motion_scroll_flyouts.go]
type SpringSpec = motion.SpringSpec; type TransitionSpec = motion.TransitionSpec
func SpringSnappy() SpringSpec; func SpringBouncy() SpringSpec; func SpringCritical() SpringSpec; func SpringGentle() SpringSpec
func TransitionDefault() TransitionSpec; func TransitionInstant() TransitionSpec
func EaseStandard() [4]float32; func EaseOutCubic() [4]float32; func EaseInOut() [4]float32

type Float struct { /* unexported */ }
func ConstFloat(v float32) Float; func StateFloat(c *Ctx, st *State[float32]) Float; func GroupHover(c *Ctx) Float
func Spring(c *Ctx, target float32, spec SpringSpec, from ...float32) Float
func Transition(c *Ctx, target float32, spec TransitionSpec, from ...float32) Float
func Tween(c *Ctx, active bool, from, to float32, spec motion.TweenSpec, resetKey uint64) Float
func Pulse(c *Ctx, opts PulseOpts) Float
func Add(c *Ctx, a, b Float) Float; func Mul(c *Ctx, a, b Float) Float; func Div(c *Ctx, a, b Float) Float; func Recip(c *Ctx, f Float) Float
func Lerp(c *Ctx, a, b float32, t Float) Float
func OnSettle(c *Ctx, f Float, fn func())
// Float methods: Add(c, d), Mul(c, k), Div(c, d), Clamp(c, lo, hi), Remap(c, inMin, inMax, outMin, outMax), Smoothstep(c, e0, e1), Active(c) bool, Value() float32
func AnimateFloat(c *Ctx, target float32, spec SpringSpec, from ...float32) float32

type SpringState struct { /* unexported; goroutine-safe */ }
func NewSpringState(initial float32, spec SpringSpec) *SpringState
func UseSpringState(c *Ctx, initial float32, spec SpringSpec) *SpringState
// *SpringState methods: Float(*Ctx) Float; AnimateTo(float32, ...SpringSpec); Set(float32); Value() float32; Target() float32; Dispose()

type PulseOpts struct { From, To float32; Period, Delay time.Duration; Cadence motion.Cadence; MaxFPS float32; Active bool; ResetKey uint64 }
type PresenceSpec struct { Enter, Exit SpringSpec; EnterTransition, ExitTransition *TransitionSpec; KeepMounted, SkipInitialEnter bool }
func PresenceSpecFromTransition(spec TransitionSpec) PresenceSpec
type PresenceState struct { Progress Float; Entering, Exiting, Closed bool }
type LayoutTransitionOpts struct { Key uint64; Position, Size bool; Spring SpringSpec }

type ScrollAxes uint8 // ScrollNone, ScrollVertical, ScrollHorizontal, ScrollBoth
type ScrollIntoOpts struct { Margin Edge; Animate bool; Spring SpringSpec }
type ScrollOpts struct {
	State *ScrollState; Axes ScrollAxes; Friction, BounceStiffness, BounceDamping float64; Spring SpringSpec
	OverscrollResist, OverscrollLimit float64; SnapIntervalX, SnapIntervalY float32
	SnapPointsX, SnapPointsY []float32; OnOffset func(x, y float32)
}
type ScrollState struct { /* unexported; goroutine-safe */ }
func NewScrollState() *ScrollState; func UseScrollState(c *Ctx) *ScrollState
// *ScrollState methods: Offset() (x, y float32); OffsetX/Y(*Ctx) Float; ProgressX/Y(*Ctx) Float;
// ViewportSize() (w, h float32); ContentSize() (w, h float32); ScrollTo(x, y float32); ScrollBy(dx, dy float32);
// AnimateTo(x, y float32, opts ...SpringSpec); ApplyScroll(dx, dy float32, phase input.ScrollPhase, precise bool); Dispose()

type PanPhase uint8 // PanStart, PanMove, PanEnd, PanCancel
type PanEvent struct {
	Phase PanPhase; WindowX, WindowY, StartX, StartY, DX, DY, StepX, StepY, VelX, VelY float32
	Button int; Mods input.Modifiers; Timestamp time.Duration
}
type PanOpts struct { Button int; Slop float32; Disabled bool; Cursor, DragCursor input.Cursor; OnPan func(*PanEvent); OnClick func(*InputEvent); OnHover func(bool) }

type Placement = etch.Placement
type FlyoutSpec struct {
	Parent *Flyout; Anchor geom.RectF; Placement etch.Placement; Gap int; Material, FadeIn bool
	Radius float32; NoFocus, Popover, NoShadow bool; MinWidth, MinHeight, MaxWidth, MaxHeight int
}
type Flyout struct { /* unexported */ } // Show(focus bool); Focus(); Close(); Invalidate(); SetAnchor(geom.RectF); OnClose(func()) func()

// Handle Motion, Scroll & Pan methods (return Handle unless noted):
// BindOpacity(Float), BindRadius(Float), BindBorderWidth(Float), BindBorderOpacity(Float),
// BindTranslate(x, y Float), BindTranslateX/Y(Float), BindScale(Float),
// BindScaleX/Y(Float), BindRotate(Float), BindWidth/Height(Float),
// BindSize(w, h Float), HoverFloat(...SpringSpec) Float, LayoutTransition(LayoutTransitionOpts),
// Scroll(...ScrollOpts), OnPan(PanOpts)
```

### Dev & Diagnostics (`DevView`)

::param-field
+++
name = "ui.DevView"
lang = "go"
type = 'func (v *View) Dev() DevView'
+++
Inspection and diagnostics facade returned by `View.Dev()`. Provides live node tree snapshots (`TreeSnapshot`), hit-test picking (`Pick`), render/a11y parity auditing (`AuditParity`), warning collection (`Diagnostics`, `SetDiagnostics`), and callsite capture (`SetCallsites`).
::

```go [ui_dev_view.go]
type DevWarning struct { Kind, Severity, Key, Message, Suggestion string; NodeID NodeID; ScopeID uint32; Callsite string }
type DevDiagnostics struct { Warnings []DevWarning; ScopeRebuilds uint64 }
type DevNodeInfo struct {
	ID, Parent NodeID; Key uint64; Kind string; Bounds, ScreenBounds, VisibleRect geom.RectF
	Portal bool; ScopeID uint32; SegmentID uint64; TransformIdx uint16; LayerID uint32
	Focused, Hovered, Pressed, Disabled, Visible, Deferred, OverrideActive bool
	Text, TestID string; Role input.AccessRole; RoleName, Label, Value string
	States input.AccessStates; Actions input.AccessActions; Pad, Border [4]float32; Gap float32
	FlexDir, MainAlign, CrossAlign, Clip string; HasBg bool; BgHex string; Radius [4]float32; Opacity float32
	ScrollX, ScrollY, ContentW, ContentH float32; ChildCount int; RebuildCount uint64; ActiveTasks int; Callsite string
}
type DevView struct { /* unexported */ }
// DevView methods: TreeSnapshot() []DevNodeInfo; Pick(x, y float32) (NodeID, bool);
// AuditParity(maxDelta float64) error; Diagnostics() DevDiagnostics; SetDiagnostics(bool); ClearDiagnostics();
// SetCallsites(bool); CallsitesEnabled() bool; ClearNodeOverride(NodeID); ClearAllOverrides(); ClearTaskHistory()
```

---

## See Also

- [API Reference Hub & Conventions](./index.md) · [Package Map & Import Rules](./packages.md)
- [Motion & UITest API Reference](./motion-and-testing-api.md) — `motion` and `ui/uitest`
- [Kit API Reference](./kit-api.md) · [Graphics, System, Native & i18n API Reference](./gfx-sys-native-api.md)
- [Core App & UI Guides](../guides/core/index.md) · [Motion & L3 Kit](../guides/motion-and-kit/index.md) · [Testing with `ui/uitest`](../guides/tooling-and-testing/testing-with-uitest.md)
