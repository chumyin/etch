[Etch Docs](../README.md) › [API Reference](./README.md)

# Motion & UITest API Reference

Complete symbol reference for:
- [`github.com/ekesti/etch/motion`](#package-motion) — Pure-Go springs, tweens, transitions, and scroll physics
- [`github.com/ekesti/etch/ui/uitest`](#package-uiuitest) — Deterministic headless UI testing harness

> [!TIP]
> For guides and worked examples, see [Motion & Springs](../motion-and-kit/motion.md), [Presence & FLIP](../motion-and-kit/presence-and-flip.md), [Scroll & Pan](../motion-and-kit/scroll-and-pan.md), and [Testing with `ui/uitest`](../tooling-and-testing/testing-with-uitest.md).

## Section & Symbol Quick Index

| Section | Key Symbols |
| --- | --- |
| [`motion` Constants, Easing & Enums](#constants-easing--enums) | `AmbientFPS`, `EaseStandard`, `EaseInOut`, `EaseOutCubic`, `Cadence`, `CurveKind`, `RetargetMode` |
| [`motion` Springs](#springs) | `SpringSpec`, `SpringSnappy`/`Gentle`/`Bouncy`/`Critical`, `SpringState`, `NewSpringState` |
| [`motion` Transitions](#transitions) | `TransitionSpec`, `DefaultTransitionSpec`, `TransitionState`, `NewTransitionState` |
| [`motion` Tweens](#tweens) | `TweenSpec`, `TweenState` |
| [`motion` Scroll Physics](#scroll-physics) | `ScrollSpec`, `ScrollState` (`ApplyWheel`, `ApplyWheelEvent`, `AnimateTo`, `Step`) |
| [`ui/uitest` Setup & Environment](#setup-backends--environment) | `Backend`, `BackendFromGPU`, `TestViewOptions`, `NewTestView`, `EnvOverride`, `IdleStatus` |
| [`ui/uitest` `TestView` Methods](#testview-methods) | Lifecycle/clock, queries, pointer/scroll, keyboard/IME, env overrides, a11y, goldens, audits |
| [`ui/uitest` Flyouts & `Harness`](#flyouts-mockflyouthost--harness) | `MockFlyoutHost`, `MockFlyout`, `Harness` |
| [`ui/uitest` `Node`, `AccessNode`, `Event` & Goldens](#node-accessnode-event--goldenoptions) | `Node`, `AccessTree`, `AccessNode`, `EventKind`, `Event`, `EventOutcome`, `GoldenOptions`, `CompareGolden` |

---

## Package `motion`

Import path: `github.com/ekesti/etch/motion` · Guides: [Motion](../motion-and-kit/motion.md), [Scroll & Pan](../motion-and-kit/scroll-and-pan.md)

### Constants, Easing & Enums

```go
const AmbientFPS float32 = 30

func EaseStandard() [4]float32
func EaseInOut() [4]float32
func EaseOutCubic() [4]float32

type Cadence uint8
const (
	CadenceDefault Cadence = iota
	CadenceAmbient // paces ambient tracks at AmbientFPS (30 Hz)
)

type CurveKind uint8
const (
	CurveBezier CurveKind = iota
	CurveCosine // 0.5 - 0.5*cos(2*pi*u)
)

type RetargetMode uint8
const (
	RetargetPreserveVelocity RetargetMode = iota
	RetargetLateTurn
	RetargetResetVelocity
)
```

### Springs

```go
type SpringSpec struct {
	Stiffness, Damping, Mass       float64
	InitialVelocity, LateTurnRatio float64
	SettleEps, VelocityEps         float64
	RetargetMode                   RetargetMode
	Instant                        bool
}

func (s SpringSpec) ForDIP() SpringSpec
func SpringSnappy() SpringSpec
func SpringGentle() SpringSpec
func SpringBouncy() SpringSpec
func SpringCritical() SpringSpec

type SpringState struct { /* unexported */ }
func NewSpringState(initial float64, spec SpringSpec) SpringState
func (s *SpringState) Value() float64
func (s *SpringState) Target() float64
func (s *SpringState) Velocity() float64
func (s *SpringState) Active() bool
func (s *SpringState) Spec() SpringSpec
func (s *SpringState) OffsetValue(delta float64)
func (s *SpringState) SetTarget(target float64, spec SpringSpec)
func (s *SpringState) Snap(val float64)
func (s *SpringState) Step(dt time.Duration, reducedMotion bool) bool
```

### Transitions

```go
type TransitionSpec struct {
	Duration, Delay       time.Duration
	Bezier                [4]float32            // cubic-bezier [x1, y1, x2, y2]; zero = Linear
	Curve                 func(float32) float32 // optional normalized curve f(u in [0..1])
	Instant               bool
	NoProportionalReverse bool
}

func DefaultTransitionSpec() TransitionSpec

type TransitionState struct { /* unexported */ }
func NewTransitionState(initial float32) TransitionState
func (tr *TransitionState) Value() float32
func (tr *TransitionState) Target() float32
func (tr *TransitionState) Active() bool
func (tr *TransitionState) Spec() TransitionSpec
func (tr *TransitionState) Initialized() bool
func (tr *TransitionState) Snap(val float32)
func (tr *TransitionState) SetTarget(target float32, spec TransitionSpec)
func (tr *TransitionState) Step(dt time.Duration, reducedMotion bool) bool
```

### Tweens

```go
type TweenSpec struct {
	Duration, Delay  time.Duration
	Bezier           [4]float32
	Curve            func(float32) float32
	Repeat           int
	Reverse, Instant bool
	Cadence          Cadence
	MaxFPS           float32
	CurveKind        CurveKind
}

func (s TweenSpec) EffectiveFPS() float32

type TweenState struct { /* unexported */ }
func (t *TweenState) Value() float32
func (t *TweenState) Target() float32
func (t *TweenState) Active() bool
func (t *TweenState) Spec() TweenSpec
func (t *TweenState) Snap(val float32)
func (t *TweenState) Start(from, to float32, spec TweenSpec)
func (t *TweenState) IsAmbientPaced() bool
func (t *TweenState) Step(dt time.Duration, reducedMotion bool) bool
```

### Scroll Physics

```go
type ScrollSpec struct {
	MinOffset, MaxOffset, ViewportSize float32
	Friction                           float64 // discrete wheel approach rate (1/s, default 18.0)
	BounceStiffness, BounceDamping     float64 // overscroll/snap return spring (default 280/34)
	BounceMass                         float64 // return spring mass (default 1)
	BounceSettleEps, BounceVelEps      float64 // DIP settle tolerances (default 0.25/1.0)
	OverscrollResist, OverscrollLimit  float64 // rubber-band coeff (default 0.55) & max DIPs (0 = auto)
	SnapInterval                       float32
	SnapPoints                         []float32
}

type ScrollState struct { /* unexported */ }
func (s *ScrollState) Value() float32
func (s *ScrollState) Offset() float32
func (s *ScrollState) Target() float32
func (s *ScrollState) Velocity() float32
func (s *ScrollState) Spec() ScrollSpec
func (s *ScrollState) Bouncing() bool
func (s *ScrollState) WheelSmoothing() bool
func (s *ScrollState) Snap(offset float32)
func (s *ScrollState) Configure(spec ScrollSpec)
func (s *ScrollState) AnimateTo(target float32) bool
func (s *ScrollState) AnimateToSpec(target float32, spec SpringSpec) bool
func (s *ScrollState) ApplyWheel(delta float32, precise bool, phase input.ScrollPhase) bool
func (s *ScrollState) ApplyWheelEvent(delta float32, precise bool, phase, momentum input.ScrollPhase, now time.Duration) bool
func (s *ScrollState) Active() bool
func (s *ScrollState) Step(dt time.Duration, reducedMotion bool) bool
```

---

## Package `ui/uitest`

Import path: `github.com/ekesti/etch/ui/uitest` · Guide: [Testing with `ui/uitest`](../tooling-and-testing/testing-with-uitest.md)

### Setup, Backends & Environment

```go
type Backend string
const (
	BackendSoftware Backend = "software" // default deterministic CPU rasterizer
	BackendNoop     Backend = "noop"     // skips rasterization; fastest for logic/a11y tests
	BackendMetal    Backend = "metal"
	BackendVulkan   Backend = "vulkan"
	BackendD3D12    Backend = "d3d12"
)

func BackendFromGPU(kind gpu.BackendKind) Backend

type TestViewOptions struct {
	Width, Height      int
	Scale              float64
	Backend            Backend
	ReducedMotion      *bool
	RespectTextScale   *bool
	Context            context.Context
	DisableTasks       bool
	DisableDiagnostics bool
}

func NewTestView(root func(*ui.Ctx), opts TestViewOptions) (*TestView, error)

type EnvOverride struct {
	Dark, RightToLeft, HighContrast, ReduceMotion, Active, Focused, Occluded *bool
	TitleBar                                                                 *ui.TitleBar
	TextScale, Scale                                                         *float64
}

type IdleStatus struct {
	Idle              bool
	ActiveChannels    int
	ActiveHoverLeases int
	PendingScopes     int
	ActiveTasks       int
	ActiveTimers      int
}
```

### `TestView` Methods

```go
// Lifecycle, Clock & Async Tasks:
func (tv *TestView) Close()
func (tv *TestView) View() *ui.View
func (tv *TestView) Harness() *Harness
func (tv *TestView) Advance(dt time.Duration) time.Duration
func (tv *TestView) StepFrame(dt time.Duration) bool
func (tv *TestView) Settle(maxFrames ...int) int
func (tv *TestView) FramePending() bool
func (tv *TestView) IdleStatus() IdleStatus
func (tv *TestView) WaitFor(t testing.TB, timeout time.Duration, pred func() bool)
func (tv *TestView) WaitTasks(t testing.TB, timeout time.Duration)
func (tv *TestView) WaitTasksCtx(ctx context.Context) error

// Node Queries:
func (tv *TestView) FindByTestID(testID string) (Node, bool)
func (tv *TestView) FindAllByTestID(testID string) []Node
func (tv *TestView) MustFindByTestID(t testing.TB, testID string) Node
func (tv *TestView) FindByRole(role input.AccessRole, label string) (Node, bool)
func (tv *TestView) FindAllByRole(role input.AccessRole) []Node
func (tv *TestView) MustFindByRole(t testing.TB, role input.AccessRole, label string) Node
func (tv *TestView) FindByText(substr string) (Node, bool)
func (tv *TestView) FindAllByText(substr string) []Node
func (tv *TestView) MustFindByText(t testing.TB, substr string) Node
func (tv *TestView) FocusedNode() (Node, bool)

// Pointer, Scroll & Dictionary Lookup:
func (tv *TestView) MoveTo(x, y float64)
func (tv *TestView) Hover(n Node)
func (tv *TestView) Down(x, y float64, button ...int)
func (tv *TestView) Up(x, y float64, button ...int)
func (tv *TestView) Click(n Node)
func (tv *TestView) ClickAt(x, y float64)
func (tv *TestView) ClickTestID(t testing.TB, testID string)
func (tv *TestView) RightClick(n Node)
func (tv *TestView) RightClickAt(x, y float64)
func (tv *TestView) DoubleClick(n Node)
func (tv *TestView) DoubleClickAt(x, y float64)
func (tv *TestView) Drag(fromX, fromY, toX, toY float64)
func (tv *TestView) Scroll(x, y, dx, dy float64)
func (tv *TestView) LookUp(x, y float64)

// Keyboard, Focus & Text Input:
func (tv *TestView) KeyDown(key input.Key, mods ...input.Modifiers)
func (tv *TestView) KeyUp(key input.Key, mods ...input.Modifiers)
func (tv *TestView) PressKey(key input.Key, mods ...input.Modifiers)
func (tv *TestView) Tab(shift bool)
func (tv *TestView) TypeText(s string)
func (tv *TestView) TypeInto(t testing.TB, testID, s string)
func (tv *TestView) Focus(key ui.NodeKey)
func (tv *TestView) FocusTestID(t testing.TB, testID string)
func (tv *TestView) TextInputState() input.TextInputState

// Low-Level Events & Accessibility:
func (tv *TestView) SendEvent(ev Event) EventOutcome
func (tv *TestView) SetAccessibility(on bool)
func (tv *TestView) AccessTree() *AccessTree
func (tv *TestView) Announcements() []string
func (tv *TestView) Alerts() []string
func (tv *TestView) ClearAnnouncements()
func (tv *TestView) DispatchAccessAction(id uint64, action input.AccessActionKind) EventOutcome

// Environment, Viewport & Cursor:
func (tv *TestView) Resize(w, h int, scale float64)
func (tv *TestView) SetDark(dark bool)
func (tv *TestView) SetRTL(rtl bool)
func (tv *TestView) SetHighContrast(hc bool)
func (tv *TestView) SetTextScale(scale float64)
func (tv *TestView) OverrideEnv(ov EnvOverride)
func (tv *TestView) ResetEnvOverrides()
func (tv *TestView) Cursor() input.Cursor
func (tv *TestView) Definitions() []DefinitionRecord

// Flyouts, Screenshots, Goldens & Diagnostics:
func (tv *TestView) EnableFlyouts() *MockFlyoutHost
func (tv *TestView) Readback() (w, h int, rgba []byte)
func (tv *TestView) Screenshot() *image.NRGBA
func (tv *TestView) AssertGolden(t testing.TB, path string, maxDiff ...float64)
func (tv *TestView) AssertGoldenWithOpts(t testing.TB, path string, opts GoldenOptions)
func (tv *TestView) AuditParity(maxDelta float64) error
func (tv *TestView) AssertAuditParity(t testing.TB, maxDelta ...float64)
func (tv *TestView) DevWarnings() []ui.DevWarning
func (tv *TestView) AssertNoDevWarnings(t testing.TB)
```

### Flyouts (`MockFlyoutHost`) & `Harness`

```go
type MockFlyoutHost struct {
	Opened []*MockFlyout
}

type MockFlyout struct {
	Spec   ui.FlyoutSpec
	Parent *MockFlyout
	Width  float64
	Height float64
	Shown  bool
	Closed bool
}

func (f *MockFlyout) Show(focus bool)
func (f *MockFlyout) Focus()
func (f *MockFlyout) SetAnchor(a geom.RectF)
func (f *MockFlyout) Invalidate()
func (f *MockFlyout) Close()
func (f *MockFlyout) OnClose(fn func()) (off func())
func (f *MockFlyout) StepFrame()
func (f *MockFlyout) DispatchEvent(ev Event)
func (f *MockFlyout) AccessTree() *AccessTree

// Low-level surface harness returned by tv.Harness():
type Harness struct { /* unexported */ }
func (h *Harness) View() *ui.View
func (h *Harness) StepFrame(dt time.Duration) bool
func (h *Harness) Advance(dt time.Duration) time.Duration
func (h *Harness) Resize(w, height int, scale float64)
func (h *Harness) SendEvent(ev Event) EventOutcome
func (h *Harness) Readback() (w, height int, rgba []byte)
func (h *Harness) SetAccessibility(on bool)
func (h *Harness) AccessTree() (*AccessTree, bool)
func (h *Harness) Announcements() []string
func (h *Harness) Alerts() []string
func (h *Harness) ClearAnnouncements()
func (h *Harness) TextInputState() input.TextInputState
func (h *Harness) Cursor() input.Cursor
func (h *Harness) Definitions() []DefinitionRecord
func (h *Harness) FramePending() bool
func (h *Harness) Close()
```

### `Node`, `AccessNode`, `Event` & `GoldenOptions`

```go
type Node struct {
	ID      uint64
	Key     ui.NodeKey
	Role    input.AccessRole
	Label   string
	TestID  string
	Value   string
	Bounds  geom.RectF
	States  input.AccessStates
	Actions input.AccessActions
	Text    string
	Focused bool
}

func (n Node) Center() (x, y float64)
func (n Node) IsFocused() bool
func (n Node) IsDisabled() bool
func (n Node) IsSelected() bool
func (n Node) IsChecked() bool
func (n Node) IsExpanded() bool

type AccessTree struct {
	Nodes         []AccessNode
	Focus         uint64
	Announcements []string
	Alerts        []string
}

type AccessNode struct {
	ID              uint64
	Parent          int
	ParentID        uint64
	Role            input.AccessRole
	Label           string
	Value           string
	Placeholder     string
	Description     string
	TestID          string
	KeyShortcuts    string
	RoleDescription string
	Bounds          geom.RectF
	States          input.AccessStates
	Actions         input.AccessActions
	Min, Max        float64
	Now, Step       float64
	SelStart        int
	SelEnd          int
	TextRuns        []input.AccessTextRun
	LineBoxes       []input.AccessLineBox
	Level           int
	PosInSet        int
	SetSize         int
	RowCount        int
	ColCount        int
	RowIndex        int
	ColIndex        int
	RowSpan         int
	ColSpan         int
	Controls        []uint64
	DescribedBy     []uint64
	ErrorMessage    []uint64
	Current         input.AccessCurrent
	AutoComplete    input.AccessAutoComplete
	HasPopup        input.AccessPopup
}

type EventOutcome uint8
const (
	OutcomeIgnored EventOutcome = iota
	OutcomeHandled
	OutcomeTextInput
	OutcomeDeferred
)
func (o EventOutcome) Consumed() bool

type EventKind uint8
const (
	SurfaceFrame EventKind = iota
	SurfaceResize
	PointerMove
	PointerDown
	PointerUp
	PointerCancel
	PointerLeave
	PointerScroll
	PointerZoom
	KeyPressed
	KeyReleased
	ModifiersChanged
	RawKeyPressed
	RawKeyReleased
	TextInput
	TextComposition
	SurfaceFocus
	SurfaceBlur
	SurfaceCommand
	SurfaceCommandEnabled
	FileDragOver
	FileDragLeave
	FileDrop
	AccessibilityOn
	AccessibilityOff
	AccessAction
	SurfaceShown
	SurfaceHidden
	DataDragOver
	DataDragLeave
	DataDrop
	SurfaceRenew
	ViewPress
	ViewTabOut
	SurfaceLowMemory
	ViewKey
	TouchDown
	TouchMove
	TouchUp
	TouchCancel
	DragRegionAt
	PointerLookUp
)

type Event struct {
	Kind                EventKind
	X, Y                float64
	Button              int
	Buttons             uint8
	Clicks              int
	DX, DY              float64
	Precise             bool
	Momentum            bool
	Swipe               bool
	ScrollPhase         input.ScrollPhase
	Scale, Rotation     float64
	Pointer             input.PointerKind
	Pressure            float64
	Width, Height       float64
	Key                 input.Key
	PhysicalKey         input.Key
	Code                input.KeyCode
	Mods                input.Modifiers
	Repeat              bool
	Text                string
	Caret               int
	CompositionSelStart int
	CompositionSelEnd   int
	CompositionClauses  []input.CompositionClause
	Replace             bool
	From, To            int
	Files               []string
	ID                  uint64
	Action              input.AccessActionKind
	Canceled            bool
	Paced               bool
	Timestamp           time.Duration
	TargetPresent       time.Duration
	RefreshPeriod       time.Duration
}

type DefinitionFont struct {
	Family string
	Size   float64
	Weight int
	Italic bool
}

type DefinitionRecord struct {
	Text string
	X, Y float64
	Font DefinitionFont
}

type GoldenOptions struct {
	MaxDiff          float64
	ChannelTolerance uint8
}

func CompareGolden(got, want *image.NRGBA, opts GoldenOptions) (diffCount int, maxDelta uint8, firstX, firstY int)
```

---

## See Also

- [API Reference Hub & Conventions](README.md)
- [Package Map & Import Rules](packages.md)
- [Core & UI API Reference](etch-and-ui-api.md)
- [Kit API Reference](kit-api.md)
- [Graphics, System, Native & i18n API Reference](gfx-sys-native-api.md)
- [Motion & Springs](../motion-and-kit/motion.md) · [Presence & FLIP](../motion-and-kit/presence-and-flip.md) · [Testing with `ui/uitest`](../tooling-and-testing/testing-with-uitest.md)
