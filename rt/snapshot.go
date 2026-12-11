package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	// ScaleHysteresisRatio enforces Day-1 Invariant #1 (1.25x glyph scale-lock hysteresis).
	ScaleHysteresisRatio = float32(1.25)
)

// ChannelID packs a 20-bit slot index and 12-bit generation into a uint32 handle.
type ChannelID uint32

// MakeChannelID constructs a ChannelID from a 1-based slot (1..1048575) and generation.
func MakeChannelID(slot, gen uint32) ChannelID {
	if slot == 0 {
		return 0
	}
	return ChannelID((slot & 0xFFFFF) | ((gen & 0xFFF) << 20))
}

func (id ChannelID) Valid() bool { return id != 0 && (uint32(id)&0xFFFFF) != 0 }
func (id ChannelID) Slot() uint32 {
	return uint32(id) & 0xFFFFF
}
func (id ChannelID) Gen() uint32 {
	return (uint32(id) >> 20) & 0xFFF
}

// ItemHandle addresses a stable slot + generation across snapshot updates.
type ItemHandle struct {
	Slot, Gen uint32
}

// ChannelKind selects how ChannelBank evaluates a channel slot.
type ChannelKind uint8

const (
	ChanConst ChannelKind = iota
	ChanSpring
	ChanTween
	ChanTransition
	ChanScroll
	ChanExpr
)

// TargetKind selects which L0 GPU pool entry a ChannelBind mutates.
type TargetKind uint8

const (
	TargetNone TargetKind = iota
	TargetParamColor
	TargetTransform2D
	TargetTransform3D
	TargetLayerOpacity
	TargetHoverChannel
	TargetBorderColor
	TargetRectSize
)

// ExprOp selects a topological expression operator on ChanExpr slots.
type ExprOp uint8

const (
	ExprLerp ExprOp = iota
	ExprClamp
	ExprSmoothstep
	ExprAdd
	ExprMul
)

// EventMask declares pointer triggers for Transient Hover Leasing & ChannelBinds.
type EventMask uint8

const (
	EventDirect EventMask = 0
	EventHover  EventMask = 1 << 0
)

// AnimSpec configures an imperative or declarative L1 channel animation (zero interface boxing).
type AnimSpec struct {
	Kind       ChannelKind
	Spring     motion.SpringSpec
	Tween      motion.TweenSpec
	Transition motion.TransitionSpec
}

// ChannelBind is a pointer-free L2->L1 edge connecting an L1 Channel or EventMask
// to an L0 GPU pool target or transient hover/press lease. Never read by GPU shaders.
type ChannelBind struct {
	TargetKind                                                 TargetKind
	EventMask                                                  EventMask
	HasScale, HasOrigin, HasRot, HasSticky                     bool
	IndependentScale                                           bool
	Channel, ChannelY, ChannelScale, ChannelScaleY, ChannelRot ChannelID
	ItemSlot                                                   uint32
	TargetSlot                                                 uint32 // ParamID, Transform idx, or LayerOp idx
	ParentXF                                                   uint16 // optional live parent transform slot composed in L1
	NodeID                                                     uint64
	NodeGen                                                    uint32
	ExprOp                                                     ExprOp

	FromColor, ToColor   [4]float32
	FromScalar, ToScalar [4]float32
	BaseTransform        scene.Transform2D
	AxisX, AxisY         float32 // e.g., translate scale per unit channel value
	OriginX, OriginY     float32
	ScaleBase, ScaleSpan float32

	// Pointer-free transient hover/press spring parameters.
	SpringStiffness float32
	SpringDamping   float32
	SpringMass      float32

	// Optional L1 FLIP layout transition key, spring & bounds (Day-1 Invariant: L1-owned FLIP).
	// When HasFLIPSpec is true, SpringStiffness/Damping/Mass and FLIPInstant carry the SpringSpec.
	FLIPKey       uint64
	FLIPParentKey uint64
	HasFLIPSpec   bool
	FLIPInstant   bool
	Bounds        geom.RectF
	FLIPRelRect   geom.RectF
}

// TransformNode records a node's local transform and topological Parent slot
// parallel to GPUScene.Transforms for hierarchical L1 evaluation.
type TransformNode struct {
	Parent       uint16
	Is3D         bool
	BackfaceCull bool
	SnapPixels   bool
	Local2D      scene.Transform2D
	LocalMat4    [16]float32
}

