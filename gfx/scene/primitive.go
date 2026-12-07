package scene

import (
	"math"
	"structs"

	"github.com/ekesti/etch/gfx/geom"
)

// PrimitiveKind selects the geometry/material class of a retained 64-byte Primitive.
type PrimitiveKind uint8

const (
	PrimRect PrimitiveKind = iota
	PrimGlyph
	PrimImage
	PrimShadow
	PrimBackdropBlur
	PrimClipMask
	PrimDecoration
	PrimCurve
	PrimCustom
)

// DecorationPattern selects the analytic SDF stroke pattern for PrimDecoration.
type DecorationPattern uint16

const (
	DecoSolid DecorationPattern = iota
	DecoDotted
	DecoDashed
	DecoWavy
	DecoDouble
)

// AtlasKind identifies which paged atlas sheet a Primitive samples from.
type AtlasKind uint8

const (
	AtlasMask AtlasKind = iota
	AtlasShape
	AtlasColor
)

// PrimImage.AtlasKind discriminators separating ImageCache textures from ExternalTextures.
const (
	ImageSourceCache    AtlasKind = 0
	ImageSourceExternal AtlasKind = 1
)

// BorderSubStyle selects the stroke pattern encoded in PrimRect.AtlasKind when
// PrimFlagPerSideBorder is unset.
type BorderSubStyle = AtlasKind

const (
	BorderSolid  BorderSubStyle = 0
	BorderDashed BorderSubStyle = 1
	BorderDotted BorderSubStyle = 2
	BorderDouble BorderSubStyle = 3
)

// PrimitiveFlags carries per-primitive shading and alignment hints.
type PrimitiveFlags uint16

const (
	// PrimFlagInlineColor uses Primitive.InlineColor instead of ParamID for base fill.
	PrimFlagInlineColor PrimitiveFlags = 1 << iota
	// PrimFlagSubpixel marks LCD subpixel text masks sampled from ColorAtlas.
	PrimFlagSubpixel
	// PrimFlagColored marks full-color emoji/bitmap glyphs sampled from ColorAtlas.
	PrimFlagColored
	// PrimFlagSnapText opts glyphs into snap-on-settle device-pixel grid alignment.
	PrimFlagSnapText
	// PrimFlagHairline renders borders cleanly at hairline widths.
	PrimFlagHairline
	// PrimFlagGradient evaluates BrushTable[AuxID] as the fill for PrimRect.
	PrimFlagGradient
	// PrimFlagNormalizedUV interprets UVOrRadii on PrimImage as normalized [0, 1] UVs rather than texels.
	PrimFlagNormalizedUV
	// PrimFlagFilterNearest selects nearest-neighbor sampling on PrimImage.
	PrimFlagFilterNearest
	// PrimFlagSquircle evaluates superellipse (n=4) continuous corners on PrimRect/Shadow/Image/BackdropBlur.
	PrimFlagSquircle
	// PrimFlagInsetShadow evaluates PrimShadow as an inward shadow clipped to the box interior.
	PrimFlagInsetShadow
	// PrimFlagPerSideBorder interprets PrimRect.Extra as [top, right, bottom, left] border widths in DIPs.
	PrimFlagPerSideBorder
	// PrimFlagBorderGradient evaluates BrushTable[ExtraParamID] as the border stroke brush on PrimRect.
	PrimFlagBorderGradient
	// PrimFlagProgressiveBlur evaluates PrimBackdropBlur with directional radius ramp Extra=[maxRadius, dirX, dirY, startFrac].
	PrimFlagProgressiveBlur
	// PrimFlagBevel evaluates G0 straight chamfer corners on PrimRect/Shadow/Image/BackdropBlur.
	PrimFlagBevel
	// PrimFlagCustomBinding interprets PrimCustom.ExtraParamID as a 1-based index
	// into FramePlan.CustomBindings (for 2-texture bindings) rather than raw Tex0 ID.
	PrimFlagCustomBinding
)

// ShaderClass groups primitives by GPU pipeline state permutation.
type ShaderClass uint8

