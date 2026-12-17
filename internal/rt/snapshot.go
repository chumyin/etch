package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt/hit"
	"github.com/ekesti/etch/motion"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/sys/transfer"
)

const ScaleHysteresisRatio = float32(1.25)

// ChannelID packs a 20-bit slot index and 12-bit generation into a uint32 handle.
type ChannelID uint32

// MakeChannelID constructs a ChannelID from a 1-based slot (1..1048575) and generation.
func MakeChannelID(slot, gen uint32) ChannelID {
	if slot == 0 {
		return 0
	}
	return ChannelID((slot & 0xFFFFF) | ((gen & 0xFFF) << 20))
}

func (id ChannelID) Valid() bool  { return id != 0 && (uint32(id)&0xFFFFF) != 0 }
func (id ChannelID) Slot() uint32 { return uint32(id) & 0xFFFFF }
func (id ChannelID) Gen() uint32  { return (uint32(id) >> 20) & 0xFFF }

// ItemHandle addresses a stable slot + generation across snapshot updates.
type ItemHandle struct{ Slot, Gen uint32 }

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
	TargetClipSize
	TargetItemRadius
	TargetClipRadius
	TargetBorderWidth
)

const (
	FLIPFlagPosition uint8 = 1 << iota
	FLIPFlagSize
)

// ExprOp selects a topological expression operator on ChanExpr slots.
type ExprOp uint8

const (
	ExprLerp ExprOp = iota
	ExprClamp
	ExprSmoothstep
	ExprAdd
	ExprMul
	ExprDiv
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
	HasScale, HasOrigin, HasRot, HasSticky, IndependentScale   bool
	Channel, ChannelY, ChannelScale, ChannelScaleY, ChannelRot ChannelID
	ItemSlot, TargetSlot                                       uint32
	ParentXF                                                   uint16
	NodeID                                                     uint64
	NodeGen                                                    uint32
	ExprOp                                                     ExprOp

	FromColor, ToColor                                 [4]float32
	FromScalar, ToScalar                               [4]float32
	BaseTransform                                      scene.Transform2D
	AxisX, AxisY, OriginX, OriginY                     float32
	ScaleBase, ScaleSpan                               float32
	SpringStiffness, SpringDamping, SpringMass         float32
	SpringSettleEps, SpringVelocityEps                 float32
	OutSpringStiffness, OutSpringDamping               float32
	OutSpringMass, OutSpringSettleEps, OutSpringVelEps float32
	HasOutSpring, OutSpringInstant, SuppressHover      bool

	FLIPKey, FLIPParentKey   uint64
	FLIPFlags                uint8
	HasFLIPSpec, FLIPInstant bool
	Bounds, FLIPRelRect      geom.RectF
}

// TransformNode records a node's local transform and topological Parent slot parallel to GPUScene.Transforms.
type TransformNode struct {
	Parent                         uint16
	Is3D, BackfaceCull, SnapPixels bool
	Local2D                        scene.Transform2D
	LocalMat4                      [16]float32
}

// ComposeTransformGPU composes node's local transform onto parGPU at device scale.
func ComposeTransformGPU(parGPU scene.TransformGPU, node TransformNode, scale float32, snapAllowed bool) scene.TransformGPU {
	if !node.Is3D && parGPU.IsPersp == 0 {
		par2D := scene.Transform2D{parGPU.H[0][0], parGPU.H[1][0], parGPU.H[0][1], parGPU.H[1][1], parGPU.H[0][3], parGPU.H[1][3]}
		loc, snap := node.Local2D, snapAllowed && node.SnapPixels
		if node.Parent != 0 {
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
			Is3D: true, BackfaceCull: xf.FrontFacing != 0,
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
	ViewportID                     uint64
	ScrollChannelX, ScrollChannelY ChannelID
	ViewportW, ViewportH           float32
	OverscanPx, TriggerThresholdPx float32
	OriginX, OriginY               float32
	ContentW, ContentH             float32
}

// ViewportNeed is emitted to L2 via Surface.OnViewportNeed when L1 scroll moves near an overscan edge.
type ViewportNeed struct {
	ViewportID                             uint64
	OffsetX, OffsetY, ViewportW, ViewportH float32
}

// DropTargetDesc declares a drop target node and its accepted transfer formats across L2->L1.
type DropTargetDesc struct {
	NodeID        uint64
	Gen           uint32
	AcceptFormats []transfer.Format
}

// DropHit records an L1-resolved drop target candidate along with local coordinates.
type DropHit struct {
	NodeID         uint64
	Gen            uint32
	LocalX, LocalY float32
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

type AccessGeo struct {
	NodeID uint64
	XFIdx  uint16
	Local  geom.RectF
}

type LayerGeo struct {
	OpIdx uint32
	XFIdx uint16
	Local geom.RectF
}

type OverlayGeo struct {
	LayerIdx             uint32
	XFIdx                uint16
	LocalRect, LocalClip geom.RectF
}

// SceneMeta holds live L1 non-GPU scene metadata materialized by SceneStore alongside Surface.workScene.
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
	DevItemToNode  []uint64
}

// Reset clears metadata slices while retaining backing capacities.
func (m *SceneMeta) Reset() {
	if m == nil {
		return
	}
	m.SnapGen, m.Opaque, m.AccessFocus = 0, false, 0
	m.TransformNodes, m.Hits, m.DropTargets = m.TransformNodes[:0], m.Hits[:0], m.DropTargets[:0]
	m.ChannelBinds, m.AccessNodes, m.AccessGeos = m.ChannelBinds[:0], m.AccessNodes[:0], m.AccessGeos[:0]
	m.LayerGeos, m.OverlayGeos, m.DriverOverlays = m.LayerGeos[:0], m.OverlayGeos[:0], m.DriverOverlays[:0]
	m.Viewports, m.DevItemToNode = m.Viewports[:0], m.DevItemToNode[:0]
}
