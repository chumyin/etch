+++
title = "Canvas, Images & SVG"
description = "Retained 2D ui.Canvas drawing, 128 MiB LRU GPU image cache with UploadImage and ui.AsyncImage, pure-Go gfx/svg vector compilation, and gfx/geom primitives."
+++

# Canvas, Images & SVG

Etch provides three complementary graphics workflows alongside standard declarative UI nodes:

1. **`ui.Canvas`** :badge[Retained 2D]{variant="accent"} — custom 2D drawing callbacks (`Handle.Draw`, `Handle.DrawOver`, `ui.Draw`) that emit directly into the retained GPU scene graph.
2. **Images (`ui.Image`, `ui.AsyncImage`)** :badge[128 MiB LRU]{variant="info"} — retained raster textures managed by Etch's 128 MiB LRU GPU image cache via `UploadImage` and `UploadImageBytes`.
3. **Vector SVG (`ui.SVG`, `gfx/svg`)** :badge[Pure Go]{variant="tip"} — a pure-Go, zero-dependency SVG parser, CSS cascade engine, path/stroke compiler, and GPU curve renderer.

All three share the pure-Go geometry primitives in `gfx/geom`.

```go [imports.go]
import (
	"bytes"
	"context"
	_ "embed"
	"image"
	_ "image/jpeg" // register JPEG decoder for image.Decode
	_ "image/png"  // register PNG decoder for image.Decode

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/ui"
)
```

---

## Geometry Primitives (`gfx/geom`)

`github.com/ekesti/etch/gfx/geom` defines DIP-space (device-independent pixel) geometry types used across layout, hit-testing, `Canvas`, and `svg`.

### Core Types

| Type | Fields | Purpose |
| :--- | :--- | :--- |
| `geom.Point` | `X, Y float64` | 2D point in DIPs. |
| `geom.Size` | `W, H float64` | 2D extent in DIPs. |
| `geom.Insets` | `Top, Right, Bottom, Left float64` | Edge padding or margin insets in DIPs. |
| `geom.RectF` | `X, Y, W, H float64` | Fractional rectangle in DIPs. |
| `geom.Transform2D` | `[6]float32` (`[a, b, c, d, tx, ty]`) | 2D affine matrix mapping `(x, y) → (a*x + c*y + tx, b*x + d*y + ty)`. |

### `geom.RectF` Methods

- `Contains(x, y float64) bool` — half-open check `x ∈ [X, X+W)` and `y ∈ [Y, Y+H)`.
- `Empty() bool` — true when `W <= 0 || H <= 0`.
- `Center() Point` — midpoint `(X + W*0.5, Y + H*0.5)`.
- `Inset(in Insets) RectF` — shrinks by `in`, clamping `W` and `H` at zero.
- `Intersect(other RectF) RectF` — overlapping rectangle, or zero `RectF{}` if disjoint.
- `Union(other RectF) RectF` — smallest bounding rectangle containing both (ignores empty inputs).
- `Offset(dx, dy float64) RectF` — translates by `(dx, dy)`.

### `geom.Transform2D` Constructors & Methods

- Constructors: `geom.Identity()`, `geom.Translate(tx, ty float32)`, `geom.Scale(sx, sy float32)`, `geom.Rotate(rad float32)`.
- Composition & inverse: `t.Mul(other)`, `t.Invert() (Transform2D, bool)`.
- Mapping: `t.Apply(x, y float32) (float32, float32)`, `t.TransformRect(r RectF) RectF` (computes the tight axis-aligned bounding box under any rotation/skew).
- Fast-path predicates: `t.IsAxisAligned() bool` (`b == 0 && c == 0 && a >= 0 && d >= 0`), `t.IsUnitTranslation() bool`.

---

## Retained Custom Drawing (`ui.Canvas`)

Unlike immediate-mode software canvases that allocate a dedicated bitmap per widget, `ui.Canvas` encodes GPU primitives directly into a **retained scene segment** owned by the node. When a node is not dirty, Etch reuses its already-encoded segment with zero callback invocations.

### Attaching Draw Callbacks