const (
	ShaderSDF ShaderClass = iota
	ShaderGlyphMask
	ShaderGlyphColor
	ShaderGlyphSubpixel
	ShaderImage
	ShaderBackdropBlur
	ShaderClipMask
	ShaderSDFRich
	ShaderCurve
	ShaderCustom
)

// ClipTier classifies the cheapest exact GPU clip execution path for a layer.
type ClipTier uint8

const (
	ClipNone ClipTier = iota
	ClipScissor
	ClipRoundedSDF
	ClipStencil
	ClipA8Mask
)

// LayerID indexes a LayerTable entry (root layer is 0).
type LayerID uint16

// ParamID indexes a ParamTable entry (0 means none / unset).
type ParamID uint16

// Primitive is a compact, pointer-free 64-byte GPU-mirrored draw element.
type Primitive struct {
	_            structs.HostLayout
	Kind         PrimitiveKind
	AtlasKind    AtlasKind
	Flags        PrimitiveFlags
	LayerID      LayerID
	ParamID      ParamID
	AuxID        uint16
	ExtraParamID ParamID
	InlineColor  uint32
	Bounds       [4]float32 // x, y, w, h in layer-local space
	UVOrRadii    [4]float32 // rect/shadow corner radii OR atlas pixel/UV rect (u, v, uw, vh)
	Extra        [4]float32 // rect border width/color; shadow blur/spread; glyph scale/ink hints
}

// PackRGBA8 packs premultiplied 8-bit RGBA channels into a uint32.
func PackRGBA8(r, g, b, a uint8) uint32 {
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16 | uint32(a)<<24
}

// WithInlineColor configures p to read its base fill color directly from InlineColor
// (via PrimFlagInlineColor) rather than ParamTable[ParamID].
func (p Primitive) WithInlineColor(rgba uint32) Primitive {
	p.Flags |= PrimFlagInlineColor
	p.ParamID = 0
	p.InlineColor = rgba
	return p
}

// RectPrimitive builds a rounded/bordered rectangle Primitive.
func RectPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, borderWidth float32, fillParam, borderParam ParamID) Primitive {
	return Primitive{
		Kind:         PrimRect,
		LayerID:      layer,
		ParamID:      fillParam,
		ExtraParamID: borderParam,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        [4]float32{borderWidth},
	}
}

// InlineRectPrimitive builds a solid rounded rectangle using a literal RGBA8 color.
func InlineRectPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, borderWidth float32, rgba uint32) Primitive {
	return Primitive{
		Kind:        PrimRect,
		Flags:       PrimFlagInlineColor,
		LayerID:     layer,
		InlineColor: rgba,
		Bounds:      [4]float32{x, y, w, h},
		UVOrRadii:   radii,
		Extra:       [4]float32{borderWidth},
	}
}

// InlineRectPrimitiveBorder builds a rounded rectangle using a literal RGBA8 fill
// and a parameterized border stroke (ExtraParamID).
func InlineRectPrimitiveBorder(layer LayerID, x, y, w, h float32, radii [4]float32, borderWidth float32, fillRGBA uint32, borderParam ParamID) Primitive {
	return Primitive{
		Kind:         PrimRect,
		Flags:        PrimFlagInlineColor,
		LayerID:      layer,
		ExtraParamID: borderParam,
		InlineColor:  fillRGBA,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        [4]float32{borderWidth},
	}
}

// GradientRectPrimitive builds a rounded/bordered rectangle filled by BrushTable[brush].
func GradientRectPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, borderWidth float32, brush BrushID, borderParam ParamID) Primitive {
	return Primitive{
		Kind:         PrimRect,
		Flags:        PrimFlagGradient,
		LayerID:      layer,
		AuxID:        uint16(brush),
		ExtraParamID: borderParam,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        [4]float32{borderWidth},
	}
}

// GlyphPrimitive builds a retained glyph/mask Primitive referencing an atlas page.
func GlyphPrimitive(layer LayerID, atlasKind AtlasKind, page uint16, x, y, w, h, u, v, uw, vh float32, flags PrimitiveFlags, colorParam ParamID) Primitive {
	return Primitive{
		Kind:      PrimGlyph,
		AtlasKind: atlasKind,
		Flags:     flags,
		LayerID:   layer,
		ParamID:   colorParam,
		AuxID:     page,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: [4]float32{u, v, uw, vh},
	}
}

