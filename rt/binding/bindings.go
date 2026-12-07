package binding

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

// ColorBindingSpec declaratively composes a GPU ParamEntry from Tokens + Look + Scalars + Motion.
type ColorBindingSpec struct {
	Target         scene.ParamID
	Base           TokenID
	BaseColor      [4]float32 // literal premultiplied RGBA used when Base == 0
	Hover          TokenID
	Press          TokenID
	Focus          TokenID
	Disabled       TokenID
	StateColors    [4][4]float32 // literal premul RGBA per LookChannel when TokenID == 0 and bit (1<<ch) is set in StateColorMask
	StateColorMask uint8         // bitmask of (1 << LookChannel)
	Look           LookID
	Mix            MixSpace
	OpacityMotion  motion.TrackID
	MixMotion      motion.TrackID
	Scalars        [4]float32
	MixScalar      ScalarID
	MixExpr        ExprID
	MixTarget      TokenID
	MixColor       [4]float32 // literal premultiplied RGBA mix target when MixTarget == 0 && HasMixColor
	HasMixColor    bool
	OpacityScalar  ScalarID
	ScalarChannels [4]ScalarID
}

type colorBindSlot struct {
	alive        bool
	initialized  bool
	dirty        bool
	lastMotion   bool
	inMotionList bool
	gen          uint32
	flushEpoch   uint64
	spec         ColorBindingSpec
	last         scene.ParamEntry
	links        []LinkID
}

func (t *Table) attachColorDeps(id ColorBindingID, spec ColorBindingSpec) {
	for _, tok := range [6]TokenID{spec.Base, spec.Hover, spec.Press, spec.Focus, spec.Disabled, spec.MixTarget} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].colorDeps = appendUniqueID(t.tokens[tok].colorDeps, id)
		}
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.colorDeps = appendUniqueID(l.colorDeps, id)
	}
	for _, scID := range [6]ScalarID{spec.MixScalar, spec.OpacityScalar, spec.ScalarChannels[0], spec.ScalarChannels[1], spec.ScalarChannels[2], spec.ScalarChannels[3]} {
		if _, scSlot := t.scalarSlotFor(scID); scSlot != nil {
			scSlot.colorDeps = appendUniqueID(scSlot.colorDeps, id)
		}
	}
	if spec.MixExpr != 0 {
		if _, ex := t.exprSlotFor(spec.MixExpr); ex != nil {
			t.addExprEdgeUnique(&ex.outColorHead, uint32(id))
		}
	}
	if spec.OpacityMotion.IsValid() || spec.MixMotion.IsValid() {
		t.trackColors = appendUniqueID(t.trackColors, id)
	}
}

func (t *Table) detachColorDeps(id ColorBindingID, spec ColorBindingSpec) {
	for _, tok := range [6]TokenID{spec.Base, spec.Hover, spec.Press, spec.Focus, spec.Disabled, spec.MixTarget} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].colorDeps = swapRemoveID(t.tokens[tok].colorDeps, id)
		}
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.colorDeps = swapRemoveID(l.colorDeps, id)
	}
	for _, scID := range [6]ScalarID{spec.MixScalar, spec.OpacityScalar, spec.ScalarChannels[0], spec.ScalarChannels[1], spec.ScalarChannels[2], spec.ScalarChannels[3]} {
		if _, scSlot := t.scalarSlotFor(scID); scSlot != nil {
			scSlot.colorDeps = swapRemoveID(scSlot.colorDeps, id)
		}
	}
	if spec.MixExpr != 0 {
		if _, ex := t.exprSlotFor(spec.MixExpr); ex != nil {
			t.removeExprEdge(&ex.outColorHead, uint32(id))
		}
	}
	if spec.OpacityMotion.IsValid() || spec.MixMotion.IsValid() {
		t.trackColors = swapRemoveID(t.trackColors, id)
	}
}

// AddColorBinding registers a composed ColorBinding driving spec.Target ParamID.
func (t *Table) AddColorBinding(spec ColorBindingSpec) ColorBindingID {
	var id ColorBindingID
	if n := len(t.freeColors); n > 0 {
		id = t.freeColors[n-1]
		t.freeColors = t.freeColors[:n-1]
	} else {
		id = ColorBindingID(len(t.colors))
		t.colors = append(t.colors, colorBindSlot{})
	}
	gen := nextGen32(t.colors[id].gen)
	t.colors[id] = colorBindSlot{alive: true, gen: gen, spec: spec}
	t.attachColorDeps(id, spec)
	t.markColorDirty(id)
	return id
}

