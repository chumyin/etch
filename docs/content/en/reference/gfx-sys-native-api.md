+++
title = "Graphics, System, Native & i18n API Reference"
nav_title = "Graphics, Sys, Native & i18n"
description = "Source-verified symbol reference for gfx/{geom,gpu,svg,text}, all 11 sys/* packages, native/{macos,windows,linux}, and i18n."
badge = "gfx · sys · native"
+++

# Graphics, System, Native & i18n API Reference

Source-verified symbol reference for graphics (`gfx/*`), system services (`sys/*`), OS escape hatches (`native/*`), and localization (`i18n`) :badge[CGO_ENABLED=0]{variant="info"} :badge[19 Packages]{variant="accent"}.

| Package | Tier | Key Symbols |
| :--- | :--- | :--- |
| [`gfx/geom`](#gfxgeom) | Leaf | `Point`, `Size`, `Insets`, `RectF`, `Transform2D` |
| [`gfx/gpu`](#gfxgpu) | GPU | `ImageHandle`, `MaterialHandle`, `TextureHandle`, `ShaderAsset`, `MaterialDesc`, `ExternalTextureDesc` |
| [`gfx/svg`](#gfxsvg) | Graphics | `Doc`, `Parse`, `NewDoc`, `DrawOptions`, `Op`, `Path`, `PathBuilder`, `StrokeStyle`, `Paint` |
| [`gfx/text`](#gfxtext) | Graphics | `System`, `Style`, `Span`, `Params`, `Layout`, `Source`, `DocLayout`, `Boundaries` |
| [`sys/clipboard`](#sysclipboard) | System | `Read`, `Write`, `ReadText`, `WriteText`, `Watch`, `Options`, `ErrChanged` |
| [`sys/dialog`](#sysdialog) | System | `Open`, `Save`, `SaveCopy`, `Message`, `Error`, `FileFilter` |
| [`sys/input`](#sysinput) | System | `Key`, `KeyCode`, `Modifiers`, `ModPrimary`, `Cursor`, `TextInputClient`, `AccessRole` |
| [`sys/locale`](#syslocale) | System | `Locale`, `IsRTL`, `Languages`, `CurrentRegion`, `SetLocale`, `OnLocaleChanged` |
| [`sys/menu`](#sysmenu) | System | `Menu`, `MenuItem`, `MenuRole`, `SetAppMenu`, `SetWindowMenu`, `PopupAt` |
| [`sys/paths`](#syspaths) | System | `Name`, `Get`, `Set` |
| [`sys/shell`](#sysshell) | System | `OpenExternal`, `Tray`, `Notification`, `GlobalShortcut`, `Power`, `Network`, `Secrets` |
| [`sys/spelling`](#sysspelling) | System | `Available`, `Check`, `Guesses`, `Correction`, `LearnWord`, `Predict` |
| [`sys/theme`](#systheme) | System | `Mode`, `IsDark`, `SetSource`, `Preferences`, `WindowButtons`, `OnUpdated` |
| [`sys/transfer`](#systransfer) | Leaf | `Format`, `Operation`, `Representation`, `Bytes`, `Lazy`, `Item`, `Data`, `DragOptions` |
| [`sys/updater`](#sysupdater) | System | `Default`, `New`, `Client`, `Options`, `Availability`, `CheckOptions`, `Update`, `Source` |
| [`native/macos`](#nativemacos) / [`windows`](#nativewindows) / [`linux`](#nativelinux) | Native | `Dock`, `Vibrancy*`, `MetalDevice`, `CreateIOSurface*`, `JumpList`, `SetThumbBar`, `VulkanHandles` |
| [`i18n`](#i18n) | Localization | `Locale`, `T`, `Text`, `Plural`, `FormatInt`, `FormatNumber`, `FormatDate`, `FormatRelativeTime` |

---

## `gfx/geom`

`ekesti.dev/etch/gfx/geom` · :badge[Leaf · Zero Module Deps]{variant="tip"} · [Canvas & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)

Pure stdlib 2D geometry primitives (`Point`, `Size`, `Insets`, `RectF`) and affine matrices (`Transform2D`) in logical DIPs.

```go [gfx_geom.go]
type Point struct{ X, Y float64 }
type Size struct{ W, H float64 }
type Insets struct{ Top, Right, Bottom, Left float64 }
type RectF struct{ X, Y, W, H float64 }
// Center() Point; Contains(x, y float64) bool; Empty() bool;
// Inset(Insets) RectF; Intersect(RectF) RectF; Offset(dx, dy float64) RectF; Union(RectF) RectF

// 2D affine matrix [a, b, c, d, tx, ty]: (x, y) -> (a*x + c*y + tx, b*x + d*y + ty)
type Transform2D [6]float32
func Identity() Transform2D; func Translate(tx, ty float32) Transform2D
func Scale(sx, sy float32) Transform2D; func Rotate(rad float32) Transform2D
// Apply(x, y float32) (float32, float32); Mul(Transform2D) Transform2D;
// Invert() (Transform2D, bool); IsAxisAligned() bool; IsUnitTranslation() bool; TransformRect(RectF) RectF
```

---

## `gfx/gpu`

`ekesti.dev/etch/gfx/gpu` · :badge[GPU Resources]{variant="accent"} · [WGSL Shaders](../guides/graphics-and-shaders/shaders-wgsl-aot.md)

Opaque generational GPU handles, AOT-compiled `ShaderAsset` containers, runtime `MaterialDesc`, and zero-copy `ExternalTextureDesc` descriptors.

::callout
+++
type = "warning"
title = "Shader fallback cap & unwired 1.0 fields"
+++
- Always pass a **package-level function** to `ShaderAsset.WithSoftware(fn)` (never an inline closure) to avoid exhausting the global registry cap (:hl[65,535 slots]{color="amber"}).
- :hl[`ExternalTextureDesc.HasKeyedMutex` / `KeyedMutexKey` are unwired in 1.0]{color="amber"} (forward-compat only).
- `OnRelease` runs after the **3-frame GPU retire fence** — never assume synchronous execution or a specific thread.
::

### Key Configuration Fields

#### `MaterialDesc`

::param-field
+++
name = "BlendMode / ExpectsTextures / ReadsBackdrop"
type = "MaterialBlendMode / int / bool"
default = "MaterialBlendPremul / 0 / false"
+++
Blend mode (`Premul`, `Opaque`, `Add`), expected texture slot count (`0..MaxCustomTextures`), and backdrop sampling toggle.
::

::param-field
+++
name = "MSLSource / MTLLib / SPIRV / HLSLSource / DXIL"
type = "string / []byte"
+++
Backend shader payloads; supply `SoftwareFrag` for CPU fallback (`uitest.BackendSoftware` / `ctl screenshot`).
::

#### `ExternalTextureDesc`

::param-field
+++
name = "Kind / Format / ColorSpace / Range"
type = "ExternalHandleKind / TextureFormat / YCbCrColorSpace / YCbCrRange"
+++
Selects native handle (`IOSurface`, `MTLTexture`, `DMABuf`, `VkImage`, `DXGIShared`, `SoftwareBuffer`) and texel layout (`RGBA8Premul`, `BGRA8Premul`, `NV12`, `I420`).
::

::param-field
+++
name = "Width / Height"
type = "int"
+++
Physical texel dimensions.
::

::param-field
+++
name = "HasKeyedMutex / KeyedMutexKey"
type = "bool / uint64"
+++
Forward-compatibility fields for D3D12 keyed-mutex sync; **unwired in 1.0**.
::

### Full API Surface

```go [gfx_gpu.go]
const MaxCustomTextures = 4
type BackendKind uint8 // BackendSoftware, BackendMetal, BackendVulkan, BackendD3D12 (+ String)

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
// Valid() bool; Name() string; Hash() uint64; BlendMode() MaterialBlendMode;
// ExpectsTextures() int; ReadsBackdrop() bool; WithSoftware(func(CustomFragInput) [4]float32) ShaderAsset

type MaterialBlendMode uint8 // MaterialBlendPremul, MaterialBlendOpaque, MaterialBlendAdd (+ String)
type CustomFragInput struct {
	UV, LocalPx, SizePx [2]float32; Color, U0, U1, U2 [4]float32
	SampleTex0, SampleTex1, SampleTex2, SampleTex3 func(u, v float32) [4]float32
}
type MaterialDesc struct {
	Name, EntryPoint string; BlendMode MaterialBlendMode; ExpectsTextures int; ReadsBackdrop bool
	MSLSource string; MTLLib []byte; SPIRV []byte; HLSLSource string; DXIL []byte
	SoftwareFrag func(CustomFragInput) [4]float32; OnRelease func()
}

type ExternalHandleKind uint8 // ExternalHandleNone, ExternalHandleIOSurface, ExternalHandleMTLTexture,
                              // ExternalHandleDMABuf, ExternalHandleVkImage, ExternalHandleDXGIShared,
                              // ExternalHandleSoftwareBuffer (+ String)
type TextureFormat uint8   // TexFormatRGBA8Premul, TexFormatBGRA8Premul, TexFormatNV12, TexFormatI420 (+ IsYCbCr, Planes, String)
type YCbCrColorSpace uint8 // YCbCrBT709, YCbCrBT601, YCbCrBT2020 (+ String)
type YCbCrRange uint8      // YCbCrRangeLimited, YCbCrRangeFull (+ String)
type ExternalTextureDesc struct {
	Kind ExternalHandleKind; Width, Height int
	Format TextureFormat; ColorSpace YCbCrColorSpace; Range YCbCrRange; BackendHint BackendKind
	Handle, AuxHandle uintptr; FD int32; PlaneCount int; Strides, Offsets [4]uint32; DRMModifier uint64
	KeyedMutexKey uint64; HasKeyedMutex bool // forward-compat; unwired in 1.0
	SyncFence uintptr; SyncValue uint64
	CPUPixels []byte; CPUStride int; CPUChroma []byte; CPUChromaStride int; CPUChromaV []byte; OnRelease func()
}
```

---

## `gfx/svg`

`ekesti.dev/etch/gfx/svg` · :badge[Pure Go SVG]{variant="tip"} · [Canvas & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)

Pure-Go SVG parser, CSS cascade, programmatic `*svg.Doc` builder, and vector path/stroke/paint compiler producing immutable `*svg.Doc` and `svg.Path` values.

### Full API Surface

```go [gfx_svg.go]
type Doc struct { /* unexported */ }
func Parse(data []byte) (*Doc, error); func MustParse(data []byte) *Doc
func ParseBasic(data []byte) (*Doc, error); func MustParseBasic(data []byte) *Doc
func NewDoc(w, h float32, ops ...DocOp) *Doc; func NewDocWith(cfg DocConfig, ops ...DocOp) *Doc
// Size() (w, h float32); ViewBox() geom.RectF; OpCount() int; PathCount() int;
// HasText() bool; UsesColorScheme() bool; UsesCurrentColor() bool; Unsupported() []string;
// FitTransform(geom.RectF, DrawOptions) geom.Transform2D;
// Emit(geom.RectF, DrawOptions, func(*Op)); EmitWith(geom.Transform2D, DrawOptions, func(*Op))

type DocPaint struct { Color [4]float32; CurrentColor bool; Opacity float32; HasOpacity bool }
func CurrentColorPaint() DocPaint; func CurrentColorPaintAlpha(alpha float32) DocPaint
func SolidPaint(premulRGBA [4]float32) DocPaint
type DocOp struct {
	Kind OpKind; Path Path; FillRule FillRule; Stroke StrokeStyle; NonScaling bool
	Paint DocPaint; Transform geom.Transform2D; Rect geom.RectF; Radii [4]float32; Opacity float32
}
func FillOp(path Path, paint DocPaint, rule ...FillRule) DocOp
func StrokeOp(path Path, style StrokeStyle, paint DocPaint) DocOp
func TransformOp(m geom.Transform2D) DocOp; func PopTransformOp() DocOp
func OpacityOp(opacity float32) DocOp; func PopOpacityOp() DocOp
func ClipRectOp(rect geom.RectF, radii ...[4]float32) DocOp; func PopClipOp() DocOp
type DocConfig struct { ViewBox geom.RectF; Width, Height float32; Align Align; MeetOrSlice MeetOrSlice; DarkOps []DocOp }

type FitMode uint8 // FitContain, FitCover, FitFill, FitNone, FitScaleDown
type TextStyle struct { Family string; Size float32; Weight int; Italic bool; LetterSpacing float32 }
type TextShaper interface { Layout(content string, style TextStyle) *text.Layout }
func NewTextSystemShaper(sys *text.System) TextShaper
type DrawOptions struct {
	CurrentColor [4]float32; HasCurrentColor bool; OverrideColor [4]float32; HasOverride bool
	Dark bool; Fit FitMode; AlignX, AlignY float32; HasAlign bool; StrokeWidth float32; TextShaper TextShaper
}

type OpKind uint8 // OpPushTransform, OpPopTransform, OpPushClip, OpPopClip,
                  // OpPushOpacity, OpPopOpacity, OpFillPath, OpStrokePath, OpDrawText
type Op struct {
	Kind OpKind; Transform geom.Transform2D; Rect geom.RectF; Radii [4]float32; Opacity float32
	Path Path; FillRule FillRule; Stroke StrokeStyle; Paint Paint; TextX, TextY float32; TextLayout *text.Layout
}
// (*Op).ExpandStroke() Path — concurrency-safe, bounded (8 widths/op) cached stroke expansion on *Doc

type PathOp uint8   // PathMove, PathLine, PathQuad, PathCubic, PathClose
type FillRule uint8 // FillNonZero, FillEvenOdd
type LineCap uint8  // CapButt, CapRound, CapSquare
type LineJoin uint8 // JoinMiter, JoinRound, JoinBevel
type PathCmd struct { Op PathOp; X0, Y0, X1, Y1, X2, Y2 float32 }
type Path struct { /* unexported */ }
func WrapPath(cmds []PathCmd) Path
// Empty() bool; Len() int; At(int) PathCmd; Bounds() geom.RectF; Hash() uint64; ExpandStroke(StrokeStyle) Path

type PathBuilder struct { /* unexported */ }
// MoveTo(x, y float32); LineTo(x, y float32); QuadTo(cx, cy, x, y float32);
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
// StopCount() int; StopAt(int) PaintStop; LinearEndpoints() (p0, p1 [2]float32); RadialCircle() ([2]float32, float32, float32)

type Align uint8       // AlignXMidYMid, AlignNone, AlignX{Min,Mid,Max}Y{Min,Mid,Max}
type MeetOrSlice uint8 // AspectMeet, AspectSlice
func ParsePreserveAspectRatio(s string) (Align, MeetOrSlice, bool)
func ViewBoxTransform(vb, dst geom.RectF, align Align, mos MeetOrSlice) geom.Transform2D
func ParseTransform(s string) (geom.Transform2D, error)
```

---

## `gfx/text`

`ekesti.dev/etch/gfx/text` · :badge[Native Shaping]{variant="accent"} :badge[Goroutine-Safe System]{variant="tip"} · [Text & Rich Text](../guides/core/text-and-rich-text.md)

Native CoreText/DirectWrite/Pango text shaping, paragraph layout, caret/selection geometry, glyph outlines, incremental `Source`, and viewport-windowed `DocLayout`.

### Key Configuration Fields

#### `text.Style`

::param-field
+++
name = "Family / Size / Weight"
type = "string / float32 / int"
default = '"" (system UI) / 14 / 400'
+++
Comma-separated font families, DIP font size, and weight (`100..900`).
::

::param-field
+++
name = "LineHeight / LetterSpacing / Features / Lang / TabSize"
type = "float32 / string"
+++
Line-height multiplier (`0` = font default), extra DIP tracking, OpenType feature tags (e.g., `"tnum, liga=0"`), BCP 47 tag, and tab stop width.
::

### Full API Surface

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
	Family string; Size float32; Weight int; Italic bool
	LineHeight, LetterSpacing float32; Features, Lang string; TabSize float32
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

func Shared() *System; func New() *System; func RegisterAppFont(data []byte, family string) error
type System interface { // concrete *System (goroutine-safe)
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

type CaretPosition struct{ Index int; Affinity Affinity }
type Range struct{ Start, End int }; type Rect struct{ X, Y, W, H float32 }
type Glyph struct { Font *Font; ID uint32; Size, X, Y, Advance float32; RTL, Object bool; Cluster, Runes int }
type Line struct {
	X, Y, Width, Height, Baseline, Ascent, Descent, GlyphYOffset float32
	RTL bool; Start, End, GlyphClusterOffset int; Glyphs []Glyph
} // GlyphY(Glyph) float32; GlyphCluster(Glyph) int
type Layout struct { Params Params; Runes []rune; Lines []Line; Width, Height float32; Truncated bool }
// LineAt(int) int; Caret(int) (x, y, h float32); CaretLine(CaretPosition) int; CaretAt(CaretPosition) (x, y, h float32);
// IndexAt(x, y float32) int; PositionAt(x, y float32) CaretPosition; MoveCaret(CaretPosition, int) CaretPosition;
// NextGrapheme(int) int; Selection(int, int) []Rect; SelectionOn(int, int, bool) []Rect;
// SelectionVisual(int, int, bool) []Rect; SelectionRanges(CaretPosition, CaretPosition) []Range;
// AppendSelection([]Rect, int, int, bool) []Rect; AppendLineRangeRects([]Rect, int, int, int) []Rect

type PathOp uint8 // PathMove, PathLine, PathQuad, PathCubic, PathClose
type PathSeg struct{ Op PathOp; Pts [3][2]float32 }; func GlyphPath(f *Font, id uint32) []PathSeg

func NewSource(initial string) *Source
type Source interface { // concrete *Source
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
type DocLayout interface { // concrete *DocLayout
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
// Reset([]rune); GraphemeOffsets() []int; NextGrapheme(int) int; PrevGrapheme(int) int;
// NextWord(int) int; PrevWord(int) int; WordAt(int) (start, end int)
func IsCombiningMark(r rune) bool; func IsWordRune(r rune) bool; func StandsAlone(r rune) bool; func WordBoundary(a, b rune) bool
```

---

## `sys/clipboard`

`ekesti.dev/etch/sys/clipboard` · :badge[System]{variant="info"} :badge[Goroutine-Safe]{variant="tip"} · [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

Multi-format OS clipboard read/write (eager or lazy `transfer.Data`), sensitive `Concealed` writes, and external change watching.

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

---

## `sys/dialog`

`ekesti.dev/etch/sys/dialog` · :badge[System]{variant="info"} :badge[Goroutine-Safe]{variant="tip"} · [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

Native OS file/directory open, save, save-copy, and modal alert/confirmation dialogs (sheet-attached when `Parent` is set).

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

---

## `sys/input`

`ekesti.dev/etch/sys/input` · :badge[Frozen 1.x IME/A11y]{variant="info"} · [Input & Focus](../guides/core/input-focus-and-dnd.md)

Cross-platform keycodes, `ModPrimary`, cursors, frozen 1.x UTF-16 `TextInputClient` IME protocol, and 63-role WAI-ARIA accessibility taxonomy.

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
// Tabular() bool; Ranged() bool; Live() (string, bool)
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

---

## `sys/locale`

`ekesti.dev/etch/sys/locale` · :badge[System]{variant="info"} :badge[Goroutine-Safe]{variant="tip"} · [i18n & Localization](../guides/platform-and-system/i18n-and-localization.md)

Active BCP 47 locale, preferred languages, RTL flag, regional weekday/hour-cycle settings, overrides, and change listeners.

```go [sys_locale.go]
type Region struct { Locale string; FirstWeekday time.Weekday; HourCycle int }
func Locale() string; func ChosenLocale() string; func IsRTL() bool
func Languages() []string; func PreferredLanguages() []string; func CurrentRegion() Region
func SetLanguages(tags ...string) error; func SetLocale(tag string) error
func OnLocaleChanged(fn func(locale string)) (off func()); func OnRegionChanged(fn func(Region)) (off func())
```

---

## `sys/menu`

`ekesti.dev/etch/sys/menu` · :badge[System]{variant="info"} :badge[Thread-Safe Mutation]{variant="tip"} · [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

Declarative native OS app menus (macOS), window menus (Windows/Linux), and context menus with thread-safe live item mutators.

```go [sys_menu.go]
func AppMenuSupported() bool; func WindowMenuSupported() bool
func AppMenu() *Menu; func SetAppMenu(m *Menu); func WindowMenu(w *etch.Window) *Menu; func SetWindowMenu(w *etch.Window, m *Menu)

func NewMenu(items []*MenuItem) *Menu
// Items() []*MenuItem; ItemByID(string) *MenuItem; Append(...*MenuItem);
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
// Thread-safe *MenuItem methods:
// GetLabel, SetLabel, GetSubtitle, SetSubtitle, GetBadge, SetBadge,
// SetBadgeAlign, SetBadgeShape, SetBadgeColor, SetBadgeTextColor,
// SetAccelerator, SetIcon, IsEnabled, SetEnabled, IsVisible, SetVisible, IsChecked, SetChecked
```

---

## `sys/paths`

`ekesti.dev/etch/sys/paths` · :badge[System]{variant="info"} :badge[Goroutine-Safe]{variant="tip"} · [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

Resolves and overrides OS-standard application and user directories.

```go [sys_paths.go]
type Name string // Home, AppData, UserData, Cache, Logs, Resources, Temp, Exe, Desktop, Documents, Downloads, Music, Pictures, Videos
func Get(name Name) (string, error)
func Set(name Name, path string)
```

---

## `sys/shell`

`ekesti.dev/etch/sys/shell` · :badge[System]{variant="info"} :badge[Capability Probes]{variant="tip"} · [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

OS desktop shell services: URL/file launch, Trash, icons, recent docs, login items, URL schemes, single-instance locks, tray, notifications, global shortcuts, power, network, and keychain (`Secrets`, max 2,560 bytes).

```go [sys_shell.go]
// Capability probes (all func() bool): TraySupported, NotificationsSupported, GlobalShortcutsSupported,
// LoginItemSupported, RecentDocumentsSupported, SecretsSupported, TrashSupported, PreviewItemSupported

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
// Destroy(); Anchor() *etch.TrayAnchor; Bounds() etch.Rectangle; Dark() bool;
// Menu() *menu.Menu; SetMenu(*menu.Menu); PopUpMenu(); SetIcon(png []byte, template bool) error;
// SetTitle(string); SetToolTip(string); OnClick(func()) func(); OnRightClick(func()) func(); OnAppearanceChange(func()) func()

var ErrNotificationsDenied error
type NotificationSender struct{ ID, Name string; Avatar []byte }
type NotificationOptions struct { ID, Title, Subtitle, Body string; Silent bool; Group string; Image []byte; Sender *NotificationSender }
func NewNotification(opts NotificationOptions) *Notification; func ClearNotifications()
// ID() string; Show() error; ShowContext(context.Context) error; Close(); OnClick(func()) func()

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

---

## `sys/spelling`

`ekesti.dev/etch/sys/spelling` · :badge[macOS · No-Op Elsewhere]{variant="warning"} · [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

Native `NSSpellChecker` bindings on macOS; safe no-ops returning `Available() == false` on Windows and Linux.

```go [sys_spelling.go]
type Issue struct { From, To int; Grammar bool; Description string }
func Available() bool; func Check(text string, grammar bool) []Issue
func Guesses(text string, from, to int) []string; func Correction(text string, from, to int) string
func CorrectsAutomatically() bool; func LearnWord(string); func UnlearnWord(string); func HasLearnedWord(string) bool
func PredictsInline() bool; func Predict(text string, at int, cb func(string))
```

---

## `sys/theme`

`ekesti.dev/etch/sys/theme` · :badge[System]{variant="info"} :badge[Goroutine-Safe]{variant="tip"} · [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)

Effective/OS appearance (`IsDark`/`SystemIsDark`), mode overrides, accent and accessibility `Prefs`, window button layout, and change observers.

```go [sys_theme.go]
type Mode string // System, Light, Dark
type Prefs struct { Accent color.NRGBA; ReduceMotion, ReduceTransparency, HighContrast bool; TextScale float64 }
type WindowButton string // WindowButtonClose, WindowButtonMinimize, WindowButtonMaximize
type ButtonLayout struct { Start, End []WindowButton } // Empty() bool; Has(WindowButton) bool
func IsDark() bool; func SystemIsDark() bool; func Source() Mode; func SetSource(Mode)
func Preferences() Prefs; func WindowButtons() ButtonLayout; func OnUpdated(func()) (off func())
```

---

## `sys/transfer`

`ekesti.dev/etch/sys/transfer` · :badge[Leaf · Zero Module Deps]{variant="tip"} · [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)

Pure stdlib drag-and-drop and clipboard payload types (`Bytes`, panic-recovered `Lazy`, `Item`, `Data`, `DragOptions`, `Drop`, `Result`).

```go [sys_transfer.go]
var ErrFormat, ErrProviderPanic error
type Format string // Text, HTML, URIList, FileList, PNG, Markdown
func PreferredFormat(offered []Format, preferred ...Format) (Format, bool)
type Operation uint8 // None (0), Copy (1), Move (2); Allowed() Operation
func Negotiate(source, destination, suggested Operation) Operation

func Bytes(Format, []byte) Representation; func Lazy(Format, func() ([]byte, error)) Representation
func NewItem(...Representation) Item // Formats() []Format; Read(Format) ([]byte, error)
func New(...Item) Data; func TextData(string) Data; func URLData(string) (Data, error); func FileData(...string) (Data, error)
// Items() []Item; Formats() []Format; Preferred(...Format) (Format, bool);
// Read(Format) ([]byte, error); Files() ([]string, error); URLs() ([]string, error);
// Materialize([]Format) (Data, error); Snapshot() Data

type Offer struct { Formats []Format; Operations, Suggested Operation } // Preferred(...Format) (Format, bool)
type DragOptions struct { Operations Operation; Preview image.Image; Hotspot image.Point; Done func(Result) }
type DropOptions struct { Formats []Format; Operations Operation }
type Drop struct { Data Data; Operation Operation }
type Result struct { Operation Operation; Canceled, Escaped bool; Point image.Point; Err error }
```

---

## `sys/updater`

`ekesti.dev/etch/sys/updater` · :badge[Signed Ed25519 + VCDIFF]{variant="tip"} · [CLI Reference & Signed Releases](../guides/tooling-and-testing/cli-reference.md#etch-keygen)

Ed25519 Envelope v2 auto-updater with persistent ETag caching, anti-rollback `Sequence` high-water marks, VCDIFF `.delta` downloads (with `.tar.zst` fallback and HTTP `Range` resume), and lazy macOS / atomic Windows & Linux swaps.

### Key Configuration Fields

#### `updater.Options`

::param-field
+++
name = "Feed / PublicKeys / Target"
type = "string"
+++
HTTPS update feed URL (or loopback HTTP for local testing), trusted Ed25519 public keys, and target triple. Injected automatically into `Default()` by `go tool etch build` when `etch.json` configures `"updates"`.
::

::param-field
+++
name = "DefaultChannel"
type = "string"
default = '"release"'
+++
`DefaultChannel` (`"release"`) or `PrereleaseChannel` (`"prerelease"`).
::

::param-field
+++
name = "CacheDir / InstallTarget / Source"
type = "string / Source"
+++
Persists ETags and `Sequence` state in `<CacheDir>/updates/state.json`. On Windows/Linux, `Availability()` requires `.app-files` next to the binary (`UnavailableNotInstalled` otherwise).
::

### Full API Surface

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
// *Client: Availability() Availability; Enabled() bool; Target() string; CurrentVersion() string;
// Channel() string; DefaultChannel() string; SetChannel(string); SetSource(Source);
// Check(context.Context, CheckOptions) (*Update, error); HasPending() bool;
// ApplyPendingOnRelaunch([]string) bool; ApplyPendingOnQuit(); TakeLastInstallError() error; CleanLeftovers()

type Update struct {
	Version, Channel string; Sequence uint64; Notes string; Date time.Time
	RequiresManualUpdate bool; Sources []string
}
// NotesFor(locale string) string; Install(ctx context.Context, progress func(downloaded, total int64)) error
```

---

## `native/macos`

`ekesti.dev/etch/native/macos` · :badge[macOS · Stubs Elsewhere]{variant="warning"} · [Native Platform](../guides/platform-and-system/native-platform.md)

AppKit Dock/activation policy controls, macOS `Vibrancy` constants, and Metal/`IOSurfaceRef` interop (compiles as safe stubs on other OSes).

::callout
+++
type = "warning"
title = "Mac App Store restriction"
+++
:hl[`SetWindowActiveAppearance` uses private AppKit SPI (`_setForceMainAppearance:`)]{color="red"} and is **not permitted** in Mac App Store submissions.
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

`ekesti.dev/etch/native/windows` · :badge[Windows · Stubs Elsewhere]{variant="warning"} · [Native Platform](../guides/platform-and-system/native-platform.md)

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

`ekesti.dev/etch/native/linux` · :badge[Linux · Stubs Elsewhere]{variant="warning"} · [Native Platform](../guides/platform-and-system/native-platform.md)

Active Vulkan instance/device/queue handles, DMA-BUF capability probe, and serialized queue execution helper (safe stubs elsewhere).

```go [native_linux.go]
type VulkanContext struct { Instance, PhysicalDevice, Device, Queue uintptr; QueueFamily uint32 }
func VulkanHandles() (VulkanContext, bool)
func SupportsDMABuf() bool
func WithVulkanQueue(fn func()) error
```

---

## `i18n`

`ekesti.dev/etch/i18n` · :badge[CLDR · ICU]{variant="tip"} :badge[Pseudo-l10n]{variant="info"} · [i18n & Localization](../guides/platform-and-system/i18n-and-localization.md)

Pure-Go message catalog registration, BCP 47 locale matching, CLDR pluralization, number/date/relative-time formatting, and pseudo-localization.

```go [i18n.go]
type Dir uint8 // DirLTR, DirRTL (+ String)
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

type Plural uint8 // PluralOther, PluralZero, PluralOne, PluralTwo, PluralFew, PluralMany (+ String)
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

## See Also

- [Overview & Conventions](./index.md) · [Package Map](./packages.md) · [Core & UI API](./etch-and-ui-api.md) · [Motion & UITest API](./motion-and-testing-api.md) · [L3 Kit API](./kit-api.md)