// ImagePrimitive builds a textured quad Primitive backed by imageID with a uniform corner radius.
func ImagePrimitive(layer LayerID, imageID uint16, x, y, w, h, u, v, uw, vh, radius float32, tintParam ParamID) Primitive {
	return Primitive{
		Kind:      PrimImage,
		LayerID:   layer,
		ParamID:   tintParam,
		AuxID:     imageID,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: [4]float32{u, v, uw, vh},
		Extra:     [4]float32{radius, radius, radius, radius},
	}
}

// ImagePrimitiveRounded builds a textured quad Primitive with per-corner radii and sampling flags.
func ImagePrimitiveRounded(layer LayerID, imageID uint16, x, y, w, h, u, v, uw, vh float32, radii [4]float32, tintParam ParamID, flags PrimitiveFlags) Primitive {
	return Primitive{
		Kind:      PrimImage,
		AtlasKind: ImageSourceCache,
		Flags:     flags,
		LayerID:   layer,
		ParamID:   tintParam,
		AuxID:     imageID,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: [4]float32{u, v, uw, vh},
		Extra:     radii,
	}
}

// ExternalImagePrimitive builds a textured quad Primitive backed by an ExternalTexture ID.
func ExternalImagePrimitive(layer LayerID, texID uint16, x, y, w, h, u, v, uw, vh, radius float32, tintParam ParamID, flags PrimitiveFlags) Primitive {
	return ExternalImagePrimitiveRounded(layer, texID, x, y, w, h, u, v, uw, vh, [4]float32{radius, radius, radius, radius}, tintParam, flags)
}

// ExternalImagePrimitiveRounded builds an ExternalTexture quad Primitive with per-corner radii and sampling flags.
func ExternalImagePrimitiveRounded(layer LayerID, texID uint16, x, y, w, h, u, v, uw, vh float32, radii [4]float32, tintParam ParamID, flags PrimitiveFlags) Primitive {
	return Primitive{
		Kind:      PrimImage,
		AtlasKind: ImageSourceExternal,
		Flags:     flags,
		LayerID:   layer,
		ParamID:   tintParam,
		AuxID:     texID,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: [4]float32{u, v, uw, vh},
		Extra:     radii,
	}
}

// ShadowPrimitive builds an analytic drop-shadow Primitive.
func ShadowPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, blur, spread float32, colorParam ParamID) Primitive {
	return Primitive{
		Kind:      PrimShadow,
		LayerID:   layer,
		ParamID:   colorParam,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: radii,
		Extra:     [4]float32{blur, spread},
	}
}

// InsetShadowPrimitive builds an analytic inner shadow Primitive clipped to the
// box interior with optional DIP offset (offsetX, offsetY).
func InsetShadowPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, blur, spread, offsetX, offsetY float32, colorParam ParamID, flags PrimitiveFlags) Primitive {
	return Primitive{
		Kind:      PrimShadow,
		Flags:     flags | PrimFlagInsetShadow,
		LayerID:   layer,
		ParamID:   colorParam,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: radii,
		Extra:     [4]float32{blur, spread, offsetX, offsetY},
	}
}

// SquircleRectPrimitive builds a rounded rectangle using continuous superellipse (n=4) corners.
func SquircleRectPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, borderWidth float32, fillParam, borderParam ParamID) Primitive {
	return Primitive{
		Kind:         PrimRect,
		Flags:        PrimFlagSquircle,
		LayerID:      layer,
		ParamID:      fillParam,
		ExtraParamID: borderParam,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        [4]float32{borderWidth},
	}
}

// PerSideBorderRectPrimitive builds a rectangle with independent [top, right, bottom, left] border widths.
func PerSideBorderRectPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, borderSides [4]float32, fillParam, borderParam ParamID, flags PrimitiveFlags) Primitive {
	return Primitive{
		Kind:         PrimRect,
		Flags:        flags | PrimFlagPerSideBorder,
		LayerID:      layer,
		ParamID:      fillParam,
		ExtraParamID: borderParam,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        borderSides,
	}
}

