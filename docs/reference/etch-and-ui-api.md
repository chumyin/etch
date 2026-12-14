[Etch Docs](../README.md) › [API Reference](./README.md)

# Core & UI API Reference

Symbol reference for [`github.com/ekesti/etch`](#package-etch) and [`github.com/ekesti/etch/ui`](#package-ui).
For `motion` and `ui/uitest`, see [Motion & UITest API Reference](motion-and-testing-api.md). Guides: [Core App & UI](../core/README.md), [Motion & Kit](../motion-and-kit/README.md).

## Section & Symbol Quick Index

| Section | Key Symbols |
| --- | --- |
| [`etch` Top-Level](#constants-errors-singletons--top-level-functions) | `App`, `Screen`, `RunOnMain`, `NewWindow`, `NewFlyout`, `Windows`, `ErrUnsupported`, `ErrWindowClosed` |
| [`etch.Application`](#application-etchapp) | `Run`, `Quit`, `Exit`, `Relaunch`, `WhenReady`, `OnReady`, `OnBeforeQuit`, `OnWillQuit`, `OnQuit`, `OnMemoryWarning` |
| [`etch.Window`](#window-windowoptions-content--windowstate) | `WindowOptions`, `TitleBarStyle`, `Vibrancy`, `WindowState`, `Window` (`Update`, `Invalidate`, `SetBounds`, `OnClose`) |
| [`etch` Flyouts & Screens](#flyouts-newflyout-flyoutoptions-placement) | `FlyoutOptions`, `Placement`, `TrayAnchor`, `ScreenModule`, `Display`, `Point`, `Size`, `Rectangle` |
| [`ui` View, Ctx & Scopes](#view-ctx-scopes-identity--lifecycle) | `New`, `View`, `Ctx`, `Scope`, `Boundary`, `Key`, `For`, `Use`, `Task`, `After`, `Every`, `Ref`, `NodeAnchor` |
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

Import path: `github.com/ekesti/etch` · Guides: [App & Windows](../core/app-and-windows.md), [Flyouts & Portals](../core/flyouts-and-portals.md)

### Constants, Errors, Singletons & Top-Level Functions

```go
const Version = version.Version
var ErrLoopStopped, ErrUnsupported, ErrWindowClosed error // match with errors.Is
var App *Application; var Screen *ScreenModule

func RunOnMain(fn func()) // sync main-thread execution; dropped after quit
func NewWindow(opts WindowOptions) (*Window, error) // native window once App is ready
func NewFlyout(opts FlyoutOptions) (*Window, error) // frameless anchored flyout window
func FocusedWindow() *Window; func WindowByID(id int) *Window; func Windows() []*Window
```

### `Application` (`etch.App`)

```go
type AboutPanelOptions struct { ApplicationName, ApplicationVersion, Version, Copyright, Credits string }
type Preventable struct { /* unexported */ } // PreventDefault(); DefaultPrevented() bool
type QuitEvent struct {
	Preventable
	SessionEnding bool // OS logout/shutdown; cannot be canceled
	Reloading     bool // true during `etch dev` hot-reload swap
}

// *Application method set (accessed via etch.App):
type Application interface { // (concrete *Application)
	Run() error // starts OS event loop on main(); blocks until quit
	Quit() // graceful cancelable quit (runs quit hooks)
	Exit(code int) // immediate exit; skips quit hooks & WaitTasks
	Relaunch(args ...string) // quits and spawns a fresh instance
	IsReady() bool; WhenReady(fn func()); IsPackaged() bool
	Name() string; SetName(name string); Version() string; SetVersion(v string)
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

```go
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

```go
type TrayAnchor struct { /* unexported */ } // returned by shell.Tray.Anchor
type Placement string // Placement{Bottom,Top,Right,Left}{Start,"",End}
type FlyoutOptions struct {
	Parent *Window; Tray *TrayAnchor; Anchor Rectangle; Placement Placement
	Gap, Width, Height int; FitContent bool; MinWidth, MinHeight, MaxWidth, MaxHeight int
	Focusable, Hidden, Shadow, Popover bool; Vibrancy Vibrancy; CornerRadius int; FadeIn bool; Content Content
}
```

### Screens & Geometry (`ScreenModule`, `Display`)

```go
type Point struct{ X, Y int }; type Size struct{ Width, Height int }
type Rectangle struct{ X, Y, Width, Height int }
type Display struct { ID int64; Label string; Bounds, WorkArea Rectangle; ScaleFactor float64; Rotation int; Internal, Primary bool }
// *ScreenModule methods (etch.Screen): Displays() []Display; PrimaryDisplay() Display;
// DisplayNearestPoint(Point) Display; DisplayMatching(Rectangle) Display;
// CursorScreenPoint() Point; OnDisplaysChanged(func()) (off func())
```

---

## Package `ui`

Import path: `github.com/ekesti/etch/ui` · Guides: [Core App & UI](../core/README.md), [Motion](../motion-and-kit/motion.md), [Canvas & Shaders](../graphics-and-shaders/README.md)

### View, Ctx, Scopes, Identity & Lifecycle

```go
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
func (c *Ctx) Env() Env // root-scope only; push to child Scopes via Provide
func (c *Ctx) Scale() float32 // subscribes active Scope
func (c *Ctx) TextScale() float32 // root-scope only
func (c *Ctx) HighContrast() bool // root-scope only
func (c *Ctx) Viewport() geom.RectF // subscribes active Scope
func (c *Ctx) Now() time.Duration
func (c *Ctx) WindowFocused() bool
func (c *Ctx) RequestFrame()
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
// *Ctx also mirrors *View's GPU/image methods (UploadImage*, DeleteImage, Register/Update/DeleteMaterial,
// Register/Update/DeleteTexture, UseShader) with identical signatures.

// Scopes, Keys, Slots, Tasks & Timers:
type ForVirtualizeMode uint8 // ForVirtualizeAuto, ForVirtualizeAlways, ForVirtualizeNever
type ForOpts struct { EstimatedExtent, UniformExtent float32; Virtualize ForVirtualizeMode }
func Scope(c *Ctx, fn func(*Ctx)); func ScopeWhen(c *Ctx, dirty bool, fn func(*Ctx))
func Boundary(c *Ctx, fn func(*Ctx)); func Key[K comparable](c *Ctx, k K, fn func())
func For[T any, K comparable](c *Ctx, items []T, keyFn func(T) K, render func(*Ctx, T))
func ForUniform[T any, K comparable](c *Ctx, items []T, itemHeight float32, keyFn func(T) K, render func(*Ctx, T))
func ForWithOpts[T any, K comparable](c *Ctx, items []T, opts ForOpts, keyFn func(T) K, render func(*Ctx, T))
func Use[T any](c *Ctx, init func() T) T // auto-calls Dispose() or Close() on unmount
func Task[K comparable](c *Ctx, key K, fn func(ctx context.Context))
func After(c *Ctx, active bool, delay time.Duration, onDone func())
func AfterKeyed(c *Ctx, active bool, key uint64, delay time.Duration, onDone func())
func Every(c *Ctx, active bool, interval time.Duration, onTick func())

// *Ref (ONLY RequestDraw is goroutine-safe; all other methods are UI-thread-only):
func NewRef() *Ref; func UseRef(c *Ctx) *Ref
// *Ref methods: Key() NodeKey; Bounds() (geom.RectF, bool); Focus(opts ...FocusOpts); Blur();
// IsFocused() bool; IsFocusVisible() bool; FocusWithin() bool; ScrollIntoView(opts ...ScrollIntoOpts);
// RequestDraw() // goroutine-safe
type NodeAnchor struct { OnUnmount func(); Bounds, VisibleRect geom.RectF; Scale float32; Visible bool }
```

### Reactive State & Context Cascade

```go
type State[T any] struct { /* unexported */ }
func NewState[T any](initial T) *State[T]; func UseState[T any](c *Ctx, initial T) *State[T]
// *State[T] methods: Get(c *Ctx) T (UI thread; subscribes scope); Peek() T; Set(v T);
// Update(fn func(*T)) (holds lock — never re-enter same State); Touch() (all goroutine-safe except Get)

type ContextKey[T any] struct { /* unexported */ }
func NewContext[T any](fallback T) ContextKey[T]; func (k ContextKey[T]) Get(c *Ctx) T
func Provide[T any](c *Ctx, key ContextKey[T], val T, body func())
func ProvideState[T any](c *Ctx, key ContextKey[T], st *State[T], body func())
func Read[T any](c *Ctx, key ContextKey[T]) T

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

```go
func Box(c *Ctx) Handle; func Row(c *Ctx) Handle; func Col(c *Ctx) Handle
func Wrap(c *Ctx) Handle; func ZStack(c *Ctx) Handle; func Grid(c *Ctx) Handle; func Spacer(c *Ctx) Handle
func Custom(c *Ctx, l CustomLayout) Handle
func Group(c *Ctx, fn func(*Ctx)) Handle; func GroupWith(c *Ctx, spec SpringSpec, fn func(*Ctx)) Handle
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

```go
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
//   MaxSize(w, h Size), MaxW(Size), MaxH(Size), Aspect(float32),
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

```go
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
type BorderPosition uint8 // BorderInside, BorderCenter, BorderOutside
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

```go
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

```go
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
//   Cursor(input.Cursor), HitSlop(Edge), Opaque(), PassThrough(), DragWindow(), Disabled(bool), SetInvalid(bool)
// Focus & IME: Focusable(), FocusNode(FocusNode), FocusTrap(), TabIndex(int), PreserveFocus(),
//   CaptureShortcuts(bool), OnFocus(func(bool)), OnBlur(func()), TextInput(TextInputOpts)
// DnD & A11y: DragSource(DragSource), DropTarget(DropTarget), Access(Access), AccessVirtual(AccessProvider),
//   AddControls(...*Ref), AddDescribedBy(...*Ref), AddErrorMessage(...*Ref)
```

### Drawing, Images, SVG, External Textures & Shaders

```go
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

```go
type SpringSpec = motion.SpringSpec; type TransitionSpec = motion.TransitionSpec
func SpringSnappy() SpringSpec; func SpringBouncy() SpringSpec; func SpringCritical() SpringSpec; func SpringGentle() SpringSpec
func TransitionDefault() TransitionSpec; func TransitionInstant() TransitionSpec
func EaseStandard() [4]float32; func EaseOutCubic() [4]float32; func EaseInOut() [4]float32

type Float struct { /* unexported */ }
func ConstFloat(v float32) Float; func StateFloat(c *Ctx, st *State[float32]) Float; func GroupHover(c *Ctx) Float
func Spring(c *Ctx, target float32, spec SpringSpec) Float; func SpringFrom(c *Ctx, initial, target float32, spec SpringSpec) Float
func Transition(c *Ctx, target float32, spec TransitionSpec) Float; func TransitionFrom(c *Ctx, initial, target float32, spec TransitionSpec) Float
func Tween(c *Ctx, active bool, from, to float32, spec motion.TweenSpec, resetKey uint64) Float
func Pulse(c *Ctx, opts PulseOpts) Float
func Add(c *Ctx, a, b Float) Float; func Mul(c *Ctx, a, b Float) Float; func Lerp(c *Ctx, a, b float32, t Float) Float
func Clamp(c *Ctx, f Float, lo, hi float32) Float; func Smoothstep(c *Ctx, edge0, edge1 float32, f Float) Float
func OnSettle(c *Ctx, f Float, fn func())
// Float methods: Add(c, d), Mul(c, k), Clamp(c, lo, hi), Remap(c, inMin, inMax, outMin, outMax), Smoothstep(c, e0, e1), Value() float32
func AnimateFloat(c *Ctx, target float32, spec SpringSpec) float32
func AnimateFloatFrom(c *Ctx, initial, target float32, spec SpringSpec) float32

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
// BindOpacity(Float), BindTranslate(x, y Float), BindTranslateX/Y(Float), BindScale(Float),
// BindScaleX/Y(Float), BindScaleXY(sx, sy Float), BindRotate(Float), BindWidth/Height(Float),
// BindSize(w, h Float), HoverFloat(...SpringSpec) Float, LayoutTransition(LayoutTransitionOpts),
// Scroll(...ScrollOpts), OnPan(PanOpts)
```

### Dev & Diagnostics (`DevView`)

```go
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

- [API Reference Hub & Conventions](README.md) · [Package Map & Import Rules](packages.md)
- [Motion & UITest API Reference](motion-and-testing-api.md) — `motion` and `ui/uitest`
- [Kit API Reference](kit-api.md) · [Graphics, System, Native & i18n API Reference](gfx-sys-native-api.md)
- [Core App & UI Guides](../core/README.md) · [Motion & L3 Kit](../motion-and-kit/README.md) · [Testing with `ui/uitest`](../tooling-and-testing/testing-with-uitest.md)