| API | Render Order | Notes |
| :--- | :--- | :--- |
| `ui.Draw(c, fn)` | Convenience for `ui.Box(c).Draw(fn)` | Creates an empty layout box with a custom draw callback. |
| `h.Draw(fn func(*ui.Canvas, geom.RectF))` | **Before** `h`'s children (after `h`'s own background/border) | Ideal for custom chart backgrounds, grids, or standalone canvas widgets. |
| `h.DrawOver(fn func(*ui.Canvas, geom.RectF))` | **After** `h`'s children, inside `h`'s clip/layer | Ideal for selection marquees, crosshairs, debug overlays, or drop indicators. |

The `rect geom.RectF` argument passed to `fn` is the node's resolved layout rectangle in surface DIPs. Passing `nil` detaches the callback and frees its retained segment.

### Zero-Layout Redraws with `Ref.RequestDraw`

When only canvas visuals change (for example, a live oscilloscope, waveform, or hover crosshair) and the node's layout bounds did not change, avoid rebuilding the UI tree. Bind a `ui.Ref` to the node and call `ref.RequestDraw()` (or `view.RequestDraw(key)`):

```go [waveform.go]
import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/ui"
)

func WaveformPanel(c *ui.Ctx, samples *AtomicSamples) ui.Handle {
	canvasRef := ui.UseRef(c)

	// Background producer or animation tick can safely call canvasRef.RequestDraw()
	// from any goroutine — it re-emits only this node's Draw/DrawOver segment
	// without running layout or rebuilding scopes.
	return ui.Draw(c, func(cv *ui.Canvas, r geom.RectF) {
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

::callout
+++
type = "note"
title = "Goroutine-safe zero-rebuild redraw"
+++
`(*ui.Ref).RequestDraw()` is goroutine-safe and schedules a zero-rebuild commit of the node's `Draw`/`DrawOver` hook without touching the UI arena or key index.
::

### Complete `ui.Canvas` Method Reference

#### Frame Timing & Scale

- `cv.Now() time.Duration` — monotonic frame timestamp for time-driven visuals.
- `cv.Scale() float32` — current display scale factor (e.g., `2.0` on Retina / HiDPI displays).

#### State Stacks (Transforms, Clips, Opacity, Layers)

Always pair every `Push*` with its matching `Pop*` (idiomatically via `defer`).

| Method | Description |
| :--- | :--- |
| `PushTranslate(dx, dy float32)` | Pushes a translation transform onto the local transform stack. |
| `PushScale(sx, sy float32)` | Pushes a scale transform. |
| `PushRotate(rad float32)` | Pushes a rotation transform (radians). |
| `PushTransform(m geom.Transform2D)` | Pushes an arbitrary 2D affine matrix. |
| `PopTransform()` | Pops the most recent transform. |
| `PushClip(r geom.RectF)` | Pushes an axis-aligned rectangular clip. |
| `PushRoundedClip(r geom.RectF, radii [4]float32)` | Pushes a per-corner rounded clip (`[TL, TR, BR, BL]` in DIPs; uniform radii take a fast SDF path). |
| `PopClip()` | Pops the most recent clip. |
| `PushOpacity(opacity float32)` | Multiplies subsequent primitive colors/tints by `clamp01(opacity)` without allocating an offscreen layer. |
| `PopOpacity()` | Restores the previous opacity multiplier. |
| `PushLayer(opacity float32, blend ui.BlendMode)` | Pushes an **isolated compositing layer** (group opacity + Porter-Duff/W3C blend mode). |
| `PopLayer()` | Composites and pops the most recent isolated layer. |
| `PunchHole(dst geom.RectF, radii [4]float32)` | Clears `dst` (optionally rounded) to transparent `RGBA(0,0,0,0)` via `BlendDstIn` + inverted alpha mask — useful to reveal native OS vibrancy or an embedded view. |

::callout
+++
type = "tip"
title = "PushOpacity vs. PushLayer"
+++
`PushOpacity` scales each draw call's alpha individually (zero offscreen cost; overlapping shapes show through each other). `PushLayer` isolates a subtree into a transient layer target (on-chip Tile-SRAM on Metal TBDR or L2 scratch atlas on IMR) so overlapping shapes flatten before blending.
::

#### Supported `ui.BlendMode` Values

`BlendNormal`, `BlendMultiply`, `BlendScreen`, `BlendOverlay`, `BlendDarken`, `BlendLighten`, `BlendColorDodge`, `BlendColorBurn`, `BlendHardLight`, `BlendSoftLight`, `BlendDifference`, `BlendExclusion`, `BlendHue`, `BlendSaturation`, `BlendColor`, `BlendLuminosity`, `BlendPlus`, `BlendSrcIn`, `BlendDstIn`, `BlendSrcOut`, `BlendPlusLighter`.

#### Shapes, Gradients, Borders, Shadows & Lines

| Method | Description |
| :--- | :--- |
| `FillRect(r geom.RectF, col ui.Color)` | Solid axis-aligned (or transformed) rectangle. |
| `FillRoundedRect(r geom.RectF, radii [4]float32, col ui.Color)` | Analytic SDF rounded rectangle (`radii` = `[TL, TR, BR, BL]`). |
| `FillCircle(cx, cy, radius float32, col ui.Color)` | Analytic circle centered at `(cx, cy)`. |
| `FillBrush(r geom.RectF, radii [4]float32, br ui.Brush)` | Gradient-filled (rounded) rectangle supporting `LinearGradient`, `LinearGradientPoints`, `RadialGradient`, and `ConicGradient` with `SpreadPad` / `SpreadRepeat` / `SpreadReflect` and `MixOklab` / `MixSRGB`. |
| `Border(r geom.RectF, radii [4]float32, width float32, col ui.Color)` | Analytic rounded border stroke of uniform `width` DIPs. |
| `Shadow(r geom.RectF, radii [4]float32, sh ui.Shadow)` | Analytic outer or inner (`sh.Inset: true`) box shadow with `Blur`, `Spread`, `OffsetX`, `OffsetY`. |
| `Line(p0, p1 [2]float32, width float32, col ui.Color)` | Straight segment of thickness `width` DIPs (axis-aligned lines emit directly; diagonal lines use a rotated rect). |

::callout
+++
type = "note"
title = "Corner Styles (Squircle / Bevel)"
+++
Declarative `ui.Handle` nodes support `h.CornerStyle(ui.CornerCircular)`, `ui.CornerContinuous` (G2 superellipse squircle), and `ui.CornerBevel` (G0 chamfer) across backgrounds, borders, `ClipRounded`, and `MaterialShader`. Inside `Canvas`, `FillRoundedRect` and `PushRoundedClip` use circular SDF arcs; for custom squircle/bevel shapes inside `Canvas`, either style the host `Handle` with `CornerStyle` + `Clip(ui.ClipRounded)` or draw an explicit `svg.Path`.
::

#### Vector Paths & Curves

| Method | Description |
| :--- | :--- |
| `FillPath(p svg.Path, rule svg.FillRule, col ui.Color)` | GPU-evaluated quadratic/cubic curve fill using `svg.FillNonZero` or `svg.FillEvenOdd`. |
| `FillPathBrush(p svg.Path, rule svg.FillRule, br ui.Brush)` | Gradient-filled vector path (internally masks a brush fill with the curve's alpha mask layer). |
| `StrokePath(p svg.Path, st svg.StrokeStyle, col ui.Color)` | Expands `p` with caps, joins, miter limit, and dashes (`p.ExpandStroke(st)`), then fills the contour on GPU. |
| `DrawSVG(doc *svg.Doc, dst geom.RectF, opts ...svg.DrawOptions)` | Emits a compiled `*svg.Doc` directly into `dst`, automatically attaching the view's `text.System` shaper for `<text>` elements if `opts.TextShaper == nil`. |

Paths are interned by their precomputed 64-bit geometric `p.Hash()` into the view's `CurveTable`, so repeated draws of the same path share GPU curve-band data in O(1).

#### Text, Images, External Textures & Shaders

| Method | Description |
| :--- | :--- |
| `DrawText(x, y float32, layout *text.Layout, col ui.Color)` | Draws a pre-shaped `*text.Layout` at `(x, y)` in DIPs (uses glyph atlas for body sizes and vector outlines automatically for large display text). |
| `DrawTextColored(x, y float32, layout *text.Layout, defaultCol ui.Color, spans []ui.TextColorSpan)` | Renders a shaped `*text.Layout` with per-rune foreground color spans (`Start`, `End`, `Color`). Disjoint sorted spans take an O(log N) binary-search path. |
| `DrawImage(dst geom.RectF, img gpu.ImageHandle, uv geom.RectF, tint ui.Color, radius float32)` | Draws an uploaded image handle into `dst`. Zero `uv` defaults to `{0, 0, 1, 1}`; zero `tint` defaults to opaque white; `radius > 0` applies rounded corners. |
| `DrawTexture(dst geom.RectF, tex gpu.TextureHandle, uv geom.RectF, tint ui.Color, radius float32, filterNearest bool)` | Draws a registered external GPU/CPU texture handle into `dst` with linear or nearest filtering. |
| `DrawShader(dst geom.RectF, shader gpu.ShaderSource, opts ...ui.ShaderOpts)` | Draws an AOT-compiled [`gpu.ShaderAsset`](./shaders-wgsl-aot.md) or manually registered `gpu.MaterialHandle` with uniforms, corner radii, backdrop blur, and up to 4 external textures (`Tex0..Tex3`). |

---

## Images & Retained GPU Image Cache

Etch stores decoded raster images in a per-surface `ImageCache` bounded by a **128 MiB** LRU byte budget (`DefaultImageCacheBudget`), tracked by lightweight generational handles (`gpu.ImageHandle`).

### Uploading & Deleting Images

Both `*ui.Ctx` (inside builders) and `*ui.View` expose identical image lifecycle methods:

```go [image_upload.go]
// Upload any standard Go image.Image (PNG, JPEG, WebP, etc.).
// Automatically converts non-premultiplied or arbitrary formats to premultiplied RGBA8.
// Fast-paths tightly-packed *image.RGBA at origin (0,0) with zero extra copy.
imgHandle, err := c.UploadImage(decodedImg)

