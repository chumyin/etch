+++
title = "Graphics, System, Native & i18n API Reference"
nav_title = "Graphics, Sys, Native & i18n"
description = "Complete symbol reference for gfx/{geom,gpu,svg,text}, all 11 sys/* packages, native/{macos,windows,linux}, and i18n localization."
badge = "gfx · sys · native"
+++

# Graphics, System, Native & i18n API Reference

Complete symbol reference for graphics (`gfx/*`), system services (`sys/*`), OS escape hatches (`native/*`), and localization (`i18n`) :badge[CGO_ENABLED=0]{variant="info"} :badge[19 Packages]{variant="accent"}. Guides: [Graphics & Shaders](../guides/graphics-and-shaders/index.md), [Platform & System](../guides/platform-and-system/index.md).

## Section & Symbol Quick Index

| Package | Section | Key Symbols |
| :--- | :--- | :--- |
| `gfx/geom` | [Package `gfx/geom`](#package-gfxgeom) | `Point`, `Size`, `Insets`, `RectF`, `Transform2D` |
| `gfx/gpu` | [Package `gfx/gpu`](#package-gfxgpu) | `ImageHandle`, `MaterialHandle`, `TextureHandle`, `ShaderAsset`, `MaterialDesc`, `ExternalTextureDesc` |
| `gfx/svg` | [Package `gfx/svg`](#package-gfxsvg) | `Doc`, `Parse`, `DrawOptions`, `Op`, `Path`, `PathBuilder`, `StrokeStyle`, `Paint`, `TextShaper` |
| `gfx/text` | [Package `gfx/text`](#package-gfxtext) | `System`, `Style`, `Span`, `Params`, `Layout`, `Line`, `Glyph`, `Source`, `DocLayout`, `Boundaries` |
| `sys/clipboard` | [Package `sys/clipboard`](#package-sysclipboard) | `Read`, `Write`, `ReadText`, `WriteText`, `Watch`, `Options`, `ErrChanged` |
| `sys/dialog` | [Package `sys/dialog`](#package-sysdialog) | `Open`, `Save`, `SaveCopy`, `Message`, `Error`, `FileFilter` |
| `sys/input` | [Package `sys/input`](#package-sysinput) | `Key`, `KeyCode`, `Modifiers`, `ModPrimary`, `Cursor`, `TextInputClient`, `AccessRole`, `AccessStates` |
| `sys/locale` | [Package `sys/locale`](#package-syslocale) | `Locale`, `IsRTL`, `Languages`, `CurrentRegion`, `SetLocale`, `OnLocaleChanged` |
| `sys/menu` | [Package `sys/menu`](#package-sysmenu) | `Menu`, `MenuItem`, `MenuRole`, `SetAppMenu`, `SetWindowMenu`, `PopupAt` |
| `sys/paths` | [Package `sys/paths`](#package-syspaths) | `Name` (`UserData`, `Cache`, `Logs`, `Resources`, ...), `Get`, `Set` |
| `sys/shell` | [Package `sys/shell`](#package-sysshell) | `OpenExternal`, `Tray`, `Notification`, `GlobalShortcut`, `Power`, `Network`, `Secrets` |
| `sys/spelling` | [Package `sys/spelling`](#package-sysspelling) | `Available`, `Check`, `Guesses`, `Correction`, `LearnWord`, `Predict` |
| `sys/theme` | [Package `sys/theme`](#package-systheme) | `Mode`, `IsDark`, `SetSource`, `Preferences`, `WindowButtons`, `OnUpdated` |
| `sys/transfer` | [Package `sys/transfer`](#package-systransfer) | `Format`, `Operation`, `Representation`, `Bytes`, `Lazy`, `Item`, `Data`, `DragOptions`, `Drop` |
| `sys/updater` | [Package `sys/updater`](#package-sysupdater) | `Default`, `New`, `Client`, `Options`, `Availability`, `CheckOptions`, `Update`, `Source` |
| `native/*` | [`macos`](#package-nativemacos) / [`windows`](#package-nativewindows) / [`linux`](#package-nativelinux) | `Dock`, `Vibrancy*`, `MetalDevice`, `CreateIOSurface*`, `JumpList`, `SetThumbBar`, `VulkanHandles` |
| `i18n` | [Package `i18n`](#package-i18n) | `Locale`, `T`, `Text`, `Plural`, `FormatInt`, `FormatNumber`, `FormatDate`, `FormatRelativeTime` |

---

## Graphics Packages (`gfx/*`)

### Package `gfx/geom`

Import path: `github.com/ekesti/etch/gfx/geom` :badge[Zero Module Deps]{variant="tip"} · Guide: [Canvas, Images & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)

::param-field
+++
name = "geom.RectF"
lang = "go"
type = 'struct { X, Y, W, H float64 }'
+++
Axis-aligned floating-point rectangle in logical DIPs with geometry helpers `Center`, `Contains`, `Empty`, `Inset`, `Intersect`, `Offset`, and `Union`.
::

::param-field
+++
name = "geom.Transform2D"
lang = "go"
type = 'type Transform2D [6]float32'
+++
2D affine matrix `[a, b, c, d, tx, ty]` constructed via `Identity`, `Translate`, `Scale`, and `Rotate`. Supports composition (`Mul`), inversion (`Invert`), point/rect mapping (`Apply`, `TransformRect`), and fast-path checks (`IsAxisAligned`, `IsUnitTranslation`).
::

```go [gfx_geom.go]
type Point struct{ X, Y float64 }; type Size struct{ W, H float64 }
type Insets struct{ Top, Right, Bottom, Left float64 }
type RectF struct{ X, Y, W, H float64 }
// RectF methods: Center() Point; Contains(x, y float64) bool; Empty() bool;
// Inset(Insets) RectF; Intersect(RectF) RectF; Offset(dx, dy float64) RectF; Union(RectF) RectF

// 2D affine matrix [a, b, c, d, tx, ty]: (x, y) -> (a*x + c*y + tx, b*x + d*y + ty)
type Transform2D [6]float32
func Identity() Transform2D; func Translate(tx, ty float32) Transform2D
func Scale(sx, sy float32) Transform2D; func Rotate(rad float32) Transform2D
// Transform2D methods: Apply(x, y float32) (float32, float32); Mul(Transform2D) Transform2D;
// Invert() (Transform2D, bool); IsAxisAligned() bool; IsUnitTranslation() bool; TransformRect(RectF) RectF
```

### Package `gfx/gpu`

Import path: `github.com/ekesti/etch/gfx/gpu` :badge[GPU Resources]{variant="accent"} · Guides: [WGSL Shaders](../guides/graphics-and-shaders/shaders-wgsl-aot.md), [External Textures](../guides/graphics-and-shaders/external-textures-gpu-io.md)

::param-field
+++
name = "gpu.NewCompiledShader"
lang = "go"
type = 'func(name string, hash uint64, blend MaterialBlendMode, expectsTextures int, readsBackdrop bool, payload CompiledPayload) ShaderAsset'
+++
Constructs an immutable AOT-compiled `ShaderAsset` bundling precompiled MSL/MTLLib, SPIR-V, and HLSL/DXBC payloads (typically emitted by `go tool etch shaders`).
::

::param-field
+++
name = "ShaderAsset.WithSoftware"
lang = "go"
type = 'func (a ShaderAsset) WithSoftware(fn func(CustomFragInput) [4]float32) ShaderAsset'
+++
Attaches a deterministic CPU software fallback fragment function for `uitest.BackendSoftware` and `go tool etch ctl screenshot`. Always pass a **package-level function** (never an inline closure) to avoid leaking global shader registry slots (hard cap `65,535`).
::

::param-field
+++
name = "gpu.MaterialDesc"
lang = "go"
type = 'struct { Name, EntryPoint string; BlendMode MaterialBlendMode; ExpectsTextures int; ReadsBackdrop bool; MSLSource string; MTLLib, SPIRV, DXIL []byte; HLSLSource string; SoftwareFrag func(CustomFragInput) [4]float32; OnRelease func() }'
+++
Runtime shader registration descriptor passed to `View.RegisterMaterial` / `View.UpdateMaterial`, supporting backend shader binaries/source, blend modes, backdrop sampling, and a CPU fallback.
::

::param-field
+++
name = "gpu.ExternalTextureDesc"
lang = "go"
type = 'struct { Kind ExternalHandleKind; Width, Height int; Format TextureFormat; ColorSpace YCbCrColorSpace; Range YCbCrRange; BackendHint BackendKind; ... }'
+++
Zero-copy external texture import descriptor passed to `View.RegisterTexture` / `View.UpdateTexture` for IOSurface, `MTLTexture`, Linux DMA-BUF, `VkImage`, DXGI shared handles, or CPU staging planes (`RGBA8`/`BGRA8`/`NV12`/`I420`).
::

::param-field
+++
name = "ExternalTextureDesc.HasKeyedMutex / KeyedMutexKey"
lang = "go"
type = 'bool / uint64'
+++
Forward-compatibility fields for D3D12 keyed-mutex synchronization; **unwired in Etch 1.0**.
::

```go [gfx_gpu.go]
const MaxCustomTextures = 4
type BackendKind uint8 // BackendSoftware, BackendMetal, BackendVulkan, BackendD3D12 (+ String() string)

type ImageHandle struct { /* unexported */ }    // Valid() bool
type MaterialHandle struct { /* unexported */ } // Valid() bool
type TextureHandle struct { /* unexported */ }  // Valid() bool
type ShaderSource interface { Valid() bool /* sealed: ShaderAsset, MaterialHandle */ }

type CompiledPayload struct {
	EntryPoint string // default "_etch_custom_fs"
	MTLLib []byte; MSL string; SPIRV []byte; HLSL string; DXBC []byte
}
type ShaderAsset struct { /* unexported */ }
func NewCompiledShader(name string, hash uint64, blend MaterialBlendMode, expectsTextures int, readsBackdrop bool, payload CompiledPayload) ShaderAsset
// ShaderAsset methods: Valid() bool; Name() string; Hash() uint64; BlendMode() MaterialBlendMode;
// ExpectsTextures() int; ReadsBackdrop() bool; WithSoftware(func(CustomFragInput) [4]float32) ShaderAsset

type MaterialBlendMode uint8 // MaterialBlendPremul, MaterialBlendOpaque, MaterialBlendAdd (+ String() string)
type CustomFragInput struct {
	UV, LocalPx, SizePx [2]float32; Color, U0, U1, U2 [4]float32
	SampleTex0, SampleTex1, SampleTex2, SampleTex3 func(u, v float32) [4]float32
}
type MaterialDesc struct {
	Name, EntryPoint string; BlendMode MaterialBlendMode; ExpectsTextures int; ReadsBackdrop bool
	MSLSource string; MTLLib []byte; SPIRV []byte; HLSLSource string; DXIL []byte
	SoftwareFrag func(in CustomFragInput) [4]float32; OnRelease func()
}

type ExternalHandleKind uint8 // ExternalHandleNone, ExternalHandleIOSurface, ExternalHandleMTLTexture,
                              // ExternalHandleDMABuf, ExternalHandleVkImage, ExternalHandleDXGIShared,
                              // ExternalHandleSoftwareBuffer (+ String() string)
type TextureFormat uint8   // TexFormatRGBA8Premul, TexFormatBGRA8Premul, TexFormatNV12, TexFormatI420 (+ IsYCbCr, Planes, String)
type YCbCrColorSpace uint8 // YCbCrBT709, YCbCrBT601, YCbCrBT2020 (+ String() string)
type YCbCrRange uint8      // YCbCrRangeLimited, YCbCrRangeFull (+ String() string)
type ExternalTextureDesc struct {
	Kind ExternalHandleKind; Width, Height int
	Format TextureFormat; ColorSpace YCbCrColorSpace; Range YCbCrRange; BackendHint BackendKind
	Handle, AuxHandle uintptr; FD int32; PlaneCount int; Strides, Offsets [4]uint32; DRMModifier uint64
	KeyedMutexKey uint64; HasKeyedMutex bool // forward-compat; unwired in 1.0
	SyncFence uintptr; SyncValue uint64
	CPUPixels []byte; CPUStride int; CPUChroma []byte; CPUChromaStride int; CPUChromaV []byte; OnRelease func()
}
```

### Package `gfx/svg`

Import path: `github.com/ekesti/etch/gfx/svg` :badge[Pure Go SVG]{variant="tip"} · Guide: [Canvas, Images & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)

::param-field
+++
name = "svg.Parse / svg.MustParse / svg.ParseBasic"
lang = "go"
type = 'func Parse(data []byte) (*Doc, error)'
+++
Parses SVG bytes into a retained immutable `*svg.Doc` ready for `ui.SVG`, `Canvas.DrawSVG`, or custom `Doc.Emit` traversal. `ParseBasic` restricts parsing to basic icon geometry without text/advanced features.
::

::param-field
+++
name = "svg.DrawOptions"
lang = "go"
type = 'struct { CurrentColor, OverrideColor [4]float32; HasCurrentColor, HasOverride, Dark bool; Fit FitMode; AlignX, AlignY float32; HasAlign bool; TextShaper TextShaper }'
+++
Controls SVG tinting (`CurrentColor`, `OverrideColor`), `prefers-color-scheme` dark selection, aspect-ratio `Fit` + alignment, and `<text>` shaping via `NewTextSystemShaper(sys)`.
::

::param-field
+++
name = "svg.PathBuilder"
lang = "go"
type = 'struct (MoveTo, LineTo, QuadTo, CubicTo, Close, Rect, Circle, Commands, Build)'
+++
Imperative vector path builder producing immutable `svg.Path` values for `Canvas.FillPath`, `Canvas.FillPathBrush`, and `Canvas.StrokePath`.
::

```go [gfx_svg.go]
type Doc struct { /* unexported */ }
func Parse(data []byte) (*Doc, error); func MustParse(data []byte) *Doc
func ParseBasic(data []byte) (*Doc, error); func MustParseBasic(data []byte) *Doc
// *Doc methods: Size() (w, h float32); ViewBox() geom.RectF; OpCount() int; PathCount() int;
// HasText() bool; UsesColorScheme() bool; UsesCurrentColor() bool; Unsupported() []string;
// FitTransform(geom.RectF, DrawOptions) geom.Transform2D;
// Emit(geom.RectF, DrawOptions, func(*Op)); EmitWith(geom.Transform2D, DrawOptions, func(*Op))

type FitMode uint8 // FitContain, FitCover, FitFill, FitNone, FitScaleDown
type TextStyle struct { Family string; Size float32; Weight int; Italic bool; LetterSpacing float32 }
type TextShaper interface { Layout(content string, style TextStyle) *text.Layout }
func NewTextSystemShaper(sys *text.System) TextShaper
type DrawOptions struct {
	CurrentColor [4]float32; HasCurrentColor bool; OverrideColor [4]float32; HasOverride bool
	Dark bool; Fit FitMode; AlignX, AlignY float32; HasAlign bool; TextShaper TextShaper
}

type OpKind uint8 // OpPushTransform, OpPopTransform, OpPushClip, OpPopClip,
                  // OpPushOpacity, OpPopOpacity, OpFillPath, OpStrokePath, OpDrawText
type Op struct {
	Kind OpKind; Transform geom.Transform2D; Rect geom.RectF; Radii [4]float32; Opacity float32
	Path Path; FillRule FillRule; Stroke StrokeStyle; Paint Paint; TextX, TextY float32; TextLayout *text.Layout
}

type PathOp uint8   // PathMove, PathLine, PathQuad, PathCubic, PathClose
type FillRule uint8 // FillNonZero, FillEvenOdd
type LineCap uint8  // CapButt, CapRound, CapSquare
type LineJoin uint8 // JoinMiter, JoinRound, JoinBevel
type PathCmd struct { Op PathOp; X0, Y0, X1, Y1, X2, Y2 float32 }
type Path struct { /* unexported */ }
func WrapPath(cmds []PathCmd) Path
// Path methods: Empty() bool; Len() int; At(int) PathCmd; Bounds() geom.RectF; Hash() uint64; ExpandStroke(StrokeStyle) Path

type PathBuilder struct { /* unexported */ }
// *PathBuilder methods: MoveTo(x, y float32); LineTo(x, y float32); QuadTo(cx, cy, x, y float32);
// CubicTo(c1x, c1y, c2x, c2y, x, y float32); Close(); Rect(x, y, w, h float32); Circle(cx, cy, r float32);
// Commands() []PathCmd; Build() Path

func ParsePath(d string) ([]PathCmd, error); func MustParsePath(d string) []PathCmd
func RectPath(x, y, w, h, rx, ry float32) []PathCmd; func CirclePath(cx, cy, r float32) []PathCmd
func EllipsePath(cx, cy, rx, ry float32) []PathCmd; func LinePath(x1, y1, x2, y2 float32) []PathCmd
func PolyPath(points string, closed bool) ([]PathCmd, error); func PathBounds(cmds []PathCmd) geom.RectF

type StrokeStyle struct { Width, MiterLimit float32; Cap LineCap; Join LineJoin; DashArray []float32; DashOffset float32 }
func NeedsStrokeExpansion(st StrokeStyle) bool; func ExpandStroke(cmds []PathCmd, st StrokeStyle) []PathCmd

type PaintKind uint8      // PaintSolid, PaintLinearGradient, PaintRadialGradient
type GradientSpread uint8 // SpreadPad, SpreadRepeat, SpreadReflect
type GradientInterp uint8 // InterpSRGB, InterpLinearRGB
type PaintStop struct { Offset float32; Color [4]float32 }
type Paint struct {
	Kind PaintKind; Color [4]float32; Spread GradientSpread; Interp GradientInterp
	P0, P1 [2]float32; InnerRadius, Radius float32; Transform geom.Transform2D
}
// Paint methods: StopCount() int; StopAt(int) PaintStop; LinearEndpoints() (p0, p1 [2]float32);
// RadialCircle() (center [2]float32, innerR, outerR float32)

type Align uint8       // AlignXMidYMid, AlignNone, AlignX{Min,Mid,Max}Y{Min,Mid,Max}
type MeetOrSlice uint8 // AspectMeet, AspectSlice
func ParsePreserveAspectRatio(s string) (Align, MeetOrSlice, bool)
func ViewBoxTransform(vb, dst geom.RectF, align Align, mos MeetOrSlice) geom.Transform2D
func ParseTransform(s string) (geom.Transform2D, error)
```

### Package `gfx/text`

Import path: `github.com/ekesti/etch/gfx/text` :badge[Goroutine-Safe System]{variant="tip"} · Guide: [Text & Rich Text](../guides/core/text-and-rich-text.md)

::param-field
+++
name = "text.Shared / text.New / text.RegisterAppFont"
lang = "go"
type = 'func Shared() *System / func New() *System / func RegisterAppFont(data []byte, family string) error'
+++
Accesses the process-wide shared goroutine-safe `*text.System` (or creates an isolated instance) and registers embedded TrueType/OpenType font bytes globally under `family`.
::

::param-field
+++
name = "text.Style / text.Params"
lang = "go"
type = 'struct (Style: Family, Size, Weight, Italic, LineHeight, LetterSpacing, Features, Lang, TabSize)'
+++
Font styling and paragraph shaping inputs passed to `System.Layout`, `System.Measure`, and `System.IntrinsicWidths`, including wrapping, truncation, alignment, bidi `RTL`, and inline `Spans`.
::

::param-field
+++
name = "text.NewSource / text.NewDocLayout"
lang = "go"
type = 'func NewSource(initial string) *Source / func NewDocLayout(sys *System, params Params, src *Source) *DocLayout'
+++
Incremental multi-paragraph document model (`Source` with byte/rune/UTF-16 indexing and dirty-range tracking) paired with a lazy viewport-windowed `DocLayout` (`EnsureWindow`, `ForEachVisibleLine`, `ParagraphStyler`).
::

```go [gfx_text.go]
type Align uint8             // Start, Center, End, Left, Right
type FontStyle uint8         // StyleInherit, StyleNormal, StyleItalic
type Affinity uint8          // Downstream, Upstream
type Decoration uint8        // Underline, Strikethrough, SolidUnderline
type DecorationPattern uint8 // DecoSolid, DecoDotted, DecoDashed, DecoWavy, DecoDouble
type Antialias uint8         // AntialiasDefault, AntialiasNone, AntialiasGray, AntialiasSubpixel
type Hinting uint8           // HintingDefault, HintingNone, HintingSlight, HintingMedium, HintingFull
type SubpixelOrder uint8     // SubpixelDefault, SubpixelRGB, SubpixelBGR, SubpixelVRGB, SubpixelVBGR

type Style struct {
	Family        string  // comma-separated families; "" = system UI font
	Size          float32 // DIPs; 0 = 14
	Weight        int     // 100..900; 0 = 400
	Italic        bool
	LineHeight    float32 // multiple of Size; 0 = font default
	LetterSpacing float32 // extra DIPs per character
	Features      string  // OpenType tags, e.g. "tnum, liga=0"
	Lang          string  // BCP 47 tag
	TabSize       float32
} // FontSize() float32

type Span struct {
	End int; Family string; Size float32; Weight int; FontStyle FontStyle
	LetterSpacing float32; SpacingSet bool; Features, Lang string
	ObjectWidth, ObjectHeight, ObjectDescent, BaselineShift, PaddingX, PaddingStart float32
}
type Params struct {
	Text string; Style Style; Width float32; MaxLines int; Ellipsis string
	TruncateMiddle, TruncateStart, NoWrap bool; Align Align
	RTL, KeepSpaces, NoBreakWords bool; Indent float32
	Justify, Balance, Pretty bool; Spans []Span
} // Equal(Params) bool

type LineStyle struct { Thick, Offset float32; HasOffset bool; Pattern DecorationPattern; Period, Phase float32 }
type Stroke struct{ X0, X1, Top, Bottom float32 }
type FontRendering struct{ Antialias Antialias; Hinting Hinting; Subpixels SubpixelOrder }
type FontFamily struct{ Name string; Monospaced, Registered bool }
type Font struct { Size, Ascent, Descent, LineGap, CapHeight float32 } // Color() bool

// Text System (goroutine-safe):
func Shared() *System; func New() *System; func RegisterAppFont(data []byte, family string) error
type System interface { // (concrete *System method set)
	Close(); Preload(); Forget(); ReleaseShaping(); TrimMemory()
	RegisterFont(data []byte, family string) error; FontFamilies() []FontFamily
	SetUIFamily(family string); SetLanguage(tag string); Language() string
	SetFontRendering(Antialias, Hinting, SubpixelOrder); SetLayoutTTL(frames uint64)
	ConcurrentShaping() bool; Generation() uint64; LayoutsMade() uint64
	Layout(Params) *Layout; LayoutFrom(*Layout, Params) *Layout; Shape(Params) *Layout; PreLayoutBatch([]Params)
	Measure(Params) (width, height, baseline float32, singleLine bool)
	IntrinsicWidths(Params) (minW, maxW float32); Metrics(Style) (ascent, descent, lineHeight float32)
	CapHeight(Style) float32; Baseline(y float32) float32; Origin(f *Font, scale, x float32, opaque bool) float32
	Decorate(l *Layout, li, i, j int, x, y, scale float32, d Decoration, ls LineStyle) []Stroke
	GlyphBitmap(f *Font, id uint32, scale, dx, stroke float32) (left, top, w, h int, pix []byte)
	ColorGlyphBitmap(f *Font, id uint32, scale float32) (left, top, w, h int, pix []byte, ok bool)
}

// Layout, caret, selection & outlines:
type CaretPosition struct{ Index int; Affinity Affinity }
type Range struct{ Start, End int }; type Rect struct{ X, Y, W, H float32 }
type Glyph struct { Font *Font; ID uint32; Size, X, Y, Advance float32; RTL, Object bool; Cluster, Runes int }
type Line struct {
	X, Y, Width, Height, Baseline, Ascent, Descent, GlyphYOffset float32
	RTL bool; Start, End, GlyphClusterOffset int; Glyphs []Glyph
} // GlyphY(Glyph) float32; GlyphCluster(Glyph) int
type Layout struct { Params Params; Runes []rune; Lines []Line; Width, Height float32; Truncated bool }
// *Layout methods: LineAt(int) int; Caret(int) (x, y, h float32); CaretLine(CaretPosition) int;
// CaretAt(CaretPosition) (x, y, h float32); IndexAt(x, y float32) int; PositionAt(x, y float32) CaretPosition;
// MoveCaret(CaretPosition, int) CaretPosition; NextGrapheme(int) int; Selection(start, end int) []Rect;
// SelectionOn(start, end int, on bool) []Rect; SelectionVisual(start, end int, on bool) []Rect;
// SelectionRanges(a, b CaretPosition) []Range; AppendSelection([]Rect, start, end int, on bool) []Rect;
// AppendLineRangeRects([]Rect, li, start, end int) []Rect

type PathOp uint8 // PathMove, PathLine, PathQuad, PathCubic, PathClose
type PathSeg struct{ Op PathOp; Pts [3][2]float32 }; func GlyphPath(f *Font, id uint32) []PathSeg

// Incremental Source, DocLayout & Boundaries:
func NewSource(initial string) *Source
type Source interface { // (concrete *Source method set)
	Edit(byteOff, delLen int, insert string); EditUTF16(utf16Off, delUnits int, insert string)
	String() string; Version() uint64; ByteLen() int; RuneLen() int; UTF16Len() int
	ParagraphCount() int; Paragraph(i int) string
	ParagraphByteRange(i int) (int, int); ParagraphRuneRange(i int) (int, int); ParagraphUTF16Range(i int) (int, int)
	ParagraphAtByte(int) int; ParagraphAtRune(int) int; ParagraphAtUTF16(int) int
	ConsumeDirtyRange() (startPara, oldEndPara, newEndPara int, ok bool)
}

type ParagraphStyle struct {
	Style Style; Indent, MarginLeft, MarginRight, SpaceBefore, SpaceAfter float32; Align Align; NoWrap bool; Spans []Span
}
type ParagraphStyler func(paraIdx int, paraText string) ParagraphStyle
func NewDocLayout(sys *System, params Params, src *Source) *DocLayout
type DocLayout interface { // (concrete *DocLayout method set)
	Source() *Source; SetSource(*Source); Params() Params; SetParams(Params); SetParagraphStyler(ParagraphStyler)
	SyncSource() bool; SyncSourceDelta() (startPara, oldEndPara, newEndPara int, changed bool)
	ApplyStringDiff(oldText, newText string) bool; InvalidateParagraphs(startPara, endPara int)
	EnsureWindow(y0, y1 float32)
	ForEachVisibleParagraph(y0, y1 float32, fn func(paraIdx int, paraY, paraH float32) bool)
	ForEachVisibleLine(y0, y1 float32, fn func(lineIdx, paraIdx int, paraY float32, line *Line) bool)
	ParagraphCount() int; ParagraphAtY(float32) int; ParagraphY(int) float32; ParagraphHeight(int) float32
	ParagraphLines(int) []Line; ParagraphShaped(int) bool; ParagraphGen(int) uint64
	ShapedCount() int; ShapeOps() uint64; TotalHeight() float32; Width() float32; CachedSize() (w, h float32)
	LineCountEstimate() int; LineAt(runeIdx int) (paraIdx, lineIdx int)
	CaretAt(CaretPosition) (x, y, h float32); PositionAt(x, y float32) CaretPosition
	AppendSelection(dst []Rect, start, end int, y0, y1 float32) []Rect
	AppendLineRangeRects(dst []Rect, paraIdx, lineIdx int, paraY float32, start, end int) []Rect
	MaterializeLayout() *Layout; Version() uint64
}

func NewBoundaries() *Boundaries
// *Boundaries methods: Reset([]rune); GraphemeOffsets() []int; NextGrapheme(int) int; PrevGrapheme(int) int;
// NextWord(int) int; PrevWord(int) int; WordAt(int) (start, end int)
func IsCombiningMark(r rune) bool; func IsWordRune(r rune) bool; func StandsAlone(r rune) bool; func WordBoundary(a, b rune) bool
```

---

## System Service Packages (`sys/*`)

### Package `sys/clipboard`

Import path: `github.com/ekesti/etch/sys/clipboard` :badge[Goroutine-Safe]{variant="tip"} · Guide: [Menus, Dialogs & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

::param-field
+++
name = "clipboard.Read / clipboard.Write"
lang = "go"
type = 'func Read(formats ...transfer.Format) (transfer.Data, error) / func Write(data transfer.Data, options ...Options) error'
+++
Reads or writes multi-format `transfer.Data` payloads (including lazy providers) to the OS clipboard. Convenience wrappers `ReadText`/`WriteText`, `ReadHTML`/`WriteHTML`, `ReadImage`/`WriteImage`, and `ReadFiles`/`WriteFiles` handle common formats directly.
::

::param-field
+++
name = "clipboard.Watch / clipboard.Options"
lang = "go"
type = 'func Watch(fn func()) (off func()) / type Options struct { OnRelease func(); Concealed bool }'
+++
Observes external OS clipboard changes (check `WatchSupported()` first) and configures clipboard writes for sensitive/password data (`Concealed: true`) or ownership-loss callbacks (`OnRelease`).
::

```go [sys_clipboard.go]
var ErrChanged, ErrPersistence, ErrReentrant error
type Options struct { OnRelease func(); Concealed bool }
func Clear(); func Flush() error; func Formats() []transfer.Format
func Read(formats ...transfer.Format) (transfer.Data, error); func ReadFormat(format transfer.Format) ([]byte, error)
func ReadText() string; func ReadHTML() string; func ReadImage() []byte; func ReadFiles() ([]string, error)
func Write(data transfer.Data, options ...Options) error
func WriteText(text string) error; func WriteHTML(markup string) error
func WriteImage(data []byte) error; func WriteFiles(paths ...string) error
func WatchSupported() bool; func Watch(fn func()) (off func())
```

### Package `sys/dialog`

Import path: `github.com/ekesti/etch/sys/dialog` :badge[Goroutine-Safe]{variant="tip"} · Guide: [Menus, Dialogs & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

::param-field
+++
name = "dialog.Open / dialog.Save / dialog.SaveCopy"
lang = "go"
type = 'func Open(opts OpenOptions) ([]string, error) / func Save(opts SaveOptions) (string, error)'
+++
Opens native OS file/directory picker and save panels (optionally sheet-attached to `opts.Parent`), filtered by `FileFilter` extensions and MIME types.
::

::param-field
+++
name = "dialog.Message / dialog.Error"
lang = "go"
type = 'func Message(opts MessageOptions) (MessageResult, error) / func Error(title, content string, opts ...ErrorOptions)'
+++
Displays native modal alert dialogs with configurable `MessageKind`, custom button sets, destructive/default/cancel indices, and an optional suppression checkbox.
::

```go [sys_dialog.go]
type FileFilter struct { Name string; Extensions, MIMETypes []string }
type OpenOptions struct {
	Parent *etch.Window; Title, DefaultPath, ButtonLabel, Message string; Filters []FileFilter
	Directory, Multiple, ShowHiddenFiles, CreateDirectories, TreatPackagesAsDirectories bool
}
type SaveOptions struct {
	Parent *etch.Window; Title, DefaultPath, ButtonLabel, Message, NameFieldLabel string; Filters []FileFilter
	ShowHiddenFiles, CreateDirectories, TreatPackagesAsDirectories bool
}
type SaveCopyOptions struct { Parent *etch.Window; Title string }
type ErrorOptions struct { Parent *etch.Window }
type MessageKind string // MessageNone, MessageInfo, MessageWarning, MessageError, MessageQuestion
type MessageOptions struct {
	Parent *etch.Window; Type MessageKind; Title, Message, Detail string
	Buttons []string; DefaultButton, CancelButton int; HasCancelButton bool
	DestructiveButtons []int; CheckboxLabel string; CheckboxChecked bool
}
type MessageResult struct { Button int; CheckboxChecked bool }
func Open(opts OpenOptions) ([]string, error); func Save(opts SaveOptions) (string, error)
func SaveCopy(path, name string, opts ...SaveCopyOptions) (string, error)
func Message(opts MessageOptions) (MessageResult, error); func Error(title, content string, opts ...ErrorOptions)
```

### Package `sys/input`

Import path: `github.com/ekesti/etch/sys/input` :badge[Frozen 1.x IME/A11y]{variant="info"} · Guides: [Input, Focus & DnD](../guides/core/input-focus-and-dnd.md), [Native Platform](../guides/platform-and-system/native-platform.md)

::param-field
+++
name = "input.Modifiers / input.ModPrimary"
lang = "go"
type = 'type Modifiers uint8 (ModShift | ModCtrl | ModAlt | ModSuper)'
+++
Platform-independent keyboard modifier bitmask. Use `ModPrimary` for standard app shortcuts (`ModSuper` on macOS, `ModCtrl` on Windows and Linux).
::

::param-field
+++
name = "input.TextInputClient"
lang = "go"
type = 'interface { TextForRange; Selection; MarkedRange; ReplaceText; SetMarkedText; UnmarkText; BoundsForRange; IndexForPoint }'
+++
Frozen 1.x IME and native text-input contract implemented by editable controls (`kit/edit`) and passed via `ui.TextInputOpts`. All offsets are UTF-16 code units; use `UTF16Len`, `RunesInUTF16`, and `UTF16ByteOffset` to convert.
::

::param-field
+++
name = "input.AccessRole / input.AccessStates / input.AccessActions"
lang = "go"
type = '63 WAI-ARIA roles + AccessStates uint32 + AccessActions uint32'
+++
Cross-platform accessibility taxonomy bridging `ui.Access` to macOS NSAccessibility, Windows UI Automation, Linux AT-SPI, and headless `ui/uitest` queries.
::

```go [sys_input.go]
const (ButtonPrimary = 0; ButtonSecondary = 1; ButtonMiddle = 2)
type Modifiers uint8 // ModShift, ModCtrl, ModAlt, ModSuper
const ModPrimary = ... // ModSuper on darwin, ModCtrl on windows/linux

type PointerKind uint8 // PointerMouse, PointerPen, PointerTouch
type ScrollPhase uint8 // ScrollPhaseNone, MayBegin, Began, Changed, Ended, Cancelled
type Cursor uint8 // CursorDefault, Pointer, Text, Move, Resize{EW,NS,NWSE,NESW,N,E,S,W,Column,Row},
                  // NotAllowed, Crosshair, Grab, Grabbing, VerticalText, Copy, Alias, ContextMenu,
                  // None, Progress, Wait, Help, Cell, ZoomIn, ZoomOut, AllScroll, NoDrop

type Key uint16 // KeyUnknown, Enter, Escape, Backspace, Tab, Space, Delete, Insert, Home, End,
                // PageUp, PageDown, Left, Right, Up, Down, F1..F12, Minus, Equal, Comma, Period,
                // Slash, Semicolon, Quote, BracketLeft, BracketRight, Backslash, Backquote,
                // ContextMenu, 0..9, A..Z, Back, Forward
func KeyForRune(r rune) Key; func KeyNamed(name string) (Key, bool); func (k Key) Name() (string, bool)

type KeyCode uint16 // Physical HID IDs: CodeUnknown, CodeKeyA..Z, CodeDigit0..9, CodeEnter/Escape/Backspace/Tab/Space,
                    // CodeF1..F24, CodeArrow{Left,Right,Up,Down}, CodeNumpad*, CodeControl/Shift/Alt/Super{Left,Right},
                    // CodeAudioVolume*, CodeIntl{Backslash,Ro,Yen}, CodeKanaMode, CodeConvert, CodeNonConvert, CodeLang1..4

type TextRange struct{ Start, End int }; func NormalizeTextRange(r TextRange) TextRange
type TextSelection struct{ Range TextRange; Reversed bool }; func (s TextSelection) Caret() int
type CompositionClause struct{ Start, End int; Selected bool }
type TextInputPurpose uint8 // TextPurposeNormal, Password, Email, URL, Number, Search, Multiline
type TextInputClient interface {
	TextForRange(TextRange) (string, TextRange); Selection() TextSelection
	MarkedRange() (TextRange, bool); ReplaceText(*TextRange, string)
	SetMarkedText(*TextRange, string, TextRange); UnmarkText()
	BoundsForRange(TextRange) (geom.RectF, TextRange, bool); IndexForPoint(x, y float64) (int, bool)
}
type TextInputState struct {
	Active bool; Purpose TextInputPurpose; Caret geom.RectF
	Text string; Start, End int; Client TextInputClient; NoInputMethod bool
}
func UTF16Len(s string) int; func RunesInUTF16(s string, units int) int; func UTF16ByteOffset(s string, offset int) int

type AccessRole uint8 // 63 roles: RoleGroup, Text, Button, Link, CheckBox, Radio, Switch, Slider, Progress,
                      // TextField, Image, List, Scroll, Dialog, Popup, Tooltip, PopUpButton, TabList, Tab,
                      // Splitter, Status, Table, Row, Cell, ColumnHeader, Tree, TreeItem, ListItem, MenuButton,
                      // Toolbar, RadioGroup, ToggleButton, ComboBox, Disclosure, Meter, Stepper, ColorWell,
                      // AlertDialog, Menu, MenuBar, MenuItem, MenuItemCheckBox, MenuItemRadio, Heading, Region,
                      // Log, Timer, Alert, Separator, RowHeader, Search, Article, Navigation, Grid, TreeGrid,
                      // Deletion, Insertion, TabPanel, Main, Banner, ContentInfo, Complementary, Form
// AccessRole methods: Tabular() bool; Ranged() bool; Live() (string, bool)
type AccessStates uint32 // AccessFocusable, Disabled, Checked, Mixed, Selected, Expanded, Multiline, Password,
                         // ReadOnly, Selectable, Offscreen, Multiselectable, Segment, Search, Invalid,
                         // SortAscending, SortDescending, Expandable, Vertical, Busy, SortOther, Horizontal
type AccessActions uint32   // ActionPress, Focus, Increment, Decrement, SetValue, ScrollIntoView, Expand, Collapse, ShowMenu
type AccessActionKind uint8 // AccessPress, Focus, Increment, Decrement, SetValue, ScrollIntoView, Expand, Collapse,
                            // SelectText, InsertText, ShowMenu
type AccessActionEvent struct{ Text string; From, To int }
type AccessPopup uint8        // PopupNone, Menu, ListBox, Tree, Grid, Dialog (+ String)
type AccessCurrent uint8      // CurrentNone, Item, Page, Step, Location, Date, Time (+ String)
type AccessAutoComplete uint8 // AutoCompleteNone, Inline, List, Both (+ String)
type AccessLineBox struct{ Line, Count int; Bounds geom.RectF }
type AccessTextRun struct {
	Family, Link string; Start, End, Weight, Heading int; Size float32
	Color, Background [4]uint8; Italic, Underline, Strikethrough bool
}
```

### Package `sys/locale`

Import path: `github.com/ekesti/etch/sys/locale` · Guide: [i18n & Localization](../guides/platform-and-system/i18n-and-localization.md)

::param-field
+++
name = "locale.Locale / locale.CurrentRegion / locale.SetLocale"
lang = "go"
type = 'func Locale() string / func CurrentRegion() Region / func SetLocale(tag string) error'
+++
Queries the active BCP 47 locale, RTL direction (`IsRTL`), preferred language stack (`PreferredLanguages`), and regional calendar/clock settings (`FirstWeekday`, `HourCycle`), or overrides the active locale and subscribes via `OnLocaleChanged` / `OnRegionChanged`.
::

```go [sys_locale.go]
type Region struct { Locale string; FirstWeekday time.Weekday; HourCycle int }
func Locale() string; func ChosenLocale() string; func IsRTL() bool
func Languages() []string; func PreferredLanguages() []string; func CurrentRegion() Region
func SetLanguages(tags ...string) error; func SetLocale(tag string) error
func OnLocaleChanged(fn func(locale string)) (off func()); func OnRegionChanged(fn func(Region)) (off func())
```

### Package `sys/menu`

Import path: `github.com/ekesti/etch/sys/menu` :badge[Thread-Safe Mutation]{variant="tip"} · Guide: [Menus, Dialogs & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

::param-field
+++
name = "menu.NewMenu / menu.SetAppMenu / menu.SetWindowMenu"
lang = "go"
type = 'func NewMenu(items []*MenuItem) *Menu'
+++
Builds native OS menus for the macOS global menu bar (`SetAppMenu`), per-window menu bars on Windows/Linux (`SetWindowMenu`), or native context menus (`Popup`, `PopupAt`). Check `AppMenuSupported()` / `WindowMenuSupported()` for platform capabilities.
::

::param-field
+++
name = "menu.MenuItem"
lang = "go"
type = 'struct { ID, Label string; Type MenuItemType; Role MenuRole; Accelerator string; Disabled, Hidden, Checked, KeepOpen bool; ... }'
+++
Native menu entry supporting standard OS `MenuRole` behaviors, keyboard `Accelerator` strings, icons, subtitles, badges, swatches, nested `Submenu` trees, and thread-safe live property mutators (`SetLabel`, `SetEnabled`, `SetChecked`, etc.).
::

```go [sys_menu.go]
func AppMenuSupported() bool; func WindowMenuSupported() bool
func AppMenu() *Menu; func SetAppMenu(m *Menu); func WindowMenu(w *etch.Window) *Menu; func SetWindowMenu(w *etch.Window, m *Menu)

func NewMenu(items []*MenuItem) *Menu
// *Menu methods: Items() []*MenuItem; ItemByID(string) *MenuItem; Append(...*MenuItem);
// Insert(int, *MenuItem); Remove(...string); Popup(*etch.Window); PopupAt(*etch.Window, x, y int)
func NewMenuIcon(data []byte, template bool) (*MenuIcon, error)
type MenuItemType string   // MenuItemNormal, MenuItemSeparator, MenuItemSubmenu, MenuItemCheckbox, MenuItemRadio
type BadgeAlignment string // BadgeAlignLeft, BadgeAlignCenter, BadgeAlignRight
type BadgeShape string     // BadgeShapeSquare, BadgeShapeRounded, BadgeShapePill
type MenuRole string       // RoleUndo, Redo, Cut, Copy, Paste, PasteAndMatchStyle, Delete, SelectAll,
                           // ToggleFullScreen, Minimize, Zoom, Close, OpenRecent, Quit, About, Hide, HideOthers,
                           // Unhide, Front, Services, StartSpeaking, StopSpeaking, Window, Help,
                           // AppMenu, FileMenu, EditMenu, ViewMenu, WindowMenu
type MenuItem struct {
	ID, Label string; Type MenuItemType; Role MenuRole; Accelerator string
	Disabled, Hidden, Checked, KeepOpen bool; ToolTip string; Icon *MenuIcon
	Subtitle, Badge string; BadgeAlign BadgeAlignment; BadgeShape BadgeShape
	BadgeColor, BadgeTextColor, Swatch string; Palette bool
	Submenu []*MenuItem; Click func(item *MenuItem, win *etch.Window)
}
func Separator() *MenuItem
// Thread-safe *MenuItem methods: Get/SetLabel, Get/SetSubtitle, Get/SetBadge, SetBadgeAlign/Shape/Color/TextColor,
// SetAccelerator, SetIcon, IsEnabled/SetEnabled, IsVisible/SetVisible, IsChecked/SetChecked.
```

### Package `sys/paths`

Import path: `github.com/ekesti/etch/sys/paths` · Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

::param-field
+++
name = "paths.Get / paths.Set"
lang = "go"
type = 'func Get(name Name) (string, error) / func Set(name Name, path string)'
+++
Resolves OS-standard application and user directories (`UserData`, `AppData`, `Cache`, `Logs`, `Resources`, `Temp`, `Exe`, `Desktop`, `Documents`, `Downloads`, etc.) or overrides a directory slot for testing or portable installs.
::

```go [sys_paths.go]
type Name string // Home, AppData, UserData, Cache, Logs, Resources, Temp, Exe, Desktop, Documents, Downloads, Music, Pictures, Videos
func Get(name Name) (string, error); func Set(name Name, path string)
```

### Package `sys/shell`

Import path: `github.com/ekesti/etch/sys/shell` :badge[Capability Probes]{variant="info"} · Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

::param-field
+++
name = "shell.OpenExternal / shell.OpenPath / shell.TrashItem"
lang = "go"
type = 'func OpenExternal(url string) error / func OpenPath(path string) error / func TrashItem(path string) error'
+++
Desktop shell file and URL integration: open URLs/files in default apps, reveal items in Finder/Explorer (`ShowItemInFolder`), move files to Trash, inspect OS file icons, manage recent documents, login items, URL schemes, and single-instance locks.
::

::param-field
+++
name = "shell.NewTray / shell.TrayOptions"
lang = "go"
type = 'func NewTray(opts TrayOptions) (*Tray, error)'
+++
Creates a system tray / macOS menu bar status item with template/color icon, title, tooltip, context `Menu`, click/appearance listeners, and `Tray.Anchor()` for anchoring `etch.NewFlyout` popovers.
::

::param-field
+++
name = "shell.NewNotification / shell.NotificationOptions"
lang = "go"
type = 'func NewNotification(opts NotificationOptions) *Notification'
+++
Constructs a native OS desktop notification with title, subtitle, body, optional image/sender avatar, grouping, silent delivery, and click callbacks (`OnClick`).
::

::param-field
+++
name = "shell.GlobalShortcut / shell.Power / shell.Network / shell.Secrets"
lang = "go"
type = 'System integration module singletons'
+++
OS service modules for system-wide hotkeys (`GlobalShortcut`), battery/sleep/lock/keep-awake management (`Power`), online/metered connectivity (`Network`), and OS keychain/credential storage (`Secrets`, up to `MaxSecretSize` = 2560 bytes).
::

```go [sys_shell.go]
// Capability probes: TraySupported, NotificationsSupported, GlobalShortcutsSupported, LoginItemSupported,
// RecentDocumentsSupported, SecretsSupported, TrashSupported, PreviewItemSupported (all func() bool).

func OpenExternal(url string) error; func OpenPath(path string) error; func ShowItemInFolder(path string) error
func TrashItem(path string) error; func TrashItemResult(path string) (string, error)
func PreviewItem(path string) error; func Beep()
func FileIcon(path string, size int) ([]byte, error); func TypeIcon(ext string, size int) ([]byte, error)
type InstalledApp struct{ Name, ID, Path string }
func InstalledApps() ([]InstalledApp, error); func DefaultApp(url string) (InstalledApp, error); func LaunchApp(InstalledApp) error
func AddRecentDocument(path string) error; func RecentDocuments() []string; func ClearRecentDocuments() error
func OpenAtLogin() bool; func SetOpenAtLogin(bool) error; func WasOpenedAtLogin() bool
func RegisterURLScheme(string) error; func UnregisterURLScheme(string) error; func IsURLSchemeRegistered(string) bool
func RequestSingleInstanceLock() (bool, error); func OnSecondInstance(func(args []string, workingDir string)) func()

type TrayOptions struct { ID string; Icon []byte; IconIsTemplate bool; Title string; MonospacedTitle bool; ToolTip string; Menu *menu.Menu }
func NewTray(opts TrayOptions) (*Tray, error)
// *Tray methods: Destroy(); Anchor() *etch.TrayAnchor; Bounds() etch.Rectangle; Dark() bool;
// Menu() *menu.Menu; SetMenu(*menu.Menu); PopUpMenu(); SetIcon(png []byte, template bool) error;
// SetTitle(string); SetToolTip(string); OnClick(func()) func(); OnRightClick(func()) func(); OnAppearanceChange(func()) func()

var ErrNotificationsDenied error
type NotificationSender struct{ ID, Name string; Avatar []byte }
type NotificationOptions struct { ID, Title, Subtitle, Body string; Silent bool; Group string; Image []byte; Sender *NotificationSender }
func NewNotification(opts NotificationOptions) *Notification; func ClearNotifications()
// *Notification methods: ID() string; Show() error; ShowContext(context.Context) error; Close(); OnClick(func()) func()

type GlobalShortcutOptions struct{ Description string; OnKeys func(keys string) }
var GlobalShortcut *GlobalShortcutModule // Register(acc, fn) error; RegisterWith(acc, opts, fn) error;
                                         // IsRegistered(acc) bool; Unregister(acc); UnregisterAll()
var Power *PowerModule // IsOnBattery() bool; IdleTime() time.Duration; KeepAwake(reason string, display bool) func();
                       // KeepRunning(reason string) func(); OnSuspend/OnResume/OnLockScreen/OnUnlockScreen(func()) func()
type NetworkStatus struct{ Online, Metered bool }
var Network *NetworkModule // Status() NetworkStatus; OnChanged(func(NetworkStatus)) func()
const MaxSecretSize = 2560; var ErrSecretNotFound error
var Secrets SecretsModule // Service(string) SecretsModule; Get(string) ([]byte, error); Set(string, []byte) error; Delete(string) error
```

### Package `sys/spelling`

Import path: `github.com/ekesti/etch/sys/spelling` :badge[macOS · No-Op Elsewhere]{variant="warning"} · Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

::param-field
+++
name = "spelling.Check / spelling.Guesses / spelling.Predict"
lang = "go"
type = 'func Check(text string, grammar bool) []Issue'
+++
macOS `NSSpellChecker` bindings for spell/grammar checking, candidate `Guesses`, auto-`Correction`, user dictionary management (`LearnWord`/`UnlearnWord`), and inline completion (`Predict`). Safe no-ops on Windows/Linux where `Available()` returns `false`.
::

```go [sys_spelling.go]
// macOS (NSSpellChecker); safe no-ops on Windows/Linux (Available() == false).
type Issue struct { From, To int; Grammar bool; Description string }
func Available() bool; func Check(text string, grammar bool) []Issue
func Guesses(text string, from, to int) []string; func Correction(text string, from, to int) string
func CorrectsAutomatically() bool; func LearnWord(string); func UnlearnWord(string); func HasLearnedWord(string) bool
func PredictsInline() bool; func Predict(text string, at int, cb func(string))
```

### Package `sys/theme`

Import path: `github.com/ekesti/etch/sys/theme` · Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

::param-field
+++
name = "theme.IsDark / theme.SetSource / theme.Preferences / theme.OnUpdated"
lang = "go"
type = 'func IsDark() bool / func SystemIsDark() bool / func SetSource(Mode) / func Preferences() Prefs / func OnUpdated(func()) (off func())'
+++
Reads effective or OS appearance (`IsDark`, `SystemIsDark`), overrides light/dark/system mode (`SetSource`), queries accent color and accessibility `Prefs` (`ReduceMotion`, `ReduceTransparency`, `HighContrast`, `TextScale`), inspects window button placement (`WindowButtons`), and listens for live theme updates.
::

```go [sys_theme.go]
type Mode string // System, Light, Dark
type Prefs struct { Accent color.NRGBA; ReduceMotion, ReduceTransparency, HighContrast bool; TextScale float64 }
type WindowButton string // WindowButtonClose, WindowButtonMinimize, WindowButtonMaximize
type ButtonLayout struct { Start, End []WindowButton } // Empty() bool; Has(WindowButton) bool
func IsDark() bool; func SystemIsDark() bool; func Source() Mode; func SetSource(Mode)
func Preferences() Prefs; func WindowButtons() ButtonLayout; func OnUpdated(func()) (off func())
```

### Package `sys/transfer`

Import path: `github.com/ekesti/etch/sys/transfer` :badge[Zero Module Deps]{variant="tip"} · Guide: [Menus, Dialogs & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

::param-field
+++
name = "transfer.Bytes / transfer.Lazy / transfer.NewItem / transfer.New"
lang = "go"
type = 'Multi-format clipboard and drag-and-drop payload builders'
+++
Composes typed `Data` items from eager `Bytes` or on-demand `Lazy` providers across `Format` constants (`Text`, `HTML`, `URIList`, `FileList`, `PNG`, `Markdown`), plus convenience constructors `TextData`, `URLData`, and `FileData`.
::

::param-field
+++
name = "transfer.DragOptions / transfer.DropOptions / transfer.Negotiate"
lang = "go"
type = 'Drag session configuration & Operation negotiation'
+++
Configures native drag preview images, hotspots, allowed `Operation` masks (`None`, `Copy`, `Move`), completion `Result` callbacks, and standard source/destination operation negotiation (`Negotiate`).
::

```go [sys_transfer.go]
var ErrFormat, ErrProviderPanic error
type Format string // Text, HTML, URIList, FileList, PNG, Markdown
func PreferredFormat(offered []Format, preferred ...Format) (Format, bool)
type Operation uint8 // None (0), Copy (1), Move (2); Allowed() Operation
func Negotiate(source, destination, suggested Operation) Operation

func Bytes(Format, []byte) Representation; func Lazy(Format, func() ([]byte, error)) Representation
func NewItem(...Representation) Item // Formats() []Format; Read(Format) ([]byte, error)
func New(...Item) Data; func TextData(string) Data; func URLData(string) (Data, error); func FileData(...string) (Data, error)
// Data methods: Items() []Item; Formats() []Format; Preferred(...Format) (Format, bool);
// Read(Format) ([]byte, error); Files() ([]string, error); URLs() ([]string, error);
// Materialize([]Format) (Data, error); Snapshot() Data

type Offer struct { Formats []Format; Operations, Suggested Operation } // Preferred(...Format) (Format, bool)
type DragOptions struct { Operations Operation; Preview image.Image; Hotspot image.Point; Done func(Result) }
type DropOptions struct { Formats []Format; Operations Operation }
type Drop struct { Data Data; Operation Operation }
type Result struct { Operation Operation; Canceled, Escaped bool; Point image.Point; Err error }
```

### Package `sys/updater`

Import path: `github.com/ekesti/etch/sys/updater` :badge[Signed Ed25519 + VCDIFF]{variant="tip"} · Guide: [CLI Reference & Signed Releases](../guides/tooling-and-testing/cli-reference.md#etch-keygen)

::param-field
+++
name = "updater.Default / updater.New / (*Client).Check"
lang = "go"
type = 'Signed auto-update client with persistent ETag cache & anti-rollback'
+++
`Default()` lazily initializes a `*Client` from build-time `-ldflags -X` metadata injected by `go tool etch build` when `etch.json` configures `"updates"`, wiring `etch.App` relaunch/quit hooks automatically. `Check` verifies Ed25519-signed Envelope v2 manifests, persists ETags (`304 Not Modified`) and monotonic `Sequence` high-water marks in `<CacheDir>/updates/state.json`, and returns `*Update` with localized release notes (`NotesFor`).
::

::param-field
+++
name = "(*Update).Install / (*Client).Availability"
lang = "go"
type = 'Resilient mirror downloads, VCDIFF deltas, and lazy OS swap'
+++
Downloads VCDIFF `.delta` patches (with automatic fallback to signed `.tar.zst`), supports HTTP `Range` resume and mirror failover over HTTPS (plus loopback HTTP for local testing), and verifies signatures and SHA-256 digests before staging. On macOS, `Install` stages the `.app` with zero idle helper processes and swaps lazily on `etch.App.Relaunch()` or `Quit()`. On Windows/Linux, `Availability()` requires `.app-files` next to the installed binary (`UnavailableNotInstalled` otherwise) and performs atomic `swapFiles` with rollback and desktop/uninstall metadata refresh.
::

```go [sys_updater.go]
const (
	DefaultChannel    = "release"
	PrereleaseChannel = "prerelease"
)

var (
	ErrDisabled             error
	ErrManualUpdateRequired error
	ErrRollback             error
)

type Availability uint8 // String() string
const (
	Available Availability = iota
	UnavailableUnconfigured
	UnavailableDev
	UnavailableTranslocated
	UnavailableNotBundle
	UnavailableAppImage
	UnavailableNotInstalled
	UnavailableReadOnly
)

type ManifestQuery struct { Target, Channel, Current, Locale, ETag string }
type ManifestResult struct { Body io.ReadCloser; ETag string; NotModified bool }
type CheckOptions struct { Channel, Locale string }
type Source interface {
	Manifest(ctx context.Context, q ManifestQuery) (ManifestResult, error)
	Open(ctx context.Context, url string, offset int64) (body io.ReadCloser, partial bool, err error)
}

type Options struct {
	Feed, PublicKeys, Target, DefaultChannel string
	CurrentVersion, Identifier               string
	CacheDir, InstallTarget                  string
	HTTPClient                               *http.Client
	Source                                   Source
	IsDev                                    bool
}

func New(opts Options) *Client
func Default() *Client

// *Client methods:
// Availability() Availability; Enabled() bool
// Target() string; CurrentVersion() string
// Channel() string; DefaultChannel() string; SetChannel(ch string)
// SetSource(src Source)
// Check(ctx context.Context, opts CheckOptions) (*Update, error)
// HasPending() bool
// ApplyPendingOnRelaunch(args []string) bool
// ApplyPendingOnQuit()
// TakeLastInstallError() error
// CleanLeftovers()

type Update struct {
	Version, Channel     string
	Sequence             uint64
	Notes                string
	Date                 time.Time
	RequiresManualUpdate bool
	Sources              []string
}
// NotesFor(locale string) string
// Install(ctx context.Context, progress func(downloaded, total int64)) error
```

---

## OS-Specific Escape Hatches (`native/*`)

::callout
+++
type = "note"
title = "Safe cross-platform compilation"
+++
All three `native/*` packages compile on **every** OS; calls on non-matching platforms are safe no-ops or return zero / `false` / `etch.ErrUnsupported`. See [Native Platform](../guides/platform-and-system/native-platform.md).
::

### Package `native/macos`

Import path: `github.com/ekesti/etch/native/macos` :badge[macOS · Stubs Elsewhere]{variant="warning"}

::param-field
+++
name = "macos.Dock / macos.SetActivationPolicy"
lang = "go"
type = 'var Dock *DockController / func SetActivationPolicy(ActivationPolicy)'
+++
Controls macOS Dock visibility, icon, menu, and attention bounces (`Dock.Bounce`/`CancelBounce`), and switches `NSApplicationActivationPolicy` between `Regular`, `Accessory` (menu-bar apps), and `Prohibited`.
::

::param-field
+++
name = "macos.SetWindowActiveAppearance"
lang = "go"
type = 'func(w *etch.Window, active bool)'
+++
Uses private AppKit SPI (`_setForceMainAppearance:`) — **not permitted in Mac App Store submissions**.
::

::param-field
+++
name = "macos.MetalDevice / macos.CreateIOSurfaceRGBA"
lang = "go"
type = 'func MetalDevice() uintptr / func CreateIOSurfaceRGBA(w, h int) uintptr'
+++
Exposes the active `MTLDevice` and `MTLCommandQueue` pointers plus `IOSurfaceRef` allocation, usage polling (`IOSurfaceInUse`), and release helpers for zero-copy GPU texture interop with `gfx/gpu`.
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

### Package `native/windows`

Import path: `github.com/ekesti/etch/native/windows` :badge[Windows · Stubs Elsewhere]{variant="warning"}

::param-field
+++
name = "windows.JumpList / windows.SetThumbBar"
lang = "go"
type = 'var JumpList *JumpListController / func SetThumbBar(win *etch.Window, buttons []ThumbButton) error'
+++
Configures Windows taskbar Jump List tasks (`JumpList.SetTasks`) and DWM taskbar thumbnail toolbar buttons (`SetThumbBar`), alongside Windows backdrop `Vibrancy` constants (`VibrancyMica`, `VibrancyAcrylic`, `VibrancyTabbed`).
::

```go [native_windows.go]
var JumpList = &JumpListController{} // Supported() bool, SetTasks([]JumpListTask) error, Tasks() []JumpListTask
type JumpListTask struct { Title, Description, Path string; Args []string; WorkingDir, IconPath string; IconIndex int }
type ThumbButton struct { Icon []byte; ToolTip string; Disabled, Hidden bool; Click func(*ThumbButton, *etch.Window) }
func SetThumbBar(win *etch.Window, buttons []ThumbButton) error
type Vibrancy = etch.Vibrancy // VibrancyNone, VibrancyMica ("mica"), VibrancyAcrylic ("acrylic"), VibrancyTabbed ("tabbed")
```

### Package `native/linux`

Import path: `github.com/ekesti/etch/native/linux` :badge[Linux · Stubs Elsewhere]{variant="warning"}

::param-field
+++
name = "linux.VulkanHandles / linux.SupportsDMABuf / linux.WithVulkanQueue"
lang = "go"
type = 'func VulkanHandles() (VulkanContext, bool) / func SupportsDMABuf() bool / func WithVulkanQueue(fn func()) error'
+++
Exposes Etch's active Vulkan `Instance`/`PhysicalDevice`/`Device`/`Queue` handles, probes DMA-BUF external-memory support, and serializes external queue submissions safely via `WithVulkanQueue`.
::

```go [native_linux.go]
type VulkanContext struct { Instance, PhysicalDevice, Device, Queue uintptr; QueueFamily uint32 }
func VulkanHandles() (VulkanContext, bool); func SupportsDMABuf() bool; func WithVulkanQueue(fn func()) error
```

---

## Package `i18n`

Import path: `github.com/ekesti/etch/i18n` :badge[CLDR · ICU · Pseudo-l10n]{variant="tip"} · Guide: [i18n & Localization](../guides/platform-and-system/i18n-and-localization.md)

::param-field
+++
name = "i18n.T / i18n.Text / i18n.RegisterCatalog"
lang = "go"
type = 'func T(source string, comment ...string) string'
+++
Message extraction and translation entry points: immediate lookup (`T`), locale-reactive `Text` values (`Literal`, `Dynamic`, `Text.In`), catalog registration (`RegisterCatalog`), BCP 47 locale matching (`Match`, `ResolveIndex`), and pseudo-localization (`PseudoAccents`, `PseudoBidi`).
::

::param-field
+++
name = "i18n.PluralCategory / i18n.FormatNumber / i18n.FormatDate / i18n.FormatRelativeTime"
lang = "go"
type = 'CLDR pluralization & locale-aware formatting functions'
+++
Pure-Go CLDR formatting for plural rules (`PluralCategory`, `PluralCategoryInt`), decimal/compact numbers (`FormatInt`, `FormatNumber`), localized dates/times (`FormatDate`), and relative durations (`FormatRelativeTime`).
::

```go [i18n.go]
type Dir uint8 // DirLTR, DirRTL (+ String() string)
type CatalogInfo struct { Name, Source string; Languages []string; Messages int }
func RegisterCatalog(name, source string, languages []string, messages int); func Catalogs() []CatalogInfo
func Locale() string; func Languages() []string; func Normalize(string) string; func Base(string) string
func Parent(string) string; func Autonym(string) string; func Direction(string) Dir; func IsRTL(string) bool
func Match(preferred, supported []string) string; func ResolveIndex(locale string, supported []string) int

func T(source string, comment ...string) string
type Text struct { /* unexported */ } // IsZero() bool; String() string; In(locale string) string
func Literal(string) Text; func Dynamic(func(locale string) string) Text
const (PseudoAccents = "en-XA"; PseudoBidi = "ar-XB")
func IsPseudo(string) bool; func Pseudo(locale, s string) string

type Plural uint8 // PluralOther, PluralZero, PluralOne, PluralTwo, PluralFew, PluralMany (+ String() string)
func ParsePlural(string) (Plural, bool); func PluralCategories(string) []Plural
func PluralCategory(string, float64) Plural; func PluralCategoryInt(string, int) Plural

type NumberOptions struct { MinFractionDigits, MaxFractionDigits int; HasMaxFractionDigits bool; UseGrouping *bool; Compact bool }
func FormatInt(locale string, n int64) string; func FormatNumber(locale string, v float64, opts NumberOptions) string
type DateStyle uint8 // StyleNone, StyleShort, StyleMedium, StyleLong, StyleFull
type DateOptions struct{ Date, Time DateStyle; Skeleton string; HourCycle int }
func FormatDate(locale string, t time.Time, opts DateOptions) string
type RelativeTimeUnit uint8  // RelativeSecond, Minute, Hour, Day, Week, Month, Year
type RelativeTimeStyle uint8 // RelativeLong, RelativeShort, RelativeNarrow
type RelativeTimeOptions struct{ Auto bool; Style RelativeTimeStyle }
func FormatRelativeTime(locale string, value float64, unit RelativeTimeUnit, opts RelativeTimeOptions) string
```

---

## See Also

- [API Reference Hub & Conventions](./index.md) · [Package Map & Import Rules](./packages.md)
- [Core & UI API Reference](./etch-and-ui-api.md) · [Motion & UITest API Reference](./motion-and-testing-api.md)
- [L3 Kit API Reference](./kit-api.md)
- [Graphics, Shaders & GPU IO Guides](../guides/graphics-and-shaders/index.md) · [Platform, System & Localization Guides](../guides/platform-and-system/index.md)
