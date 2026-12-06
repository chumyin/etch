package scene

import (
	"math"
	"structs"

	"github.com/ekesti/etch/gfx/geom"
)

// LayerFlags configures transform, visibility, clipping, blur, and OS promotion behavior.
type LayerFlags uint16

const (
	LayerVisible LayerFlags = 1 << iota
	// LayerInMotion enables smooth subpixel transforms instead of snap-on-settle pixel alignment.
	LayerInMotion
	// LayerSnapOnSettle snaps axis-aligned translations to device pixels once motion stops.
	LayerSnapOnSettle
	// LayerClipRect clips descendants to LayerDesc.ClipBounds.
	LayerClipRect
	// LayerClipRounded clips descendants using per-corner ClipRadii on ClipBounds.
	LayerClipRounded
	// LayerClipA8Mask uses ClipMaskSlot in ShapeAtlas for arbitrary complex Bezier clipping.
	LayerClipA8Mask
	// LayerPromoted emits a geom.CompositorLayer candidate for OS compositor promotion.
	LayerPromoted
	// LayerIsolate establishes an offscreen/isolated compositing group for descendants.
	LayerIsolate
	// LayerClipSquircle uses superellipse (n=4) continuous corners for LayerClipRounded.
	LayerClipSquircle
	// LayerBackfaceCull culls 3D-transformed layers whose projected face determinant <= 0.
	LayerBackfaceCull
	// LayerExplicitTransform preserves a zero Transform2D (e.g. Scale(0, 0) at (0, 0)) instead of coercing it to identity.
	LayerExplicitTransform
	// LayerIgnoreParentSnap composes world transform from the parent's pre-snap transform
	// before applying this layer's own LayerSnapOnSettle, preventing parent snap residuals
	// from jittering counter-translated layers such as sticky headers.
	LayerIgnoreParentSnap
	// LayerClipBevel uses G0 straight chamfer corners for LayerClipRounded.
	LayerClipBevel
	// LayerExportTexture exports this layer subtree's rendered pass to a persistent GPU target identified by ExportID.
	LayerExportTexture
	// LayerExportOnly omits compositing the exported pass into its parent pass (detached offscreen subtree export).
	LayerExportOnly
)

// BlendMode selects the Porter-Duff / W3C compositing blend mode for an isolated layer pass.
type BlendMode uint8

const (
	BlendNormal BlendMode = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	BlendHue
	BlendSaturation
	BlendColor
	BlendLuminosity
	BlendPlus
	BlendSrcIn
	BlendDstIn
	BlendSrcOut
	BlendPlusLighter
)

// MaskMode selects how a referenced MaskLayer is sampled when compositing a masked layer pass.
type MaskMode uint8

const (
	MaskNone MaskMode = iota
	MaskAlpha
	MaskLuminance
	MaskInvertedAlpha
)

// GPU-side flags packed inside LayerGPU.Flags (low 3 bits store ClipTier).
const (
	LayerGPUClipTierMask     uint16 = 0x7
	LayerGPUFlagVisible      uint16 = 1 << 3
	LayerGPUFlagSnapText     uint16 = 1 << 4
	LayerGPUFlagHasClipChain uint16 = 1 << 5
	LayerGPUFlagIsolate      uint16 = 1 << 6
	LayerGPUFlagTransform3D  uint16 = 1 << 7
	LayerGPUFlagSquircleClip uint16 = 1 << 8
	LayerGPUFlagBackfaceCull uint16 = 1 << 9
	LayerGPUFlagBevelClip    uint16 = 1 << 10
)

// LayerGPU is a resolved, 64-byte pointer-free per-layer GPU uniform block.
type LayerGPU struct {
	_          structs.HostLayout
	Transform  Transform2D // world affine matrix (24 B)
	ClipBounds [4]float32  // resolved world clip rect x, y, w, h (16 B)
	ClipRadii  [4]float32  // corner radii in world DIPs (16 B)
	Opacity    float32     // resolved world opacity in [0, 1] (4 B)
	Flags      uint16      // low 3 bits = ClipTier | visibility/snap/backdrop bits (2 B)
	ClipAux    uint16      // A8 mask slot ID or compositor ID (2 B)
}

// ClipTier extracts the resolved ClipTier encoded in g.Flags.
func (g LayerGPU) ClipTier() ClipTier { return ClipTier(g.Flags & LayerGPUClipTierMask) }

