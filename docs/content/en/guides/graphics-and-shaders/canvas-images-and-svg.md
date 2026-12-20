+++
title = "Canvas, Images & SVG"
description = "Retained 2D ui.Canvas drawing, 128 MiB LRU GPU image cache with UploadImage and ui.Task + ui.Image, pure-Go gfx/svg vector compilation, and gfx/geom primitives."
+++

# Canvas, Images & SVG

Three graphics workflows alongside declarative `ui.Handle` nodes, all sharing DIP-space primitives from `ekesti.dev/etch/gfx/geom`:
- **`ui.Canvas`** :badge[Retained 2D]{variant="accent"} — encodes GPU primitives into a per-node retained scene segment (`Handle.Draw`, `Handle.DrawOver`).
- **`ui.Image`** :badge[128 MiB LRU]{variant="info"} — decoded raster bitmaps managed by Etch's per-surface `ImageCache` (pair with `ui.Task` + `c.Resources().UploadImage` for async decoding).
- **`ui.SVG` / `gfx/svg`** :badge[Pure Go]{variant="tip"} — zero-dependency SVG parser, CSS cascade, and GPU curve emitter.

```go [imports.go]
import (
	"bytes"
	"context"
	_ "embed"
	"image"
	_ "image/jpeg"
	_ "image/png"

	"ekesti.dev/etch"
	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/gpu"
	"ekesti.dev/etch/gfx/svg"
	"ekesti.dev/etch/ui"
)
```

---

## Geometry (`gfx/geom`)

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `geom.Point` | `struct { X, Y float64 }` | 2D point in DIPs. |
| `geom.Size` | `struct { W, H float64 }` | 2D extent in DIPs. |
| `geom.Insets` | `struct { Top, Right, Bottom, Left float64 }` | Edge insets in DIPs. |
| `geom.RectF` | `struct { X, Y, W, H float64 }` | Fractional rectangle in DIPs. |
| `geom.Transform2D` | `[6]float32` (`[a, b, c, d, tx, ty]`) | 2D affine matrix `(x, y) → (ax+cy+tx, bx+dy+ty)`. |

### `RectF` & `Transform2D` Methods

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `RectF.Contains` | `(x, y float64) bool` | Half-open `[X, X+W) × [Y, Y+H)`. |
| `RectF.Empty` | `() bool` | `true` when `W <= 0 \|\| H <= 0`. |
| `RectF.Center` | `() geom.Point` | `(X + W*0.5, Y + H*0.5)`. |
| `RectF.Inset` | `(in geom.Insets) geom.RectF` | Shrinks by `in`, clamping `W`/`H` at `0`. |
| `RectF.Intersect` | `(other geom.RectF) geom.RectF` | Overlap, or zero `RectF{}` if disjoint. |
| `RectF.Union` | `(other geom.RectF) geom.RectF` | Bounding rect ignoring empty inputs. |
| `RectF.Offset` | `(dx, dy float64) geom.RectF` | Translates by `(dx, dy)`. |
| `Identity` / `Translate` / `Scale` / `Rotate` | `(args) geom.Transform2D` | Constructors (`Rotate` takes radians). |
| `Transform2D.Mul` / `Invert` | `(other)` / `() (Transform2D, bool)` | Matrix composition and inverse. |
| `Transform2D.Apply` / `TransformRect` | `(x, y float32)` / `(r RectF) RectF` | Point mapping and tight axis-aligned AABB. |
| `IsAxisAligned` / `IsUnitTranslation` | `() bool` | Fast-path predicates. |

---

## Retained Drawing (`ui.Canvas`)

Unchanged nodes reuse their retained scene segment with zero callback invocations. Passing `nil` detaches the callback and frees its segment.

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `Handle.Draw` | `(fn func(*ui.Canvas, geom.RectF)) ui.Handle` | Renders **before** children (after node bg/border). Use `ui.Box(c).Draw(fn)` for a standalone canvas box. |
| `Handle.DrawOver` | `(fn func(*ui.Canvas, geom.RectF)) ui.Handle` | Renders **after** children inside node clip/layer. |

### Zero-Layout Redraws (`Ref.RequestDraw`)

For live waveforms, charts, or crosshairs whose bounds don't change, bind a `ui.Ref` and call `ref.RequestDraw()` (goroutine-safe; skips builder and layout):