// StyledBorderRectPrimitive builds a rectangle with a dashed, dotted, or double border stroke.
func StyledBorderRectPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, subStyle BorderSubStyle, borderWidth, period, dashLen, phase float32, fillParam, borderParam ParamID, flags PrimitiveFlags) Primitive {
	return Primitive{
		Kind:         PrimRect,
		AtlasKind:    subStyle,
		Flags:        flags,
		LayerID:      layer,
		ParamID:      fillParam,
		ExtraParamID: borderParam,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        [4]float32{borderWidth, period, dashLen, phase},
	}
}

// ProgressiveBackdropBlurPrimitive builds a directional progressive backdrop blur Primitive.
func ProgressiveBackdropBlurPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, maxRadius, dirX, dirY, startFrac float32, flags PrimitiveFlags) Primitive {
	return Primitive{
		Kind:      PrimBackdropBlur,
		Flags:     flags | PrimFlagProgressiveBlur,
		LayerID:   layer,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: radii,
		Extra:     [4]float32{maxRadius, dirX, dirY, startFrac},
	}
}

// BackdropBlurPrimitive builds a frosted/backdrop blur region Primitive.
func BackdropBlurPrimitive(layer LayerID, x, y, w, h float32, radii [4]float32, radius float32) Primitive {
	return Primitive{
		Kind:      PrimBackdropBlur,
		LayerID:   layer,
		Bounds:    [4]float32{x, y, w, h},
		UVOrRadii: radii,
		Extra:     [4]float32{radius},
	}
}

// DecorationPrimitive builds an analytic SDF text decoration stroke (solid, dotted,
// dashed, wavy, or double) in layer-local DIPs with zero atlas allocations.
func DecorationPrimitive(
	layer LayerID,
	x, y, w, h float32,
	pattern DecorationPattern,
	thick, period, amplitudeOrDashLen, phase float32,
	colorParam ParamID,
	inlineRGBA uint32,
) Primitive {
	var flags PrimitiveFlags
	if colorParam == 0 {
		flags |= PrimFlagInlineColor
	}
	return Primitive{
		Kind:        PrimDecoration,
		Flags:       flags,
		LayerID:     layer,
		ParamID:     colorParam,
		AuxID:       uint16(pattern),
		InlineColor: inlineRGBA,
		Bounds:      [4]float32{x, y, w, h},
		Extra:       [4]float32{thick, period, amplitudeOrDashLen, phase},
	}
}

// CurvePrimitive builds a GPU-native quadratic Bezier fill or stroke Primitive
// referencing an interned CurveTable shape via AuxID.
//   - mode: CurveFillNonZero, CurveFillEvenOdd, or CurveStroke
//   - bounds: [x, y, w, h] in layer-local DIPs enclosing the transformed/stroked shape
//   - invMat: [inv00, inv10, inv01, inv11] column-major 2x2 mapping (localDIP - origin) -> shapeDIP
//   - extra: [originX, originY, halfStrokeShapeDIP, curveScale]
func CurvePrimitive(
	layer LayerID,
	shapeID uint16,
	mode uint8,
	bounds [4]float32,
	invMat [4]float32,
	originX, originY, halfStroke, curveScale float32,
	flags PrimitiveFlags,
	colorParam ParamID,
	inlineRGBA uint32,
) Primitive {
	if colorParam == 0 {
		flags |= PrimFlagInlineColor
	}
	return Primitive{
		Kind:        PrimCurve,
		AtlasKind:   AtlasKind(mode),
		Flags:       flags,
		LayerID:     layer,
		ParamID:     colorParam,
		AuxID:       shapeID,
		InlineColor: inlineRGBA,
		Bounds:      bounds,
		UVOrRadii:   invMat,
		Extra:       [4]float32{originX, originY, halfStroke, curveScale},
	}
}