// Visible reports whether the resolved layer is visible.
func (g LayerGPU) Visible() bool { return g.Flags&LayerGPUFlagVisible != 0 }

// SnapText reports whether settled text snapping is active on this layer.
func (g LayerGPU) SnapText() bool { return g.Flags&LayerGPUFlagSnapText != 0 }

// OriginPx returns the layer's world translation in physical pixels at scale,
// snapping to exact integer pixels when LayerGPUFlagSnapText is set.
func (g LayerGPU) OriginPx(scale float32) (float32, float32) {
	if scale <= 0 {
		scale = 1
	}
	ox := g.Transform[4] * scale
	oy := g.Transform[5] * scale
	if g.SnapText() {
		ox = float32(math.Round(float64(ox)))
		oy = float32(math.Round(float64(oy)))
	}
	return ox, oy
}

// HasClipChain reports whether ClipAux indexes a FramePlan.Clips head node.
func (g LayerGPU) HasClipChain() bool { return g.Flags&LayerGPUFlagHasClipChain != 0 }

// Isolated reports whether this layer is marked as an isolated compositing group.
func (g LayerGPU) Isolated() bool { return g.Flags&LayerGPUFlagIsolate != 0 }

// IsTransform3D reports whether this layer uses a projective 3D transform indexed by Transform[0].
func (g LayerGPU) IsTransform3D() bool { return g.Flags&LayerGPUFlagTransform3D != 0 }

// BackfaceCull reports whether back-facing 3D faces are culled on this layer.
func (g LayerGPU) BackfaceCull() bool { return g.Flags&LayerGPUFlagBackfaceCull != 0 }

// LayerDesc holds authoring properties for one retained LayerTable slot (100% pointer-free).
type LayerDesc struct {
	Parent       LayerID
	Flags        LayerFlags
	ZOrder       int32
	Opacity      float32
	OpacityParam ParamID
	Transform    Transform2D
	ClipBounds   geom.RectF
	ClipRadii    [4]float32
	ClipMaskSlot uint16
	Blend        BlendMode
	MaskMode     MaskMode
	MaskLayer    LayerID
	BlurRadius     float32
	BlurParam      ParamID // optional ParamID: if BlurRadius > 0 multiplies Scalars[0], else uses Scalars[0] directly
	ColorFilter    [3]float32
	HasColorFilter bool

	// Promotion hints used when Flags&LayerPromoted != 0.
	CompositorKind     CompositorLayerKind
	CompositorFlags    CompositorLayerFlags
	CompositorMaterial uint16
	CompositorHandle   uintptr
	CompositorBounds   geom.RectF

	// Subtree-to-texture export ID (non-zero when Flags&LayerExportTexture != 0).
	ExportID uint16

	// Same-frame subtree shader effect (MyGo layerSample / LayerEffect parity).
	// When EffectMaterial != 0, this layer compiles into an isolated pass whose
	// output RT is bound as tex0 alongside EffectTex[0..2] (tex1..tex3) during
	// parent compositing.
	EffectMaterial      uint16
	EffectPad           float32
	EffectTint          uint32 // premultiplied RGBA8 (0 treated as opaque white)
	EffectU0            [4]float32
	EffectU1            [4]float32
	EffectU2            [4]float32
	EffectTex           [3]uint16
	EffectFilterNearest bool
}

type layerSlot struct {
	desc     LayerDesc
	allocSeq uint64
	alive    bool
	dirty    bool
}

// LayerTable owns the dense retained hierarchy of scene layers. Root layer 0
// is always allocated and visible.
type LayerTable struct {
	slots           []layerSlot
	free            []LayerID
	freeHead        int
	transforms3D    [][16]float32
	has3D           []bool
	active3DCount   int
	paramLayerCount int
	promotedCount   int
	dirty           bool
	allocSeq        uint64
	version         uint64
	structure       bool
}

// AllocSeq returns the monotonically increasing layer allocation sequence.
func (t *LayerTable) AllocSeq() uint64 { return t.allocSeq }

// HasLayerParams reports whether any alive layer references a dynamic OpacityParam or BlurParam.
func (t *LayerTable) HasLayerParams() bool { return t.paramLayerCount > 0 }

// HasPromoted reports whether any alive layer carries LayerPromoted.
func (t *LayerTable) HasPromoted() bool { return t.promotedCount > 0 }

func descHasLayerParam(desc LayerDesc) bool {
	return desc.OpacityParam != 0 || desc.BlurParam != 0
}