```go [waveform.go]
func WaveformPanel(c *ui.Ctx, samples *AtomicSamples) ui.Handle {
	canvasRef := ui.Use[ui.Ref](c)

	return ui.Box(c).Draw(func(cv *ui.Canvas, r geom.RectF) {
		cv.PushClip(r)
		defer cv.PopClip()

		cv.FillRoundedRect(r, [4]float32{8, 8, 8, 8}, ui.RGBA(0.08, 0.09, 0.12, 1))

		var pb svg.PathBuilder
		pts := samples.Snapshot()
		for i, v := range pts {
			x := float32(r.X) + float32(i)/float32(max(len(pts)-1, 1))*float32(r.W)
			y := float32(r.Y+r.H*0.5) - v*float32(r.H*0.4)
			if i == 0 {
				pb.MoveTo(x, y)
			} else {
				pb.LineTo(x, y)
			}
		}
		cv.StrokePath(pb.Build(), svg.StrokeStyle{
			Width: 2,
			Cap:   svg.CapRound,
			Join:  svg.JoinRound,
		}, ui.RGBA(0.35, 0.78, 1.0, 1))
	}).Ref(canvasRef).Size(ui.Fill, ui.Px(140))
}
```

### `ui.Canvas` Reference

Frame state: `cv.Now() time.Duration` (monotonic timestamp), `cv.Scale() float32` (display scale factor). Always balance every `Push*` with `defer cv.Pop*()`.

#### State Stacks

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `PushTranslate` / `PushScale` / `PushRotate` | `(dx, dy)` / `(sx, sy)` / `(rad float32)` | Push transform; balance with `PopTransform()`. |
| `PushTransform` / `PopTransform` | `(m geom.Transform2D)` / `()` | Push/pop arbitrary affine matrix. |
| `PushClip` / `PopClip` | `(r geom.RectF)` / `()` | Axis-aligned rectangular clip. |
| `PushRoundedClip` | `(r geom.RectF, radii [4]float32)` | Per-corner `[TL, TR, BR, BL]` clip (uniform radii use fast SDF). |
| `PushOpacity` / `PopOpacity` | `(opacity float32)` / `()` | Multiplies per-draw alpha inline (zero offscreen layer). |
| `PushLayer` / `PopLayer` | `(opacity float32, blend ui.BlendMode)` / `()` | Isolated compositing layer (TBDR tile SRAM or IMR L2 scratch). |
| `PunchHole` | `(dst geom.RectF, radii [4]float32)` | Clears `dst` to transparent via `BlendDstIn` to reveal OS vibrancy/native views. |

Supported `ui.BlendMode` values: `BlendNormal`, `BlendMultiply`, `BlendScreen`, `BlendOverlay`, `BlendDarken`, `BlendLighten`, `BlendColorDodge`, `BlendColorBurn`, `BlendHardLight`, `BlendSoftLight`, `BlendDifference`, `BlendExclusion`, `BlendHue`, `BlendSaturation`, `BlendColor`, `BlendLuminosity`, `BlendPlus`, `BlendSrcIn`, `BlendDstIn`, `BlendSrcOut`, `BlendPlusLighter`.

::callout{type="tip" title="PushOpacity vs. PushLayer"}
Use `PushOpacity` whenever shapes don't overlap — zero offscreen render target. Use `PushLayer` only when overlapping shapes must flatten before blending.
::