// SetColorBinding updates ColorBinding id in place while preserving slot id/gen and live Links.
func (t *Table) SetColorBinding(id ColorBindingID, spec ColorBindingSpec) bool {
	if id == 0 || int(id) >= len(t.colors) || !t.colors[id].alive {
		return false
	}
	cb := &t.colors[id]
	if cb.spec == spec {
		return true
	}
	t.detachColorDeps(id, cb.spec)
	cb.spec = spec
	t.attachColorDeps(id, spec)
	t.markColorDirty(id)
	return true
}

// FreeColorBinding releases id and cleans reverse dependencies without disturbing scene.ParamTable directly.
func (t *Table) FreeColorBinding(id ColorBindingID) {
	if id == 0 || int(id) >= len(t.colors) || !t.colors[id].alive {
		return
	}
	cb := &t.colors[id]
	t.detachColorDeps(id, cb.spec)
	if cb.inMotionList {
		t.motionColors = swapRemoveID(t.motionColors, id)
	}
	t.resetLinkColor(id)
	gen := cb.gen
	*cb = colorBindSlot{gen: gen}
	t.freeColors = append(t.freeColors, id)
}

// BrushBindingSpec declaratively composes a GPU BrushGPU fill from Tokens + Look.
type BrushBindingSpec struct {
	Target     scene.BrushID
	Kind       scene.BrushKind
	Flags      uint32
	P0         [2]float32
	P1         [2]float32
	Stops      [2]float32
	StartBase  TokenID
	StartHover TokenID
	StartPress TokenID
	StartFocus TokenID
	EndBase    TokenID
	EndHover   TokenID
	EndPress   TokenID
	EndFocus   TokenID
	Look       LookID
	Mix        MixSpace
	MixScalar  ScalarID
	StartMix   TokenID
	EndMix     TokenID
}

type brushBindSlot struct {
	alive       bool
	initialized bool
	dirty       bool
	gen         uint32
	spec        BrushBindingSpec
	last        scene.BrushGPU
}

func (t *Table) attachBrushDeps(id BrushBindingID, spec BrushBindingSpec) {
	for _, tok := range [10]TokenID{
		spec.StartBase, spec.StartHover, spec.StartPress, spec.StartFocus,
		spec.EndBase, spec.EndHover, spec.EndPress, spec.EndFocus,
		spec.StartMix, spec.EndMix,
	} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].brushDeps = appendUniqueID(t.tokens[tok].brushDeps, id)
		}
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.brushDeps = appendUniqueID(l.brushDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(spec.MixScalar); scSlot != nil {
		scSlot.brushDeps = appendUniqueID(scSlot.brushDeps, id)
	}
}

func (t *Table) detachBrushDeps(id BrushBindingID, spec BrushBindingSpec) {
	for _, tok := range [10]TokenID{
		spec.StartBase, spec.StartHover, spec.StartPress, spec.StartFocus,
		spec.EndBase, spec.EndHover, spec.EndPress, spec.EndFocus,
		spec.StartMix, spec.EndMix,
	} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].brushDeps = swapRemoveID(t.tokens[tok].brushDeps, id)
		}
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.brushDeps = swapRemoveID(l.brushDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(spec.MixScalar); scSlot != nil {
		scSlot.brushDeps = swapRemoveID(scSlot.brushDeps, id)
	}
}

// AddBrushBinding registers a composed BrushBinding driving spec.Target BrushID.
func (t *Table) AddBrushBinding(spec BrushBindingSpec) BrushBindingID {
	var id BrushBindingID
	if n := len(t.freeBrushes); n > 0 {
		id = t.freeBrushes[n-1]
		t.freeBrushes = t.freeBrushes[:n-1]
	} else {
		id = BrushBindingID(len(t.brushes))
		t.brushes = append(t.brushes, brushBindSlot{})
	}
	gen := nextGen32(t.brushes[id].gen)
	t.brushes[id] = brushBindSlot{alive: true, gen: gen, spec: spec}
	t.attachBrushDeps(id, spec)
	t.markBrushDirty(id)
	return id
}