func (t *LayerTable) syncDescCounts(oldDesc, newDesc LayerDesc, oldAlive, newAlive bool) {
	if oldAlive {
		if descHasLayerParam(oldDesc) && t.paramLayerCount > 0 {
			t.paramLayerCount--
		}
		if oldDesc.Flags&LayerPromoted != 0 && t.promotedCount > 0 {
			t.promotedCount--
		}
	}
	if newAlive {
		if descHasLayerParam(newDesc) {
			t.paramLayerCount++
		}
		if newDesc.Flags&LayerPromoted != 0 {
			t.promotedCount++
		}
	}
}

// NewLayerTable initializes a LayerTable with visible root layer 0.
func NewLayerTable() *LayerTable {
	t := &LayerTable{
		slots: make([]layerSlot, 1, 16),
		dirty: true,
	}
	t.slots[0] = layerSlot{
		alive: true,
		dirty: true,
		desc: LayerDesc{
			Parent:    0,
			Flags:     LayerVisible | LayerSnapOnSettle,
			Opacity:   1,
			Transform: IdentityTransform(),
		},
	}
	return t
}

// Alloc allocates a layer entry under parent (returning LayerID 0, false if exhausted).
func (t *LayerTable) Alloc(desc LayerDesc) (LayerID, bool) {
	if desc.Opacity < 0 {
		desc.Opacity = 0
	} else if desc.Opacity == 0 && desc.OpacityParam == 0 {
		// Default zero-initialized LayerDesc to visible=1 opacity only if caller leaves both unset?
		// Keep explicit float32 Opacity as authored so fade-to-0 works reliably.
	}
	if desc.Transform == (Transform2D{}) && desc.Flags&LayerExplicitTransform == 0 {
		desc.Transform = IdentityTransform()
	}
	var id LayerID
	if t.freeHead < len(t.free) {
		id = t.free[t.freeHead]
		t.freeHead++
		if t.freeHead == len(t.free) {
			t.free = t.free[:0]
			t.freeHead = 0
		} else if t.freeHead > 64 && t.freeHead*2 >= len(t.free) {
			n := copy(t.free, t.free[t.freeHead:])
			t.free = t.free[:n]
			t.freeHead = 0
		}
	} else {
		if len(t.slots) >= int(^LayerID(0)) {
			return 0, false
		}
		id = LayerID(len(t.slots))
		t.slots = append(t.slots, layerSlot{})
	}
	if desc.Parent == id || int(desc.Parent) >= len(t.slots) || !t.slots[desc.Parent].alive {
		desc.Parent = 0
	}
	t.allocSeq++
	t.slots[id] = layerSlot{desc: desc, allocSeq: t.allocSeq, alive: true, dirty: true}
	t.syncDescCounts(LayerDesc{}, desc, false, true)
	t.dirty = true
	t.structure = true
	t.version++
	return id, true
}

func (t *LayerTable) syncOrder(id LayerID, seq uint64, maxClean *uint64) {
	if id == 0 || int(id) >= len(t.slots) || !t.slots[id].alive {
		return
	}
	sl := &t.slots[id]
	oldSeq := sl.allocSeq
	crossed := false
	if !sl.dirty {
		if oldSeq < *maxClean {
			crossed = true
		} else {
			*maxClean = oldSeq
		}
	}
	if oldSeq == seq && !crossed {
		return
	}
	sl.allocSeq = seq
	if seq > t.allocSeq {
		t.allocSeq = seq
	}
	if crossed {
		sl.dirty = true
		t.dirty = true
	}
	t.structure = true
	t.version++
}

// Free releases a non-root layer slot.
func (t *LayerTable) Free(id LayerID) bool {
	if id == 0 || int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	t.syncDescCounts(t.slots[id].desc, LayerDesc{}, true, false)
	t.slots[id] = layerSlot{}
	if int(id) < len(t.has3D) && t.has3D[id] {
		t.has3D[id] = false
		t.transforms3D[id] = [16]float32{}
		t.active3DCount--
	}
	t.free = append(t.free, id)
	t.dirty = true
	t.structure = true
	t.version++
	return true
}

