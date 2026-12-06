package scene

import "structs"

// ClipNodeNone marks the root/end of a ClipNodeGPU parent chain.
const ClipNodeNone uint16 = 0xFFFF

// ClipNodeFlag bits stored in ClipNodeGPU.Flags.
const (
	ClipNodeFlagSquircle uint16 = 1 << 0
	ClipNodeFlagBevel    uint16 = 1 << 1
)

// ClipNodeGPU is a 64-byte pointer-free clip node stored in FramePlan.Clips.
// Nested or rotated clips form an ancestor linked list via ParentIndex so GPU
// shaders can evaluate exact intersection of arbitrarily nested rounded/scissor
// and affine-transformed clip regions without fallback rasterization.
type ClipNodeGPU struct {
	_           structs.HostLayout
	InvXform    Transform2D // world -> clip-local inverse affine matrix (24 B)
	Bounds      [4]float32  // local clip rectangle x, y, w, h (16 B)
	Radii       [4]float32  // local corner radii tl, tr, br, bl (16 B)
	ParentIndex uint16      // parent ClipNodeGPU index, or ClipNodeNone (2 B)
	Tier        uint16      // ClipTier for this node (2 B)
	Aux         uint16      // A8 mask slot when Tier == ClipA8Mask (2 B)
	Flags       uint16      // ClipNodeFlagSquircle etc. (2 B)
}