// SetBrushGeometry updates P0, P1, and Stops of BrushBinding id in place while preserving slot gen.
func (t *Table) SetBrushGeometry(id BrushBindingID, p0, p1, stops [2]float32) bool {
	if id == 0 || int(id) >= len(t.brushes) || !t.brushes[id].alive {
		return false
	}
	s := &t.brushes[id].spec
	if s.P0 == p0 && s.P1 == p1 && s.Stops == stops {
		return true
	}
	s.P0, s.P1, s.Stops = p0, p1, stops
	t.markBrushDirty(id)
	return true
}

// FreeBrushBinding releases id and removes reverse dependencies.
func (t *Table) FreeBrushBinding(id BrushBindingID) {
	if id == 0 || int(id) >= len(t.brushes) || !t.brushes[id].alive {
		return
	}
	bb := &t.brushes[id]
	t.detachBrushDeps(id, bb.spec)
	gen := bb.gen
	*bb = brushBindSlot{gen: gen}
	t.freeBrushes = append(t.freeBrushes, id)
}

// LayerBindingSpec declaratively composes a LayerGPU slot from layout base coords,
// Scroll/Spring/Tween motion tracks, and optional interaction look offsets.
type LayerBindingSpec struct {
	Target            scene.LayerID
	BaseX             float32
	BaseY             float32
	BaseScaleX        float32 // 0 defaults to 1 unless ExplicitBaseScale is set
	BaseScaleY        float32 // 0 defaults to 1 unless ExplicitBaseScale is set
	ExplicitBaseScale bool
	BaseRot           float32
	BaseOpacity       float32
	OriginX           float32 // pivot X in layer-local DIPs
	OriginY           float32 // pivot Y in layer-local DIPs

	ScrollX    motion.TrackID
	ScrollY    motion.TrackID
	TranslateX motion.TrackID
	TranslateY motion.TrackID
	ScaleX     motion.TrackID
	ScaleY     motion.TrackID
	Rotation   motion.TrackID
	Opacity    motion.TrackID

	Look             LookID
	HoverLiftY       float32
	HoverOpacity     float32    // optional hover opacity multiplier when non-zero
	PressScale       float32    // e.g. 0.97 on press when non-zero
	StateOpacity     [4]float32 // target opacity per LookChannel when bit (1<<ch) is set in StateOpacityMask
	StateOpacityMask uint8      // bitmask of (1 << LookChannel)
	HasClip          bool
	ClipFlags        scene.LayerFlags
	BaseClip         geom.RectF
	BaseClipRadii    [4]float32
	ClipMaskSlot     uint16
}

type layerBindSlot struct {
	alive              bool
	initialized        bool
	dirty              bool
	lastMotion         bool
	lastSubpixelMotion bool
	inMotionList       bool
	hasMotionTracks    bool
	lastHasClip        bool
	gen                uint32
	flushEpoch         uint64
	spec               LayerBindingSpec
	lastTr             scene.Transform2D
	lastOpacity        float32
	lastClip           geom.RectF
	lastClipFlags      scene.LayerFlags
	lastClipRadii      [4]float32
	lastClipMask       uint16
	links              []LinkID
}

func normalizeLayerSpec(spec LayerBindingSpec) LayerBindingSpec {
	if !spec.ExplicitBaseScale {
		if spec.BaseScaleX == 0 {
			spec.BaseScaleX = 1
		}
		if spec.BaseScaleY == 0 {
			spec.BaseScaleY = 1
		}
	}
	return spec
}

func layerSpecHasTracks(spec LayerBindingSpec) bool {
	return spec.ScrollX.IsValid() || spec.ScrollY.IsValid() ||
		spec.TranslateX.IsValid() || spec.TranslateY.IsValid() ||
		spec.ScaleX.IsValid() || spec.ScaleY.IsValid() ||
		spec.Rotation.IsValid() || spec.Opacity.IsValid()
}

// AddLayerBinding registers a composed LayerBinding driving spec.Target LayerID.
func (t *Table) AddLayerBinding(spec LayerBindingSpec) LayerBindingID {
	spec = normalizeLayerSpec(spec)
	var id LayerBindingID
	if n := len(t.freeLayers); n > 0 {
		id = t.freeLayers[n-1]
		t.freeLayers = t.freeLayers[:n-1]
	} else {
		id = LayerBindingID(len(t.layers))
		t.layers = append(t.layers, layerBindSlot{})
	}
	gen := nextGen32(t.layers[id].gen)
	hasTracks := layerSpecHasTracks(spec)
	t.layers[id] = layerBindSlot{alive: true, gen: gen, hasMotionTracks: hasTracks, spec: spec}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.layerDeps = appendUniqueID(l.layerDeps, id)
	}
	if hasTracks {
		t.trackLayers = appendUniqueID(t.trackLayers, id)
	}
	t.markLayerDirty(id)
	return id
}