// Set replaces desc on id in place with zero allocations.
func (t *LayerTable) Set(id LayerID, desc LayerDesc) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	if desc.Opacity < 0 {
		desc.Opacity = 0
	}
	if desc.Transform == (Transform2D{}) && desc.Flags&LayerExplicitTransform == 0 {
		desc.Transform = IdentityTransform()
	}
	if id == 0 {
		desc.Parent = 0
	} else if desc.Parent == id || int(desc.Parent) >= len(t.slots) || !t.slots[desc.Parent].alive {
		desc.Parent = 0
	}
	slot := &t.slots[id]
	if slot.desc == desc {
		return true
	}
	if slot.desc.Parent != desc.Parent || slot.desc.ZOrder != desc.ZOrder {
		t.structure = true
	}
	t.syncDescCounts(slot.desc, desc, true, true)
	slot.desc = desc
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// MarkDirty marks layer id as needing re-composite on the next Compile without
// changing its LayerDesc (e.g. when an external EffectTex resource updated).
func (t *LayerTable) MarkDirty(id LayerID) {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return
	}
	t.slots[id].dirty = true
	t.dirty = true
	t.version++
}

// SetTransform updates only the local transform of id without reallocating.
func (t *LayerTable) SetTransform(id LayerID, tr Transform2D) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	slot := &t.slots[id]
	if slot.desc.Transform == tr {
		return true
	}
	slot.desc.Transform = tr
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetOpacity updates only the local scalar opacity of id without reallocating.
func (t *LayerTable) SetOpacity(id LayerID, opacity float32) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	slot := &t.slots[id]
	if slot.desc.Opacity == opacity {
		return true
	}
	slot.desc.Opacity = opacity
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetVisible toggles LayerVisible on id.
func (t *LayerTable) SetVisible(id LayerID, visible bool) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	slot := &t.slots[id]
	var next LayerFlags
	if visible {
		next = slot.desc.Flags | LayerVisible
	} else {
		next = slot.desc.Flags &^ LayerVisible
	}
	if next == slot.desc.Flags {
		return true
	}
	slot.desc.Flags = next
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetInMotion toggles LayerInMotion on id (controlling snap-on-settle behavior).
func (t *LayerTable) SetInMotion(id LayerID, inMotion bool) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	slot := &t.slots[id]
	var next LayerFlags
	if inMotion {
		next = slot.desc.Flags | LayerInMotion
	} else {
		next = slot.desc.Flags &^ LayerInMotion
	}
	if next == slot.desc.Flags {
		return true
	}
	slot.desc.Flags = next
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetDynamic updates transform, scalar opacity, and LayerInMotion in one slot lookup and one version bump.
func (t *LayerTable) SetDynamic(id LayerID, tr Transform2D, opacity float32, inMotion bool) (changed, ok bool) {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false, false
	}
	slot := &t.slots[id]
	nextFlags := slot.desc.Flags
	if inMotion {
		nextFlags |= LayerInMotion
	} else {
		nextFlags &^= LayerInMotion
	}
	if slot.desc.Transform == tr && slot.desc.Opacity == opacity && nextFlags == slot.desc.Flags {
		return false, true
	}
	slot.desc.Transform = tr
	slot.desc.Opacity = opacity
	slot.desc.Flags = nextFlags
	slot.dirty = true
	t.dirty = true
	t.version++
	return true, true
}

// SetClip updates clip bounds and radii on id.
func (t *LayerTable) SetClip(id LayerID, flags LayerFlags, bounds geom.RectF, radii [4]float32, maskSlot uint16) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	slot := &t.slots[id]
	const clipMask = LayerClipRect | LayerClipRounded | LayerClipA8Mask | LayerClipSquircle | LayerClipBevel
	nextFlags := (slot.desc.Flags &^ clipMask) | (flags & clipMask)
	if nextFlags == slot.desc.Flags && slot.desc.ClipBounds == bounds && slot.desc.ClipRadii == radii && slot.desc.ClipMaskSlot == maskSlot {
		return true
	}
	slot.desc.Flags = nextFlags
	slot.desc.ClipBounds = bounds
	slot.desc.ClipRadii = radii
	slot.desc.ClipMaskSlot = maskSlot
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetBlend updates the isolated compositing blend mode on id.
func (t *LayerTable) SetBlend(id LayerID, mode BlendMode) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	slot := &t.slots[id]
	if slot.desc.Blend == mode {
		return true
	}
	slot.desc.Blend = mode
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetMask attaches a mask layer and sampling mode to id.
func (t *LayerTable) SetMask(id LayerID, maskLayer LayerID, mode MaskMode) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	if mode == MaskNone {
		maskLayer = 0
	}
	slot := &t.slots[id]
	if slot.desc.MaskLayer == maskLayer && slot.desc.MaskMode == mode {
		return true
	}
	slot.desc.MaskLayer = maskLayer
	slot.desc.MaskMode = mode
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetBlurRadius updates the element blur radius (DIPs) and optional ParamID modulator on id.
func (t *LayerTable) SetBlurRadius(id LayerID, radius float32, param ParamID) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	if radius < 0 {
		radius = 0
	}
	slot := &t.slots[id]
	if slot.desc.BlurRadius == radius && slot.desc.BlurParam == param {
		return true
	}
	slot.desc.BlurRadius = radius
	if (slot.desc.OpacityParam != 0 || slot.desc.BlurParam != 0) != (slot.desc.OpacityParam != 0 || param != 0) {
		oldDesc := slot.desc
		slot.desc.BlurParam = param
		t.syncDescCounts(oldDesc, slot.desc, true, true)
	} else {
		slot.desc.BlurParam = param
	}
	slot.dirty = true
	t.dirty = true
	t.version++
	return true
}