// CustomPrimitive builds a PrimCustom targeting materialID with inline uniform
// u0 (Extra), optional ParamID (u1/u2), inline RGBA tint, and optional 0 or 1
// external TextureHandle ID (tex0ID stored directly in ExtraParamID).
func CustomPrimitive(
	layer LayerID,
	materialID uint16,
	x, y, w, h float32,
	radii [4]float32,
	u0 [4]float32,
	paramID ParamID,
	tex0ID uint16,
	inlineRGBA uint32,
	flags PrimitiveFlags,
) Primitive {
	return Primitive{
		Kind:         PrimCustom,
		Flags:        (flags &^ PrimFlagCustomBinding) | PrimFlagInlineColor,
		LayerID:      layer,
		ParamID:      paramID,
		AuxID:        materialID,
		ExtraParamID: ParamID(tex0ID),
		InlineColor:  inlineRGBA,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        u0,
	}
}

// CustomPrimitiveMultiTex builds a PrimCustom targeting materialID with a 1-based
// bindingID referencing FramePlan.CustomBindings for dual-texture bindings (Tex0/Tex1).
func CustomPrimitiveMultiTex(
	layer LayerID,
	materialID uint16,
	x, y, w, h float32,
	radii [4]float32,
	u0 [4]float32,
	paramID ParamID,
	bindingID uint16,
	inlineRGBA uint32,
	flags PrimitiveFlags,
) Primitive {
	return Primitive{
		Kind:         PrimCustom,
		Flags:        flags | PrimFlagInlineColor | PrimFlagCustomBinding,
		LayerID:      layer,
		ParamID:      paramID,
		AuxID:        materialID,
		ExtraParamID: ParamID(bindingID),
		InlineColor:  inlineRGBA,
		Bounds:       [4]float32{x, y, w, h},
		UVOrRadii:    radii,
		Extra:        u0,
	}
}

// ShaderClass returns the coarse GPU pipeline permutation required for p.
func (p Primitive) ShaderClass() ShaderClass {
	switch p.Kind {
	case PrimGlyph:
		if p.Flags&PrimFlagSubpixel != 0 {
			return ShaderGlyphSubpixel
		}
		if p.Flags&PrimFlagColored != 0 || p.AtlasKind == AtlasColor {
			return ShaderGlyphColor
		}
		return ShaderGlyphMask
	case PrimImage:
		return ShaderImage
	case PrimBackdropBlur:
		return ShaderBackdropBlur
	case PrimClipMask:
		return ShaderClipMask
	case PrimDecoration:
		return ShaderSDFRich
	case PrimCurve:
		return ShaderCurve
	case PrimCustom:
		return ShaderCustom
	case PrimShadow:
		if p.Flags&(PrimFlagInsetShadow|PrimFlagSquircle|PrimFlagBevel) != 0 {
			return ShaderSDFRich
		}
		return ShaderSDF
	default:
		if p.Flags&(PrimFlagGradient|PrimFlagSquircle|PrimFlagPerSideBorder|PrimFlagBorderGradient|PrimFlagBevel) != 0 || p.AtlasKind != 0 {
			return ShaderSDFRich
		}
		return ShaderSDF
	}
}

// LocalBounds returns the bounding box of p in layer-local DIPs, expanding
// shadows outward by 3*blur + max(spread, 0).
func (p Primitive) LocalBounds() geom.RectF {
	w, h := float64(p.Bounds[2]), float64(p.Bounds[3])
	if w <= 0 || h <= 0 {
		return geom.RectF{}
	}
	x, y := float64(p.Bounds[0]), float64(p.Bounds[1])
	if p.Kind == PrimShadow && p.Flags&PrimFlagInsetShadow == 0 {
		pad := math.Ceil(max(float64(p.Extra[0]), 0)*3) + max(float64(p.Extra[1]), 0)
		if pad > 0 {
			x -= pad
			y -= pad
			w += pad * 2
			h += pad * 2
		}
	}
	return geom.RectF{X: x, Y: y, W: w, H: h}
}