// SetLayerBinding updates LayerBinding id in place while preserving slot id/gen and live Links.
func (t *Table) SetLayerBinding(id LayerBindingID, spec LayerBindingSpec) bool {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return false
	}
	spec = normalizeLayerSpec(spec)
	lb := &t.layers[id]
	if lb.spec == spec {
		return true
	}
	if _, l := t.lookSlotFor(lb.spec.Look); l != nil {
		l.layerDeps = swapRemoveID(l.layerDeps, id)
	}
	if lb.hasMotionTracks {
		t.trackLayers = swapRemoveID(t.trackLayers, id)
	}
	hasTracks := layerSpecHasTracks(spec)
	lb.spec = spec
	lb.hasMotionTracks = hasTracks
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.layerDeps = appendUniqueID(l.layerDeps, id)
	}
	if hasTracks {
		t.trackLayers = appendUniqueID(t.trackLayers, id)
	}
	t.markLayerDirty(id)
	return true
}

// SetLayerClip updates the clip configuration of LayerBinding id in place while
// preserving slot generation and live Links targeting id.
func (t *Table) SetLayerClip(id LayerBindingID, hasClip bool, flags scene.LayerFlags, bounds geom.RectF, radii [4]float32, maskSlot uint16) bool {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return false
	}
	s := &t.layers[id].spec
	if s.HasClip == hasClip && s.ClipFlags == flags && s.BaseClip == bounds && s.BaseClipRadii == radii && s.ClipMaskSlot == maskSlot {
		return true
	}
	s.HasClip, s.ClipFlags, s.BaseClip, s.BaseClipRadii, s.ClipMaskSlot = hasClip, flags, bounds, radii, maskSlot
	t.markLayerDirty(id)
	return true
}

// SetLayerBase updates the layout base coordinates/opacity of LayerBinding id and marks dirty.
func (t *Table) SetLayerBase(id LayerBindingID, x, y, scaleX, scaleY, rot, opacity float32) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	if !t.layers[id].spec.ExplicitBaseScale {
		if scaleX == 0 {
			scaleX = 1
		}
		if scaleY == 0 {
			scaleY = 1
		}
	}
	t.SetLayerBaseExact(id, x, y, scaleX, scaleY, rot, opacity)
}

// SetLayerBaseExact updates the base coordinates/scale/rotation/opacity without coercing 0 scale to 1.
func (t *Table) SetLayerBaseExact(id LayerBindingID, x, y, scaleX, scaleY, rot, opacity float32) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	s := &t.layers[id].spec
	if s.BaseX == x && s.BaseY == y && s.BaseScaleX == scaleX && s.BaseScaleY == scaleY && s.BaseRot == rot && s.BaseOpacity == opacity {
		return
	}
	s.BaseX, s.BaseY, s.BaseScaleX, s.BaseScaleY, s.BaseRot, s.BaseOpacity = x, y, scaleX, scaleY, rot, opacity
	t.markLayerDirty(id)
}

// SetLayerOrigin updates the pivot origin (in layer-local DIPs) of LayerBinding id in place.
func (t *Table) SetLayerOrigin(id LayerBindingID, ox, oy float32) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	s := &t.layers[id].spec
	if s.OriginX == ox && s.OriginY == oy {
		return
	}
	s.OriginX, s.OriginY = ox, oy
	t.markLayerDirty(id)
}

// LayerDynamicTranslation returns the live dynamic translation delta (tracks, look hover lift,
// and Tier-2 DX/DY links) added on top of LayerBinding id's static BaseX/BaseY.
func (t *Table) LayerDynamicTranslation(id LayerBindingID, mot *motion.Manager) (dx, dy float32) {
	if t == nil || id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return 0, 0
	}
	lb := &t.layers[id]
	if mot != nil && lb.hasMotionTracks {
		if v, ok := mot.Value(lb.spec.ScrollX); ok {
			dx -= v
		}
		if v, ok := mot.Value(lb.spec.ScrollY); ok {
			dy -= v
		}
		if v, ok := mot.Value(lb.spec.TranslateX); ok {
			dx += v
		}
		if v, ok := mot.Value(lb.spec.TranslateY); ok {
			dy += v
		}
	}
	if _, lookPtr := t.lookSlotFor(lb.spec.Look); lookPtr != nil && lb.spec.HoverLiftY != 0 {
		dy += lb.spec.HoverLiftY * lookPtr.weights[ChannelHover]
	}
	if int(id) < len(t.linkHasLayer) {
		lmask := t.linkHasLayer[id]
		if lmask&linkLayerBitDX != 0 {
			dx += t.linkDX[id]
		}
		if lmask&linkLayerBitDY != 0 {
			dy += t.linkDY[id]
		}
	}
	return dx, dy
}