// ComposeTransformGPU composes node's local transform onto parGPU at device scale.
func ComposeTransformGPU(parGPU scene.TransformGPU, node TransformNode, scale float32, snapAllowed bool) scene.TransformGPU {
	if !node.Is3D && parGPU.IsPersp == 0 {
		par2D := scene.Transform2D{parGPU.H[0][0], parGPU.H[1][0], parGPU.H[0][1], parGPU.H[1][1], parGPU.H[0][3], parGPU.H[1][3]}
		loc := node.Local2D
		snap := snapAllowed && node.SnapPixels
		if node.Parent != 0 {
			// Snap only this child's own unit-scale local translation (e.g. a settled scroll
			// offset) so an animating or scaled parent's subpixel translation is never quantized.
			if snap && scene.IsUnitTranslation(loc) && scale > 0 {
				invS := 1.0 / scale
				loc[4] = float32(math.Round(float64(loc[4]*scale))) * invS
				loc[5] = float32(math.Round(float64(loc[5]*scale))) * invS
			}
			return scene.TransformGPUFrom2D(scene.MulTransform(par2D, loc), scale, false)
		}
		return scene.TransformGPUFrom2D(scene.MulTransform(par2D, loc), scale, snap)
	}
	parMat := [16]float32{
		parGPU.H[0][0], parGPU.H[1][0], 0, parGPU.H[2][0],
		parGPU.H[0][1], parGPU.H[1][1], 0, parGPU.H[2][1],
		0, 0, 1, 0,
		parGPU.H[0][3], parGPU.H[1][3], 0, parGPU.H[2][3],
	}
	locMat := node.LocalMat4
	if !node.Is3D {
		locMat = scene.FromTransform2D(node.Local2D)
	}
	return scene.TransformGPUFromMat4(scene.MulMat4(parMat, locMat), scale, node.BackfaceCull)
}

// TransformNodeFromGPU converts a standalone world TransformGPU into an unparented TransformNode.
func TransformNodeFromGPU(xf scene.TransformGPU, snapPixels bool) TransformNode {
	if xf.IsPersp != 0 {
		return TransformNode{
			Is3D:         true,
			BackfaceCull: xf.FrontFacing != 0,
			LocalMat4: [16]float32{
				xf.H[0][0], xf.H[1][0], 0, xf.H[2][0],
				xf.H[0][1], xf.H[1][1], 0, xf.H[2][1],
				0, 0, 1, 0,
				xf.H[0][3], xf.H[1][3], 0, xf.H[2][3],
			},
		}
	}
	return TransformNode{
		SnapPixels: snapPixels,
		Local2D:    scene.Transform2D{xf.H[0][0], xf.H[1][0], xf.H[0][1], xf.H[1][1], xf.H[0][3], xf.H[1][3]},
	}
}

// ViewportWindow describes a virtualized visible window declared by L2 for pull paging.
type ViewportWindow struct {
	ViewportID         uint64
	ScrollChannelX     ChannelID
	ScrollChannelY     ChannelID
	ViewportW          float32
	ViewportH          float32
	OverscanPx         float32
	TriggerThresholdPx float32
	OriginX            float32
	OriginY            float32
	ContentW           float32
	ContentH           float32
}

// ViewportNeed is emitted to L2 via Surface.OnViewportNeed when L1 scroll moves near an overscan edge.
type ViewportNeed struct {
	ViewportID uint64
	OffsetX    float32
	OffsetY    float32
	ViewportW  float32
	ViewportH  float32
}

// DropTargetDesc declares a drop target node and its accepted transfer formats across L2->L1.
type DropTargetDesc struct {
	NodeID        uint64
	Gen           uint32
	AcceptFormats []transfer.Format
}

// DropHit records an L1-resolved drop target candidate along with local coordinates.
type DropHit struct {
	NodeID uint64
	Gen    uint32
	LocalX float32
	LocalY float32
}

// EventKind identifies an L1->L2 interaction notification emitted only for interactive handlers.
type EventKind uint8

const (
	EventKindInput EventKind = iota
	EventKindClick
	EventKindScroll
	EventKindModalDismiss
	EventKindChannelSettled
)

// Event delivers an interactive UI event from L1 to L2.
type Event struct {
	Kind         EventKind
	NodeID       uint64
	NodeGen      uint32
	Channel      ChannelID
	Input        input.SurfaceEvent
	RouterRes    hit.RouterResult
	DropHits     [4]DropHit
	DropHitCount uint8
}

// AccessGeo records layout-local bounds and active transform slot for an emitted access node
// so L1 can re-project any access node (including non-hit Text nodes) under L1 animations/FLIP.
type AccessGeo struct {
	NodeID uint64
	XFIdx  uint16
	Local  geom.RectF
}

// LayerGeo records layout-local bounds and active transform slot for a pushed LayerOp
// so L1 can keep LayerOps[OpIdx].Bounds projected accurately under L1 animations/scroll/FLIP.
type LayerGeo struct {
	OpIdx uint32
	XFIdx uint16
	Local geom.RectF
}