// Transform2D stores a row-vector 2D affine matrix [a, b, c, d, tx, ty] mapping
// (x, y) -> (a*x + c*y + tx, b*x + d*y + ty).
type Transform2D = [6]float32

// IdentityTransform returns the identity 2D affine matrix.
func IdentityTransform() Transform2D { return Transform2D{1, 0, 0, 1, 0, 0} }

// TranslateTransform returns a pure translation matrix.
func TranslateTransform(tx, ty float32) Transform2D { return Transform2D{1, 0, 0, 1, tx, ty} }

// MulTransform multiplies parent * child.
func MulTransform(parent, child Transform2D) Transform2D {
	return Transform2D{
		parent[0]*child[0] + parent[2]*child[1],
		parent[1]*child[0] + parent[3]*child[1],
		parent[0]*child[2] + parent[2]*child[3],
		parent[1]*child[2] + parent[3]*child[3],
		parent[0]*child[4] + parent[2]*child[5] + parent[4],
		parent[1]*child[4] + parent[3]*child[5] + parent[5],
	}
}

// IsAxisAligned reports whether t has no rotation or skew (b == 0 && c == 0)
// and non-negative axis scales (a >= 0 && d >= 0).
func IsAxisAligned(t Transform2D) bool {
	return t[1] == 0 && t[2] == 0 && t[0] >= 0 && t[3] >= 0
}

// IsUnitTranslation reports whether t has unit scale and no rotation/skew
// (within 1e-4), meaning text pixel-snapping will not introduce per-glyph
// spacing jitter during scale or rotation motion.
func IsUnitTranslation(t Transform2D) bool {
	return math.Abs(float64(t[0]-1)) <= 1e-4 &&
		math.Abs(float64(t[1])) <= 1e-4 &&
		math.Abs(float64(t[2])) <= 1e-4 &&
		math.Abs(float64(t[3]-1)) <= 1e-4
}

// InvertTransform computes the exact inverse of 2D affine matrix t, returning
// false when t is singular.
func InvertTransform(t Transform2D) (Transform2D, bool) {
	det := float64(t[0])*float64(t[3]) - float64(t[1])*float64(t[2])
	if !(math.Abs(det) >= 1e-12) || math.IsInf(det, 0) {
		return Transform2D{}, false
	}
	invDet := 1.0 / det
	a := float64(t[3]) * invDet
	b := -float64(t[1]) * invDet
	c := -float64(t[2]) * invDet
	d := float64(t[0]) * invDet
	tx := -(a*float64(t[4]) + c*float64(t[5]))
	ty := -(b*float64(t[4]) + d*float64(t[5]))
	return Transform2D{float32(a), float32(b), float32(c), float32(d), float32(tx), float32(ty)}, true
}

// TransformRect computes the tight axis-aligned bounding box of r under t.
func TransformRect(t Transform2D, r geom.RectF) geom.RectF {
	if r.W <= 0 || r.H <= 0 {
		return geom.RectF{}
	}
	if IsAxisAligned(t) {
		return geom.RectF{
			X: r.X*float64(t[0]) + float64(t[4]),
			Y: r.Y*float64(t[3]) + float64(t[5]),
			W: r.W * float64(t[0]),
			H: r.H * float64(t[3]),
		}
	}
	x0, y0 := r.X, r.Y
	x1, y1 := r.X+r.W, r.Y+r.H
	pts := [4][2]float64{
		transformPt(t, x0, y0),
		transformPt(t, x1, y0),
		transformPt(t, x1, y1),
		transformPt(t, x0, y1),
	}
	minX, maxX := pts[0][0], pts[0][0]
	minY, maxY := pts[0][1], pts[0][1]
	for i := 1; i < 4; i++ {
		minX = min(minX, pts[i][0])
		maxX = max(maxX, pts[i][0])
		minY = min(minY, pts[i][1])
		maxY = max(maxY, pts[i][1])
	}
	return geom.RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

func transformPt(t Transform2D, x, y float64) [2]float64 {
	return [2]float64{
		float64(t[0])*x + float64(t[2])*y + float64(t[4]),
		float64(t[1])*x + float64(t[3])*y + float64(t[5]),
	}
}