// Upload tightly-packed premultiplied RGBA8 or BGRA8 bytes directly.
// len(data) MUST equal w * h * 4.
// Only gpu.TexFormatRGBA8Premul and gpu.TexFormatBGRA8Premul are accepted.
imgHandle, err := c.UploadImageBytes(w, h, pixels, gpu.TexFormatRGBA8Premul)

// Release an image handle when no longer needed.
c.DeleteImage(imgHandle)
```

::callout
+++
type = "warning"
title = "Two Important UploadImage Lifecycle Traps"
+++
1. **`errViewNotAttached` before window creation:** Calling `view.UploadImage` or `view.UploadImageBytes` *before* `etch.NewWindow` attaches `view.Content()` fails immediately with `errViewNotAttached` (`"ui: view is not attached to a surface"`).
2. **No `c.View()` accessor:** `*ui.Ctx` does not expose a `View()` method and must never be stored across frames — so a `ui.Use` disposer inside a component cannot call `DeleteImage` unless you plumb `*ui.View` in manually.

**Never call `UploadImage` unconditionally on every frame inside a builder.** For component-scoped images (including `//go:embed` PNG/JPEG assets), use `ui.AsyncImage`, which handles decoding, cache pinning, and automatic `Dispose()` on unmount. For app-wide preloaded handles, call `view.UploadImage` inside `etch.App.WhenReady` *after* `etch.NewWindow` attaches the view.
::