#### Primitives, Vectors, Text & Textures

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `FillRect` | `(r geom.RectF, col ui.Color)` | Solid (optionally transformed) rectangle. |
| `FillRoundedRect` | `(r geom.RectF, radii [4]float32, col ui.Color)` | Analytic circular SDF rounded rectangle. |
| `FillCircle` | `(cx, cy, radius float32, col ui.Color)` | Analytic circle. |
| `FillBrush` | `(r geom.RectF, radii [4]float32, br ui.Brush)` | Linear, radial, or conic gradient (`SpreadPad`/`Repeat`/`Reflect`, `MixOklab`/`SRGB`). |
| `Border` | `(r geom.RectF, radii [4]float32, width float32, col ui.Color)` | Uniform analytic rounded stroke. |
| `Shadow` | `(r geom.RectF, radii [4]float32, sh ui.Shadow)` | Outer or inner (`Inset: true`) analytic shadow. |
| `Line` | `(p0, p1 [2]float32, width float32, col ui.Color)` | Straight segment (diagonal uses rotated rect). |
| `FillPath` | `(p svg.Path, rule svg.FillRule, col ui.Color)` | GPU curve fill (`FillNonZero` / `FillEvenOdd`); interned by 64-bit `p.Hash()`. |
| `FillPathBrush` | `(p svg.Path, rule svg.FillRule, br ui.Brush)` | Gradient-filled vector path via curve alpha mask. |
| `StrokePath` | `(p svg.Path, st svg.StrokeStyle, col ui.Color)` | Expands stroke (`p.ExpandStroke`) and fills contour on GPU. |
| `DrawSVG` | `(doc *svg.Doc, dst geom.RectF, opts ...svg.DrawOptions)` | Emits compiled `*svg.Doc` (auto-attaches view's `text.System` shaper). |
| `DrawText` | `(x, y float32, layout *text.Layout, col ui.Color)` | Draws shaped layout (atlas for body sizes, outlines for large display). |
| `DrawTextColored` | `(x, y float32, l *text.Layout, def ui.Color, spans []ui.TextColorSpan)` | Per-rune foreground spans (O(log N) binary search when sorted/disjoint). |
| `DrawImage` | `(dst geom.RectF, img gpu.ImageHandle, uv geom.RectF, tint ui.Color, radius float32)` | Zero `uv` = full `{0,0,1,1}`; zero `tint` = white. |
| `DrawTexture` | `(dst geom.RectF, tex gpu.TextureHandle, uv geom.RectF, tint ui.Color, radius float32, filterNearest bool)` | Draws external texture with linear or nearest filtering. |
| `DrawShader` | `(dst geom.RectF, shader gpu.ShaderSource, opts ...ui.ShaderOpts)` | Draws AOT `ShaderAsset` or `MaterialHandle` with uniforms and `Tex0..Tex3`. |

::callout{type="note" title="Squircle & bevel corners inside Canvas"}
`FillRoundedRect` and `PushRoundedClip` use circular SDF arcs. For `CornerContinuous` (squircle) or `CornerBevel`, apply `CornerStyle` + `Clip(ui.ClipRounded)` on the host `ui.Handle`, or draw an `svg.Path`.
::

---

## Images & 128 MiB LRU Cache

Every surface owns an `ImageCache` capped at :hl[128 MiB]{color="blue"} (`DefaultImageCacheBudget`) and :hl[65,535]{color="red"} `uint16` slots. Both `c.Resources()` (safe across frames) and `*ui.View` expose:

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `UploadImage` | `(img image.Image) (gpu.ImageHandle, error)` | Converts to premultiplied RGBA8 (zero-copy fast path for packed `*image.RGBA` at `(0,0)`). |
| `UploadImageBytes` | `(w, h int, data []byte, fmt gpu.TextureFormat) (gpu.ImageHandle, error)` | Tightly packed `RGBA8Premul`/`BGRA8Premul` (`len(data) == w*h*4`). |
| `DeleteImage` | `(h gpu.ImageHandle) bool` | Frees handle slot from `ImageCache`. |

::callout{type="warning" title="Two UploadImage lifecycle traps"}
1. Calling `view.UploadImage` before `etch.NewWindow` attaches `view.Content()` fails with `errViewNotAttached`.
2. Never retain `*ui.Ctx` across frames — capture `res := c.Resources()` for `ui.Use` disposers. Never call `UploadImage` unconditionally inside a builder.
::

### Embedded Assets (`//go:embed`) & Async Loading

Blank-import `_ "image/png"` / `_ "image/jpeg"` for `image.Decode`.

:::tabs{group="embed-image" label="Embedded image loading strategy"}
::tab{label="ui.Task + ui.Image (Recommended)" value="async" badge="Auto Cleanup"}
Decode off the UI thread with `ui.Task`, upload via goroutine-safe `c.Resources().UploadImage`, and release the `ImageCache` handle deterministically in a `ui.Use[T]` `Dispose()` hook on unmount:

```go [assets/logo.go]
//go:embed logo.png
var logoPNG []byte

type asyncLogo struct {
	res    ui.Resources
	handle ui.State[gpu.ImageHandle]
	failed ui.State[bool]
}

func (a *asyncLogo) Dispose() {
	if h := a.handle.Peek(); h.Valid() && a.res != nil {
		a.res.DeleteImage(h)
	}
}

func AppLogo(c *ui.Ctx) ui.Handle {
	res := c.Resources()
	st := ui.Use[asyncLogo](c)
	st.res = res

	ui.Task(c, "embed:logo", func(ctx context.Context) {
		img, _, err := image.Decode(bytes.NewReader(logoPNG))
		if err != nil || ctx.Err() != nil {
			st.failed.Set(true)
			return
		}
		h, err := res.UploadImage(img)
		if err != nil {
			st.failed.Set(true)
			return
		}
		if ctx.Err() != nil {
			res.DeleteImage(h)
			return
		}
		if prev := st.handle.Peek(); prev.Valid() {
			res.DeleteImage(prev)
		}
		st.handle.Set(h)
	})

	return ui.Box(c).Size(ui.Px(96), ui.Px(96)).Body(func() {
		ui.Scope(c, func(c *ui.Ctx) {
			if h := st.handle.Get(c); h.Valid() {
				ui.Image(c, h, ui.ImageOpts{
					Width:  96,
					Height: 96,
					Fit:    ui.ImageFitContain,
					Alt:    "Application logo",
				})
				return
			}
			if st.failed.Get(c) {
				ui.Box(c).Fill().Center().Body(func() { ui.Text(c, "Failed") })
				return
			}
			ui.Box(c).Fill().Radius(10).Bg(ui.RGBA(1, 1, 1, 0.06))
		})
	})
}
```
::
::tab{label="Preload After NewWindow" value="preload" badge="Frame 1"}
```go [main.go]
//go:embed hero.png
var heroPNG []byte

func openMainWindow() {
	heroHandle := ui.NewState[gpu.ImageHandle](gpu.ImageHandle{})
	view := ui.New(func(c *ui.Ctx) {
		if h := heroHandle.Get(c); h.Valid() {
			ui.Image(c, h, ui.ImageOpts{Width: 320, Height: 180, Fit: ui.ImageFitCover})
		}
	})

	win, err := etch.NewWindow(etch.WindowOptions{
		Title: "Gallery", Width: 800, Height: 600, Content: view.Content(),
	})
	if err != nil {
		log.Fatal(err)
	}

	if img, _, err := image.Decode(bytes.NewReader(heroPNG)); err == nil {
		if h, uerr := view.UploadImage(img); uerr == nil {
			heroHandle.Set(h)
			win.OnClosed(func() { view.DeleteImage(h) })
		}
	}
}
```
::
:::

### `ui.ImageOpts` & `ui.ImageFit`

::param-field{name="Width / Height" type="float32" default="0"}
Target box size in DIPs.
::

::param-field{name="Fit" type="ui.ImageFit" default="ui.ImageFitContain"}
`ImageFitContain`, `ImageFitCover` (crops via UV), `ImageFitFill`, `ImageFitNone`, or `ImageFitScaleDown`.
::

::param-field{name="Radius" type="float32" default="0"}
Uniform corner radius in DIPs.
::

::param-field{name="Tint" type="ui.Color" default="zero"}
Zero leaves pixels untinted.
::

::param-field{name="Alt" type="string" default="\"\""}
Attaches `ui.Access{Role: input.RoleImage, Label: Alt}`.
::

---

## Pure-Go SVG (`gfx/svg` & `ui.SVG`)

`ekesti.dev/etch/gfx/svg` compiles SVG XML into a flat, immutable, goroutine-safe `*svg.Doc` for zero-alloc emission onto the GPU curve pipeline:

::blueprint
+++
label = "gfx/svg pipeline: XML parses into DOM, runs CSS cascade, compiles to immutable svg.Doc IR, and emits zero-alloc curve commands into the GPU CurveTable"
grid = [56, 12]
parts = [
  { id = "xml", at = [0.5, 4], size = [8.5, 4], label = "SVG XML", note = "//go:embed bytes" },
  { id = "dom", at = [12, 4], size = [8.5, 4], label = "DOM Parser", note = "zero deps" },
  { id = "css", at = [23.5, 4], size = [8.5, 4], label = "CSS Cascade", note = "Parse only" },
  { id = "doc", at = [35, 4], size = [8.5, 4], label = "*svg.Doc IR", note = "immutable · cached", accent = true },
  { id = "gpu", at = [46.5, 4], size = [9, 4], label = "CurveTable", note = "zero-alloc emit", fill = "solid" },
]
wires = [
  { from = "xml.e", to = "dom.w", style = "signal" },
  { from = "dom.e", to = "css.w", style = "signal" },
  { from = "css.e", to = "doc.w", style = "signal" },
  { from = "doc.e", to = "gpu.w", style = "signal" },
]
notes = [
  { to = "css", at = [23.5, 1.4], text = "ParseBasic skips <style>, <text>, <marker>" },
  { to = "doc", at = [35, 10.2], text = "Parse once at init; share across windows" },
]
+++
::

```go [icon_button.go]
//go:embed icons/sparkle.svg
var sparkleSVGBytes []byte

var sparkleIcon = svg.MustParseBasic(sparkleSVGBytes)

func IconButton(c *ui.Ctx, accent ui.Color) ui.Handle {
	return ui.Box(c).PadAll(8).Body(func() {
		ui.SVG(c, sparkleIcon, ui.SVGOpts{
			Width: 20, Height: 20, CurrentColor: accent, Fit: svg.FitContain, Alt: "Enhance",
		})
	})
}
```

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `svg.Parse` / `MustParse` | `(data []byte) (*svg.Doc, error)` | Full SVG: `<style>`, `@media (prefers-color-scheme: dark)`, `<text>`, `<marker>`, `<use>`, `<clipPath>`, gradients. |
| `svg.ParseBasic` / `MustParseBasic` | `(data []byte) (*svg.Doc, error)` | Fast icon path: presentation attributes + inline `style=""` only. |
| `Doc.Size` / `ViewBox` | `() (w, h float32)` / `() geom.RectF` | Intrinsic dimensions and resolved `viewBox`. |
| `Doc.UsesCurrentColor` / `UsesColorScheme` / `HasText` | `() bool` | Feature flags for tinting, dark IR, and text shaping. |
| `Doc.OpCount` / `PathCount` | `() int` | Compiled IR stats. |
| `Doc.Unsupported` | `() []string` | Sorted list of omitted constructs (`<filter>`, `<mask>`, `<pattern>`, `<foreignobject>`, `<image>`, `<textpath>`, `<switch>`, `var()`). |

### `ui.SVGOpts`

::param-field{name="Width / Height" type="float32" default="doc.Size()"}
Setting one preserves aspect ratio; setting neither uses `doc.Size()` (default `300×150` if unspecified).
::

::param-field{name="CurrentColor / Tint" type="ui.Color" default="zero"}
`CurrentColor` resolves CSS `currentColor`; non-transparent `Tint` overrides all paints preserving alpha.
::

::param-field{name="Dark" type="bool" default="false"}
Selects the compiled `@media (prefers-color-scheme: dark)` IR when present.
::

::param-field{name="Fit" type="svg.FitMode" default="svg.FitContain"}
`FitContain`, `FitCover`, `FitFill`, `FitNone`, or `FitScaleDown`.
::

::param-field{name="Alt / TestID" type="string" default="\"\""}
Accessibility label and `ui/uitest` selector ID.
::

### Programmatic Paths & Strokes

```go [paths.go]
var pb svg.PathBuilder
pb.MoveTo(10, 40)
pb.CubicTo(30, 5, 70, 5, 90, 40)
pb.Close()
curve := pb.Build() // precomputes Bounds() and 64-bit Hash()

cmds, err := svg.ParsePath("M 4 12 L 10 18 L 20 6")
checkPath := svg.WrapPath(cmds)
rounded := svg.WrapPath(svg.RectPath(0, 0, 80, 40, 8, 8))
ring := svg.WrapPath(svg.CirclePath(40, 40, 24))
```

`svg.StrokeStyle` supports caps (`CapButt`/`Round`/`Square`), joins (`JoinMiter`/`Round`/`Bevel`), `MiterLimit`, `DashArray`, and `DashOffset`. For static complex strokes, precompute `expanded := path.ExpandStroke(st)` once and draw with `cv.FillPath(expanded, svg.FillNonZero, col)`.

---

## See Also

- [Custom Shaders & AOT WGSL](./shaders-wgsl-aot.md) · [External Textures & GPU IO](./external-textures-gpu-io.md) · [GPU Backends & Performance](./backends-and-performance.md)
- [Styling & Chrome](../core/styling-and-chrome.md) · [Text & Rich Text](../core/text-and-rich-text.md) · [GFX, Sys & Native API Reference](../../reference/gfx-sys-native-api.md)