// SetTransform3D assigns a local column-major 4x4 projective DIP matrix to id.
// When non-empty, 3D descendants compose 4x4 matrices in world space while pure
// 2D subtrees keep zero 3D overhead.
func (t *LayerTable) SetTransform3D(id LayerID, m [16]float32) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	if len(t.has3D) < len(t.slots) {
		n := len(t.slots)
		if cap(t.has3D) < n {
			nh := make([]bool, n)
			copy(nh, t.has3D)
			t.has3D = nh
			nt := make([][16]float32, n)
			copy(nt, t.transforms3D)
			t.transforms3D = nt
		} else {
			oldLen := len(t.has3D)
			t.has3D = t.has3D[:n]
			t.transforms3D = t.transforms3D[:n]
			clear(t.has3D[oldLen:])
			clear(t.transforms3D[oldLen:])
		}
	}
	if t.has3D[id] && t.transforms3D[id] == m {
		return true
	}
	if !t.has3D[id] {
		t.has3D[id] = true
		t.active3DCount++
	}
	t.transforms3D[id] = m
	t.slots[id].dirty = true
	t.dirty = true
	t.version++
	return true
}

// ClearTransform3D removes any projective 3D transform attached to id.
func (t *LayerTable) ClearTransform3D(id LayerID) bool {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return false
	}
	if int(id) >= len(t.has3D) || !t.has3D[id] {
		return true
	}
	t.has3D[id] = false
	t.transforms3D[id] = [16]float32{}
	t.active3DCount--
	t.slots[id].dirty = true
	t.dirty = true
	t.version++
	return true
}

// Transform3D returns the local 4x4 matrix attached to id and whether one is set.
func (t *LayerTable) Transform3D(id LayerID) ([16]float32, bool) {
	if int(id) >= len(t.slots) || !t.slots[id].alive || int(id) >= len(t.has3D) || !t.has3D[id] {
		return [16]float32{}, false
	}
	return t.transforms3D[id], true
}

// Get returns the LayerDesc for id and whether it is alive.
func (t *LayerTable) Get(id LayerID) (LayerDesc, bool) {
	if int(id) >= len(t.slots) || !t.slots[id].alive {
		return LayerDesc{}, false
	}
	return t.slots[id].desc, true
}

// Len returns the upper bound of layer slots (including any freed holes).
func (t *LayerTable) Len() int { return len(t.slots) }

// LiveCount returns the number of currently alive layers (including root layer 0) in O(1).
func (t *LayerTable) LiveCount() int {
	if t == nil {
		return 0
	}
	return max(len(t.slots)-(len(t.free)-t.freeHead), 0)
}

// Version increments on any structural or property mutation.
func (t *LayerTable) Version() uint64 { return t.version }

// Dirty reports whether any layer changed since the last ClearDirty.
func (t *LayerTable) Dirty() bool { return t.dirty }

// StructureDirty reports whether parent links, Z-order, or layer count changed.
func (t *LayerTable) StructureDirty() bool { return t.structure }

// ClearDirty resets dirty markers after Compile.
func (t *LayerTable) ClearDirty() {
	if !t.dirty && !t.structure {
		return
	}
	for i := range t.slots {
		t.slots[i].dirty = false
	}
	t.dirty = false
	t.structure = false
}