### Declarative `ui.Image`

```go [image_widget.go]
ui.Image(c, photoHandle, ui.ImageOpts{
	Width:  240,
	Height: 160,
	Fit:    ui.ImageFitCover,
	Radius: 12,
	Tint:   ui.Color{}, // zero = untinted
	Alt:    "Mountain lake at sunrise",
})
```

### Embedded Raster Assets (`//go:embed` PNG / JPEG)

Remember to blank-import `_ "image/png"` (and/or `_ "image/jpeg"`) so Go's standard `image.Decode` recognizes your embedded bytes.

:::tabs{group="embed-image" label="Embedded image loading strategy"}
::tab{label="Component-Scoped (ui.AsyncImage)" value="async" badge="Recommended"}
Zero boilerplate — no `*ui.View` plumbing required, automatic LRU pinning while mounted, and automatic `DeleteImage` cleanup on unmount:

```go [assets/logo.go]
package assets

import (
	"bytes"
	"context"
	_ "embed"
	"image"
	_ "image/png"

	"github.com/ekesti/etch/ui"
)

//go:embed logo.png
var logoPNG []byte

func AppLogo(c *ui.Ctx) ui.Handle {
	return ui.AsyncImage(c, "embed:logo", func(ctx context.Context) (image.Image, error) {
		img, _, err := image.Decode(bytes.NewReader(logoPNG))
		return img, err
	}, ui.AsyncImageOpts{
		Width:  96,
		Height: 96,
		Fit:    ui.ImageFitContain,
		Alt:    "Application logo",
	})
}
```
::
::tab{label="App-Wide Preloaded (After NewWindow)" value="preload"}
When you want a synchronous `gpu.ImageHandle` ready on frame 1 (for example to draw inside `Canvas.DrawImage` or share across multiple views in a window), upload inside `etch.App.WhenReady` **after** `etch.NewWindow` has attached `view.Content()`:

```go [main.go]
package main

import (
	"bytes"
	_ "embed"
	"image"
	_ "image/png"
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/ui"
)

//go:embed hero.png
var heroPNG []byte

func openMainWindow() {
	heroHandle := ui.NewState[gpu.ImageHandle](gpu.ImageHandle{})
	view := ui.New(func(c *ui.Ctx) {
		if h := heroHandle.Get(c); h.Valid() {
			ui.Image(c, h, ui.ImageOpts{Width: 320, Height: 180, Fit: ui.ImageFitCover})
		}
	})

	// 1. Attach view to a window FIRST (so view.surf is initialized).
	win, err := etch.NewWindow(etch.WindowOptions{
		Title:   "Gallery",
		Width:   800,
		Height:  600,
		Content: view.Content(),
	})
	if err != nil {
		log.Fatal(err)
	}

	// 2. Now view.UploadImage succeeds; clean up when the window closes.
	img, _, err := image.Decode(bytes.NewReader(heroPNG))
	if err == nil {
		if h, uerr := view.UploadImage(img); uerr == nil {
			heroHandle.Set(h)
			win.OnClosed(func() { view.DeleteImage(h) })
		}
	}
}
```
::
:::

#### `ui.ImageFit` Modes

| Mode | Behavior |
| :--- | :--- |
| `ui.ImageFitContain` :badge[Default]{variant="default"} | Scales proportionally so the entire image fits inside the box (letterboxed/centered). |
| `ui.ImageFitCover` | Scales proportionally to fill the entire box, cropping overflow via UV sub-rect. |
| `ui.ImageFitFill` | Stretches width and height independently to fill the box. |
| `ui.ImageFitNone` | Renders at 1:1 natural size, centered and cropped if larger than the box. |
| `ui.ImageFitScaleDown` | Behaves like `ImageFitNone` if the image fits naturally, otherwise `ImageFitContain`. |

If `Alt` is set, `ui.Image` automatically attaches `ui.Access{Role: input.RoleImage, Label: o.Alt}` to the node's accessibility tree.

### Asynchronous Loading with `ui.AsyncImage`

`ui.AsyncImage` runs a `ui.Task` keyed by `key` on a background goroutine, decodes into premultiplied RGBA8, pins the entry in the surface's `ImageCache`, and unpins/removes the old handle automatically when `key` changes or the scope unmounts:

```go [async_image.go]
ui.AsyncImage(c, imageURL, func(ctx context.Context) (image.Image, error) {
	return fetchAndDecode(ctx, imageURL)
}, ui.AsyncImageOpts{
	Width:  180,
	Height: 120,
	Fit:    ui.ImageFitCover,
	Radius: 10,
	Alt:    "Document preview",
	Placeholder: func(c *ui.Ctx) ui.Handle {
		return ui.Box(c).Size(ui.Px(180), ui.Px(120)).Radius(10).Bg(ui.RGBA(1, 1, 1, 0.06))
	},
	Error: func(c *ui.Ctx, err error) ui.Handle {
		return ui.Box(c).Size(ui.Px(180), ui.Px(120)).Radius(10).
			Center().Body(func() { ui.Text(c, "Failed to load") })
	},
})
```

---

## Pure-Go Vector SVG (`gfx/svg` & `ui.SVG`)

`github.com/ekesti/etch/gfx/svg` is a pure-Go, zero-dependency SVG parser and compiler that lowers SVG documents into a flat, immutable, goroutine-safe `*svg.Doc` IR ready for **zero-allocation emission** onto Etch's GPU curve pipeline.

```mermaid
flowchart LR
    XML["SVG XML Bytes"] --> DOM["DOM Parser<br/>(max 128 depth, 100k nodes)"]
    DOM --> CSS["CSS Cascade<br/>(tag/#id/.class, combinators,<br/>@media prefers-color-scheme)"]
    CSS --> COMP["IR Compiler<br/>(Paths, Strokes, Gradients,<br/>Clips, &lt;use&gt;, &lt;marker&gt;, &lt;text&gt;)"]
    COMP --> DOC["Immutable *svg.Doc<br/>(Light + optional Dark IR ops)"]
    DOC --> EMIT["ui.SVG / cv.DrawSVG<br/>(0-alloc Emit → GPU CurveTable)"]
```