// LayerDynamicScale returns the live dynamic scale multipliers (motion tracks, look press scale,
// and Tier-2 scale links) applied on top of LayerBinding id's static BaseScaleX/BaseScaleY.
func (t *Table) LayerDynamicScale(id LayerBindingID, mot *motion.Manager) (sx, sy float32) {
	sx, sy = 1, 1
	if t == nil || id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return sx, sy
	}
	lb := &t.layers[id]
	if mot != nil && lb.hasMotionTracks {
		if v, ok := mot.Value(lb.spec.ScaleX); ok {
			sx *= v
		}
		if v, ok := mot.Value(lb.spec.ScaleY); ok {
			sy *= v
		}
	}
	if _, lookPtr := t.lookSlotFor(lb.spec.Look); lookPtr != nil && lb.spec.PressScale != 0 {
		sDelta := (lb.spec.PressScale - 1) * lookPtr.weights[ChannelPress]
		sx *= 1 + sDelta
		sy *= 1 + sDelta
	}
	if int(id) < len(t.linkHasLayer) {
		lmask := t.linkHasLayer[id]
		if lmask&linkLayerBitScale != 0 {
			sx *= t.linkScale[id]
			sy *= t.linkScale[id]
		}
		if lmask&linkLayerBitScaleX != 0 {
			sx *= t.linkScaleX[id]
		}
		if lmask&linkLayerBitScaleY != 0 {
			sy *= t.linkScaleY[id]
		}
	}
	return sx, sy
}

// FreeLayerBinding releases id, clears reverse dependencies, and queues clearing
// LayerInMotion on the target layer if it was mid-motion.
func (t *Table) FreeLayerBinding(id LayerBindingID) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	lb := &t.layers[id]
	if _, l := t.lookSlotFor(lb.spec.Look); l != nil {
		l.layerDeps = swapRemoveID(l.layerDeps, id)
	}
	if lb.hasMotionTracks {
		t.trackLayers = swapRemoveID(t.trackLayers, id)
	}
	if lb.inMotionList {
		t.motionLayers = swapRemoveID(t.motionLayers, id)
	}
	if lb.lastSubpixelMotion && lb.spec.Target != 0 {
		t.clearMotionLayers = append(t.clearMotionLayers, lb.spec.Target)
	}
	t.resetLinkLayer(id)
	gen := lb.gen
	*lb = layerBindSlot{gen: gen}
	t.freeLayers = append(t.freeLayers, id)
}

func (t *Table) resolveColor(baseTok, hoverTok, pressTok, focusTok, disTok TokenID, lookID LookID, space MixSpace) [4]float32 {
	return t.resolveColorFromBase(t.tokenColor(baseTok), hoverTok, pressTok, focusTok, disTok, [4][4]float32{}, 0, lookID, space)
}

var lookPrecedenceOrder = [4]LookChannel{ChannelHover, ChannelFocus, ChannelPress, ChannelDisabled}

func (t *Table) resolveColorFromBase(col [4]float32, hoverTok, pressTok, focusTok, disTok TokenID, stateColors [4][4]float32, stateMask uint8, lookID LookID, space MixSpace) [4]float32 {
	_, l := t.lookSlotFor(lookID)
	if l == nil {
		return col
	}
	toks := [4]TokenID{
		ChannelHover:    hoverTok,
		ChannelPress:    pressTok,
		ChannelFocus:    focusTok,
		ChannelDisabled: disTok,
	}
	for _, ch := range lookPrecedenceOrder {
		w := l.weights[ch]
		if w <= 0 {
			continue
		}
		var tgt [4]float32
		hasTgt := false
		if toks[ch] != 0 {
			tgt = t.tokenColor(toks[ch])
			hasTgt = true
		} else if stateMask&(1<<ch) != 0 {
			tgt = stateColors[ch]
			hasTgt = true
		}
		if hasTgt {
			col = MixPremul(space, col, tgt, w)
		}
	}
	return col
}