// OverlayGeo binds a promoted OverlayLayer to its layout-local rect/clip and active transform slot
// so L1 can re-project workScene.OverlayLayers through live TransformBuf[] on scroll/animation.
type OverlayGeo struct {
	LayerIdx  uint32
	XFIdx     uint16
	LocalRect geom.RectF
	LocalClip geom.RectF
}

// SceneMeta holds live L1 non-GPU scene metadata materialized by SceneStore
// alongside Surface.workScene (without embedding a redundant scene.GPUScene).
type SceneMeta struct {
	SnapGen        uint64
	Opaque         bool
	TransformNodes []TransformNode
	Hits           []hit.Region
	DropTargets    []DropTargetDesc
	ChannelBinds   []ChannelBind
	AccessNodes    []input.AccessNode
	AccessGeos     []AccessGeo
	LayerGeos      []LayerGeo
	OverlayGeos    []OverlayGeo
	AccessFocus    uint64
	DriverOverlays []scene.DriverOverlayLayer
	Viewports      []ViewportWindow

	// Optional dev metadata (empty/nil in release builds).
	DevItemToNode []uint64
}

// Reset clears metadata slices while retaining backing capacities.
func (m *SceneMeta) Reset() {
	if m == nil {
		return
	}
	m.SnapGen = 0
	m.Opaque = false
	m.TransformNodes = m.TransformNodes[:0]
	m.Hits = m.Hits[:0]
	m.DropTargets = m.DropTargets[:0]
	m.ChannelBinds = m.ChannelBinds[:0]
	m.AccessNodes = m.AccessNodes[:0]
	m.AccessGeos = m.AccessGeos[:0]
	m.LayerGeos = m.LayerGeos[:0]
	m.OverlayGeos = m.OverlayGeos[:0]
	m.AccessFocus = 0
	m.DriverOverlays = m.DriverOverlays[:0]
	m.Viewports = m.Viewports[:0]
	m.DevItemToNode = m.DevItemToNode[:0]
}

// FrameSnapshot is the Encoder scratch / CommitSnapshot payload carrying a full GPUScene + metadata.
type FrameSnapshot struct {
	SnapGen           uint64
	Scene             scene.GPUScene
	TransformNodes    []TransformNode
	Hits              []hit.Region
	DropTargets       []DropTargetDesc
	ChannelBinds      []ChannelBind
	AccessNodes       []input.AccessNode
	AccessGeos        []AccessGeo
	LayerGeos         []LayerGeo
	OverlayGeos       []OverlayGeo
	AccessFocus       uint64
	DriverOverlays    []scene.DriverOverlayLayer
	Viewports         []ViewportWindow
	Resources         gpu.Resources
	Opaque            bool
	HasExplicitDamage bool
	FullDamage        bool
	DamageRects       []geom.RectF

	// Optional dev metadata (empty/nil in release builds).
	DevItemToNode []uint64
}

// Reset clears snapshot slices while retaining backing capacities for L2 reuse across alternating builders.
func (s *FrameSnapshot) Reset() {
	if s == nil {
		return
	}
	s.SnapGen = 0
	s.Scene.Reset()
	s.TransformNodes = s.TransformNodes[:0]
	s.Hits = s.Hits[:0]
	s.DropTargets = s.DropTargets[:0]
	s.ChannelBinds = s.ChannelBinds[:0]
	s.AccessNodes = s.AccessNodes[:0]
	s.AccessGeos = s.AccessGeos[:0]
	s.LayerGeos = s.LayerGeos[:0]
	s.OverlayGeos = s.OverlayGeos[:0]
	s.AccessFocus = 0
	s.DriverOverlays = s.DriverOverlays[:0]
	s.Viewports = s.Viewports[:0]
	s.Resources = gpu.Resources{}
	s.Opaque = false
	s.HasExplicitDamage = false
	s.FullDamage = false
	s.DamageRects = s.DamageRects[:0]
	s.DevItemToNode = s.DevItemToNode[:0]
}

func (s *FrameSnapshot) asMeta() SceneMeta {
	return SceneMeta{
		SnapGen:        s.SnapGen,
		Opaque:         s.Opaque,
		TransformNodes: s.TransformNodes,
		Hits:           s.Hits,
		DropTargets:    s.DropTargets,
		ChannelBinds:   s.ChannelBinds,
		AccessNodes:    s.AccessNodes,
		AccessGeos:     s.AccessGeos,
		LayerGeos:      s.LayerGeos,
		OverlayGeos:    s.OverlayGeos,
		AccessFocus:    s.AccessFocus,
		DriverOverlays: s.DriverOverlays,
		Viewports:      s.Viewports,
		DevItemToNode:  s.DevItemToNode,
	}
}
