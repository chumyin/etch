package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
)

const docBandSize = 4

type docBandCache struct {
	segID       rt.SegmentID
	startPara   int
	endPara     int
	bandHash    uint64
	repackEpoch uint64
	paraGens    [docBandSize]uint64
	paraY       [docBandSize]float32
	paraH       [docBandSize]float32
	ox, oy      float32
	scale       float32
	col         [4]float32
	baseXF      uint16
	baseClip    int32
	localBounds geom.RectF
	valid       bool
	devOn       bool
}

type segEmitCtx struct {
	xfIdx          uint16
	clipIdx        int32
	hasParClip     bool
	axisClip       bool
	hasClip        bool
	inDynamicXF    bool
	inDynamicScale bool
	inPassThrough  bool
	scale          float32
	parentXF       scene.TransformGPU
	parClip        scene.ClipNode
	axisRect       [4]float32
	clip           geom.RectF
}

func (sc *segEmitCtx) clipXFInvalid() bool {
	return sc.hasParClip && sc.parClip.XFIdx != 0 && sc.parClip.XFIdx != uint32(sc.xfIdx)
}

// retainedSeg holds shared L1 segment ownership, capture context, local damage bounds,
// and validity state across scope, text, and draw retained segments.
type retainedSeg struct {
	segID      rt.SegmentID
	orderIdx   uint32
	ctx        segEmitCtx
	absX, absY float32
	localBnds  geom.RectF
	hasLocal   bool
	valid      bool
	devOn      bool
}

func (rs *retainedSeg) active() bool {
	return rs.valid && rs.segID != 0
}

func (rs *retainedSeg) ctxMatches(sc *segEmitCtx, devOn, hasClip bool, clip geom.RectF) bool {
	return rs.valid && rs.segID != 0 && rs.devOn == devOn &&
		rs.ctx.scale == sc.scale && rs.ctx.inDynamicXF == sc.inDynamicXF && rs.ctx.inDynamicScale == sc.inDynamicScale &&
		rs.ctx.parentXF == sc.parentXF && rs.ctx.hasParClip == sc.hasParClip &&
		(!sc.hasParClip || rs.ctx.parClip == sc.parClip) &&
		(!hasClip || (rs.ctx.hasClip && rs.ctx.clip == clip))
}

func (rs *retainedSeg) retire(deletes *[]rt.SegmentID) {
	if rs.segID != 0 {
		*deletes = append(*deletes, rs.segID)
		rs.segID = 0
	}
	rs.valid, rs.hasLocal = false, false
}

func (rs *retainedSeg) appendLocalDamage(dst []geom.RectF, nb geom.RectF, hasNB bool) []geom.RectF {
	if rs.hasLocal {
		dst = append(dst, rs.localBnds)
	}
	if hasNB {
		dst = append(dst, nb)
	}
	return dst
}