### Parsing Once, Rendering Everywhere

Parse SVGs once (for example at package init from `//go:embed` bytes or in a cache), then pass the immutable `*svg.Doc` to `ui.SVG` or `cv.DrawSVG` freely across windows and goroutines:

```go [icon_button.go]
//go:embed icons/sparkle.svg
var sparkleSVGBytes []byte

var sparkleIcon = svg.MustParseBasic(sparkleSVGBytes)

func IconButton(c *ui.Ctx, accent ui.Color) ui.Handle {
	return ui.Box(c).PadAll(8).Body(func() {
		ui.SVG(c, sparkleIcon, ui.SVGOpts{
			Width:        20,
			Height:       20,
			CurrentColor: accent,
			Fit:          svg.FitContain,
			Alt:          "Enhance",
		})
	})
}
```

#### `Parse` vs. `ParseBasic`

| Constructor | Scope | When to Use |
| :--- | :--- | :--- |
| `svg.Parse(data)` / `svg.MustParse(data)` | Full SVG: DOM, `<style>` CSS stylesheets, `@media (prefers-color-scheme: dark)`, `<text>`, `<marker>`, `<use>`, `<clipPath>`, gradients. | Diagrams, illustrations, themed brand artwork, SVGs exported from Figma/Illustrator with `<style>` blocks. |
| `svg.ParseBasic(data)` / `svg.MustParseBasic(data)` | Fast-path icon parser: presentation attributes + inline `style=""` without `<style>` sheets, `<text>`, or `<marker>` evaluation. | UI icon sets (Lucide, SF-style icons, monochrome/duotone glyphs). |

### Declarative `ui.SVG` & `ui.SVGOpts`

```go [svg_opts.go]
type SVGOpts struct {
	Width, Height      float32
	CurrentColor, Tint Color       // Tint overrides all paints (preserving alpha) when non-transparent
	Dark               bool        // Selects @media (prefers-color-scheme: dark) compiled IR when present
	Fit                svg.FitMode // FitContain (default), FitCover, FitFill, FitNone, FitScaleDown
	Alt, TestID        string
}
```

::param-field
+++
name = "Width / Height"
type = 'float32'
default = "doc.Size()"
+++
Automatic aspect-ratio sizing: both set uses exact `Width × Height`; only `Width` computes `Height = Width * natH / natW`; only `Height` computes `Width = Height * natW / natH`; neither uses `doc.Size()` (defaulting to `300×150` per SVG spec if neither `width`/`height` nor `viewBox` is specified).
::

::param-field
+++
name = "CurrentColor / Tint"
type = 'ui.Color'
+++
`CurrentColor` resolves CSS `currentColor` references in the SVG. `Tint` overrides all paints (preserving alpha) whenever non-transparent.
::

::param-field
+++
name = "Dark"
type = 'bool'
default = "false"
+++
Selects the `@media (prefers-color-scheme: dark)` compiled IR tree when present in the `*svg.Doc`.
::

::param-field
+++
name = "Fit"
type = 'svg.FitMode'
default = "svg.FitContain"
+++
Supports `FitContain`, `FitCover`, `FitFill`, `FitNone`, and `FitScaleDown`.
::

### Inspecting a Compiled `*svg.Doc`

- `doc.Size() (w, h float32)` — intrinsic document dimensions in DIPs.
- `doc.ViewBox() geom.RectF` — resolved `viewBox`.
- `doc.UsesCurrentColor() bool` — reports whether output depends on `CurrentColor`.
- `doc.UsesColorScheme() bool` — reports whether a distinct dark-scheme IR tree was compiled.
- `doc.HasText() bool` — reports whether `<text>` operations exist.
- `doc.OpCount() int` / `doc.PathCount() int` — compiled IR statistics.
- `doc.Unsupported() []string` — sorted, deduplicated diagnostics of any omitted source constructs (e.g., `<filter>`, `<mask>`, `<pattern>`, `<foreignobject>`, `<image>`, `<textpath>`, `<switch>`, `var()`).

### Building Paths & Expanding Strokes Programmatically

You can construct `svg.Path` values directly in Go for `Canvas.FillPath`, `Canvas.FillPathBrush`, and `Canvas.StrokePath`:

```go [paths.go]
// 1. Imperative PathBuilder (MoveTo, LineTo, QuadTo, CubicTo, Rect, Circle, Close)
var pb svg.PathBuilder
pb.MoveTo(10, 40)
pb.CubicTo(30, 5, 70, 5, 90, 40)
pb.Close()
curve := pb.Build() // precomputes tight Bounds() and 64-bit Hash()

// 2. Parse standard SVG path data strings ("M 0 0 L 24 12 A ... Z")
cmds, err := svg.ParsePath("M 4 12 L 10 18 L 20 6")
checkPath := svg.WrapPath(cmds)

// 3. Built-in primitive path helpers
rounded := svg.WrapPath(svg.RectPath(0, 0, 80, 40, 8, 8))
ring := svg.WrapPath(svg.CirclePath(40, 40, 24))
```

`svg.StrokeStyle` supports full vector stroke expansion (`CapButt`, `CapRound`, `CapSquare`; `JoinMiter`, `JoinRound`, `JoinBevel`; `MiterLimit`; `DashArray` and `DashOffset`). If you stroke the same complex static path every frame, pre-expand it once with `expanded := path.ExpandStroke(style)` and call `cv.FillPath(expanded, svg.FillNonZero, col)` to avoid re-expanding on CPU each draw.

---

## Common Pitfalls & Production Checklist

::callout
+++
type = "important"
title = "Production Graphics Checklist"
+++
- **Respect the 128 MiB `ImageCache` LRU budget and `65,535` slot cap:** Every surface's `ImageCache` caps total decoded pixel storage at `128 MiB` (`DefaultImageCacheBudget`) and uses `uint16` slot IDs (`65,535` max handles). Downscale large user photos before `UploadImage` (a single 4000×3000 RGBA bitmap consumes ~46 MiB), and always pair manual `UploadImage` calls with `DeleteImage` (or let `ui.AsyncImage` manage pinning/eviction automatically).
- **Never call `UploadImage` inside a builder body:** Uploading on every rebuild leaks GPU memory until LRU eviction thrashes every frame, spiking `UploadedBytes` and `gpu_encode_ms`. Use `ui.AsyncImage` or upload once after `etch.NewWindow`.
- **Never call `view.UploadImage` before `etch.NewWindow`:** Unattached views fail with `errViewNotAttached`.
- **Cache parsed `*svg.Doc` and pre-expanded strokes:** Never call `svg.Parse` or `svg.ParseBasic` inside a builder or `Draw` callback. Parse once at package init (`svg.MustParseBasic`) or in an app cache, and reuse the goroutine-safe `*svg.Doc` across all windows. For complex static stroked paths inside `Canvas`, precompute `path.ExpandStroke(st)` once and emit via `cv.FillPath`.
- **Prefer `PushOpacity` over `PushLayer` for non-overlapping draws:** `PushLayer` allocates a transient offscreen layer target; `PushOpacity` multiplies alpha inline with zero render-target overhead. Always balance every `Push*` with `defer cv.Pop*()`.
- **Use `ref.RequestDraw()` for high-frequency canvases:** Avoid mutating `ui.State` at 60–120 Hz just to redraw a waveform, oscilloscope, or chart — store samples in an atomic/mutex-guarded struct and call `canvasRef.RequestDraw()` (goroutine-safe, zero layout/rebuild cost).
::

---

## See Also

- [Custom Shaders & AOT WGSL](./shaders-wgsl-aot.md) — `Canvas.DrawShader`, `ui.Shader`, and `ui.MaterialShader`.
- [External Textures & GPU IO](./external-textures-gpu-io.md) — `ui.Texture` and `Canvas.DrawTexture`.
- [Styling & Chrome](../core/styling-and-chrome.md) — declarative `Brush`, `Shadow`, `CornerStyle`, and `BackdropBlur`.
- [Text & Rich Text](../core/text-and-rich-text.md) — shaping `*text.Layout` for `Canvas.DrawText` and `DrawTextColored`.
- [GPU Backends & Performance](./backends-and-performance.md) — how `CurveTable`, `ImageCache`, and atlases upload to the GPU.
- [API Reference: `etch` & `ui`](../../reference/etch-and-ui-api.md) and [`gfx/geom` & `gfx/svg`](../../reference/gfx-sys-native-api.md) — full `Canvas`, `Image`, `SVG`, and geometry symbol tables.
