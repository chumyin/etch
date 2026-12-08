package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

var (
	statePrecedenceDesc = [4]binding.LookChannel{
		binding.ChannelDisabled,
		binding.ChannelPress,
		binding.ChannelFocus,
		binding.ChannelHover,
	}
	statePrecedenceAsc = [4]binding.LookChannel{
		binding.ChannelHover,
		binding.ChannelFocus,
		binding.ChannelPress,
		binding.ChannelDisabled,
	}
)

func lookFlagForChannel(ch binding.LookChannel) binding.LookFlags {
	switch ch {
	case binding.ChannelHover:
		return binding.LookHovered
	case binding.ChannelPress:
		return binding.LookPressed
	case binding.ChannelFocus:
		return binding.LookFocused
	case binding.ChannelDisabled:
		return binding.LookDisabled
	default:
		return 0
	}
}

func effectiveLookFlags(f binding.LookFlags) binding.LookFlags {
	if f&binding.LookDisabled != 0 {
		return f &^ (binding.LookHovered | binding.LookPressed)
	}
	return f
}

func cspHasMask(csp *coldStatePaint, bit uint8) bool {
	return (csp.masks[0]|csp.masks[1]|csp.masks[2]|csp.masks[3])&bit != 0
}

func unpackRGBA8Premul(rgba uint32) [4]float32 {
	if rgba == 0 {
		return [4]float32{}
	}
	return [4]float32{
		float32(rgba&0xff) / 255.0,
		float32((rgba>>8)&0xff) / 255.0,
		float32((rgba>>16)&0xff) / 255.0,
		float32((rgba>>24)&0xff) / 255.0,
	}
}

// Hover configures visual overrides (Bg, Fg, Border, Opacity) applied while
// this node or a descendant is hovered. Multiple Hover/HoverBg calls merge cleanly.
func (h Handle) Hover(s Style) Handle {
	if h.id != 0 {
		h.c.v.setNodeStateStyle(h.id, binding.ChannelHover, s)
	}
	return h
}

// Press configures visual overrides (Bg, Fg, Border, Opacity) applied while
// this node or a descendant is pressed with the primary pointer button.
func (h Handle) Press(s Style) Handle {
	if h.id != 0 {
		h.c.v.setNodeStateStyle(h.id, binding.ChannelPress, s)
	}
	return h
}

// Focus configures visual overrides (Bg, Fg, Border, Opacity) applied while
// focus is visible on this node (keyboard navigation or active TextInput).
func (h Handle) Focus(s Style) Handle {
	if h.id != 0 {
		h.c.v.setNodeStateStyle(h.id, binding.ChannelFocus, s)
	}
	return h
}

// DisabledStyle configures visual overrides (Bg, Fg, Border, Opacity) applied
// while Disabled(true) is set on this node, suppressing Hover and Press overrides.
func (h Handle) DisabledStyle(s Style) Handle {
	if h.id != 0 {
		h.c.v.setNodeStateStyle(h.id, binding.ChannelDisabled, s)
	}
	return h
}

// HoverBg sets the background Color applied while hovered.
// Shorthand for h.Hover(ui.Style{}.Bg(c)).
func (h Handle) HoverBg(c Color) Handle { return h.Hover(Style{}.Bg(c)) }

// HoverBorder sets the Border applied while hovered.
// Shorthand for h.Hover(ui.Style{}.Border(b)).
func (h Handle) HoverBorder(b Border) Handle { return h.Hover(Style{}.Border(b)) }

// PressBg sets the background Color applied while pressed.
// Shorthand for h.Press(ui.Style{}.Bg(c)).
func (h Handle) PressBg(c Color) Handle { return h.Press(Style{}.Bg(c)) }

// FocusBorder sets the Border applied while focus is visible on this node.
// Shorthand for h.Focus(ui.Style{}.Border(b)).
func (h Handle) FocusBorder(b Border) Handle { return h.Focus(Style{}.Border(b)) }

// LookTransition opts this node's interactive state overrides (Hover/Press/Focus/
// DisabledStyle) into smooth spring-driven GPU transitions using spec. When called
// with no arguments (or with zero sub-specs), unset sub-specs default to DefaultLookSpec.
func (h Handle) LookTransition(spec ...LookSpec) Handle {
	if h.id != 0 {
		s := binding.DefaultLookSpec
		if len(spec) > 0 {
			s = spec[0]
		}
		h.c.v.setNodeLookTransition(h.id, s)
	}
	return h
}

// Group marks this node as an interactive group ancestor whose hover, press,
// and focus channels can be read anywhere in its subtree via GroupHover,
// GroupPress, and GroupFocus without prop-drilling or Go rebuilds.
func (h Handle) Group() Handle {
	if h.id != 0 {
		h.c.v.setNodeGroup(h.id)
	}
	return h
}

// GroupHover returns a 0..1 reactive Float reflecting whether the nearest
// ancestor (or current container) marked with Handle.Group() is hovered.
func GroupHover(c *Ctx) Float { return groupChannel(c, binding.ChannelHover) }

// GroupPress returns a 0..1 reactive Float reflecting whether the nearest
// ancestor (or current container) marked with Handle.Group() is pressed.
func GroupPress(c *Ctx) Float { return groupChannel(c, binding.ChannelPress) }

// GroupFocus returns a 0..1 reactive Float reflecting whether the nearest
// ancestor (or current container) marked with Handle.Group() has visible focus.
func GroupFocus(c *Ctx) Float { return groupChannel(c, binding.ChannelFocus) }

func groupChannel(c *Ctx, ch binding.LookChannel) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{}
	}
	tbl := c.v.surf.Bindings()
	if tbl == nil {
		return Float{}
	}
	v := c.v
	for cur := c.curParent; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		in := v.nodeInteractIf(cur)
		if in == nil || !in.isGroup {
			continue
		}
		if in.groupLook == 0 {
			spec := binding.DefaultLookSpec
			if csp, cse := v.nodeStatePaint(cur); csp != nil && csp.hasTrans && cse != nil {
				spec = cse.spec
			}
			in.groupLook = tbl.AddLook(spec)
			if eff := effectiveLookFlags(in.groupFlags); eff != 0 {
				tbl.SetLookFlag(nil, in.groupLook, eff, true)
			}
		}
		w := tbl.LookWeight(in.groupLook, ch)
		id := c.allocFloatExpr(floatExpr{
			kind:   floatExprLook,
			look:   in.groupLook,
			lookCh: ch,
			val:    w,
		})
		return Float{val: w, handle: id}
	}
	return Float{}
}

func (v *View) setNodeStateStyle(id NodeID, ch binding.LookChannel, s Style) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() || int(ch) >= 4 {
		return
	}
	if s.mask == 0 {
		return
	}

	n := v.nodes.at(int(id))
	cp := v.allocColdPaint(n)
	csp := v.allocColdStatePaint(cp)

	if s.mask&styleBg != 0 {
		csp.masks[ch] |= stateMaskBg
		csp.bgRGBA[ch] = s.bg.PackRGBA8()
	}
	if s.mask&styleFg != 0 {
		csp.masks[ch] |= stateMaskFg
		csp.fgRGBA[ch] = s.fg.PackRGBA8()
	}
	if s.mask&styleOpacity != 0 {
		csp.masks[ch] |= stateMaskOpacity
		csp.opacity[ch] = clamp01(s.opacity)
		v.allocColdLayer(n)
	}
	if s.mask&styleBorder != 0 {
		cse := v.allocColdStateExtra(csp)
		csp.masks[ch] |= stateMaskBorder
		cse.borders[ch] = s.border
	}

	switch ch {
	case binding.ChannelHover:
		v.allocNodeInteract(id).hasHoverStyle = true
	case binding.ChannelPress:
		v.allocNodeInteract(id).hasPressStyle = true
	}

	// Sync current interaction flags in case the node became interactive during rebuild.
	var curFlags binding.LookFlags
	if containsNodeID(v.hoverChain, id) {
		curFlags |= binding.LookHovered
	}
	if containsNodeID(v.pressedChain, id) {
		curFlags |= binding.LookPressed
	}
	if v.nodeShowsFocus(id) {
		curFlags |= binding.LookFocused
	}
	if in := v.nodeInteractIf(id); in != nil && in.focus.Disabled {
		curFlags |= binding.LookDisabled
	}
	csp.activeFlags = curFlags
	n.dirty |= nodeDirtyCommit
}

func (v *View) setNodeLookTransition(id NodeID, spec binding.LookSpec) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	if spec == (binding.LookSpec{}) {
		spec = binding.DefaultLookSpec
	} else {
		if spec.HoverIn == (SpringSpec{}) {
			spec.HoverIn = binding.DefaultLookSpec.HoverIn
		}
		if spec.HoverOut == (SpringSpec{}) {
			spec.HoverOut = binding.DefaultLookSpec.HoverOut
		}
		if spec.PressIn == (SpringSpec{}) {
			spec.PressIn = binding.DefaultLookSpec.PressIn
		}
		if spec.PressOut == (SpringSpec{}) {
			spec.PressOut = binding.DefaultLookSpec.PressOut
		}
		if spec.FocusIn == (SpringSpec{}) {
			spec.FocusIn = binding.DefaultLookSpec.FocusIn
		}
		if spec.FocusOut == (SpringSpec{}) {
			spec.FocusOut = binding.DefaultLookSpec.FocusOut
		}
		if spec.Disable == (SpringSpec{}) {
			spec.Disable = binding.DefaultLookSpec.Disable
		}
	}
	n := v.nodes.at(int(id))
	cp := v.allocColdPaint(n)
	csp := v.allocColdStatePaint(cp)
	cse := v.allocColdStateExtra(csp)
	csp.hasTrans = true
	cse.spec = spec
	if v.surf != nil && v.surf.Bindings() != nil {
		tbl := v.surf.Bindings()
		if cse.look != 0 {
			tbl.SetLookSpec(cse.look, spec)
		}
		if in := v.nodeInteractIf(id); in != nil && in.groupLook != 0 {
			tbl.SetLookSpec(in.groupLook, spec)
		}
	}
}

func (v *View) currentInteractiveFlags(id NodeID) binding.LookFlags {
	var flags binding.LookFlags
	if containsNodeID(v.hoverChain, id) {
		flags |= binding.LookHovered
	}
	if containsNodeID(v.pressedChain, id) {
		flags |= binding.LookPressed
	}
	if v.nodeShowsFocus(id) {
		flags |= binding.LookFocused
	}
	if in := v.nodeInteractIf(id); in != nil && in.focus.Disabled {
		flags |= binding.LookDisabled
	}
	return flags
}

func (v *View) setNodeGroup(id NodeID) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	in := v.allocNodeInteract(id)
	in.isGroup = true
	in.groupFlags = v.currentInteractiveFlags(id)
	if in.groupLook != 0 && v.surf != nil && v.surf.Bindings() != nil {
		tbl := v.surf.Bindings()
		eff := effectiveLookFlags(in.groupFlags)
		curLookFlags := tbl.LookFlagsOf(in.groupLook)
		if eff != curLookFlags {
			var mot *motion.Manager
			if csp, _ := v.nodeStatePaint(id); csp != nil && csp.hasTrans {
				mot = v.surf.Motion()
			}
			diff := eff ^ curLookFlags
			for _, bit := range [4]binding.LookFlags{binding.LookHovered, binding.LookPressed, binding.LookFocused, binding.LookDisabled} {
				if diff&bit != 0 {
					tbl.SetLookFlag(mot, in.groupLook, bit, eff&bit != 0)
				}
			}
		}
	}
}

func (v *View) nodeHasStatePaint(n *hotNode) bool {
	return n.coldPaint != 0 && v.coldPaints.at(int(n.coldPaint)).stateIdx != 0
}

func (v *View) nodeStatePaint(id NodeID) (*coldStatePaint, *coldStateExtra) {
	if id == 0 || int(id) >= v.nodes.len() {
		return nil, nil
	}
	n := v.nodes.at(int(id))
	if n.coldPaint == 0 {
		return nil, nil
	}
	sIdx := v.coldPaints.at(int(n.coldPaint)).stateIdx
	if sIdx == 0 {
		return nil, nil
	}
	csp := v.coldStatePaints.at(int(sIdx))
	var cse *coldStateExtra
	if csp.extraIdx != 0 {
		cse = &v.coldStateExtras[csp.extraIdx]
	}
	return csp, cse
}

func (v *View) syncNodeDisabledFlag(id NodeID, disabled bool) {
	v.setNodeInteractiveFlag(id, binding.LookDisabled, disabled)
}

func (v *View) setNodeInteractiveFlag(id NodeID, flag binding.LookFlags, on bool) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	v.syncNodeSelfStateFlag(id, flag, on)
	v.syncNodeGroupFlag(id, flag, on)
}

func (v *View) syncNodeSelfStateFlag(id NodeID, flag binding.LookFlags, on bool) {
	n := v.nodes.at(int(id))
	if n.coldPaint == 0 {
		return
	}
	sIdx := v.coldPaints.at(int(n.coldPaint)).stateIdx
	if sIdx == 0 {
		return
	}
	csp := v.coldStatePaints.at(int(sIdx))

	var nextFlags binding.LookFlags
	if on {
		nextFlags = csp.activeFlags | flag
	} else {
		nextFlags = csp.activeFlags &^ flag
	}
	if nextFlags == csp.activeFlags {
		return
	}

	oldEff := effectiveLookFlags(csp.activeFlags)
	newEff := effectiveLookFlags(nextFlags)
	csp.activeFlags = nextFlags
	if oldEff == newEff {
		return
	}

	if !csp.hasTrans {
		diff := oldEff ^ newEff
		affected := false
		for ch := range binding.LookChannel(4) {
			if diff&lookFlagForChannel(ch) != 0 && csp.masks[ch] != 0 {
				affected = true
				break
			}
		}
		if !affected {
			return
		}
		v.markNodeDirty(id, nodeDirtyCommit|nodeDirtyStatePaint)
		if v.surf != nil {
			if cspHasMask(csp, stateMaskOpacity) {
				v.surf.MarkDirty(input.DirtyMotion | input.DirtyPaint)
			} else {
				v.surf.MarkDirty(input.DirtyPaint)
			}
		}
		return
	}

	if v.surf == nil || v.surf.Bindings() == nil {
		v.markNodeDirty(id, nodeDirtyCommit|nodeDirtyStatePaint)
		if v.surf != nil {
			v.surf.MarkDirty(input.DirtyPaint)
		}
		return
	}
	tbl := v.surf.Bindings()
	mot := v.surf.Motion()
	cse := v.allocColdStateExtra(csp)
	if cse.look == 0 {
		if newEff == 0 {
			return
		}
		cse.look = tbl.AddLook(cse.spec)
		if !cse.inActiveList {
			cse.inActiveList = true
			v.activeStateLookNodes = append(v.activeStateLookNodes, id)
		}
		tbl.SetLookFlag(mot, cse.look, newEff, true)
		v.markNodeDirty(id, nodeDirtyCommit|nodeDirtyStatePaint)
		v.surf.MarkDirty(input.DirtyMotion)
		return
	}

	diff := oldEff ^ newEff
	for _, bit := range [4]binding.LookFlags{binding.LookHovered, binding.LookPressed, binding.LookFocused, binding.LookDisabled} {
		if diff&bit != 0 {
			tbl.SetLookFlag(mot, cse.look, bit, newEff&bit != 0)
		}
	}
	v.surf.MarkDirty(input.DirtyMotion)
}

func (v *View) syncNodeGroupFlag(id NodeID, flag binding.LookFlags, on bool) {
	in := v.nodeInteractIf(id)
	if in == nil || !in.isGroup {
		return
	}
	var nextFlags binding.LookFlags
	if on {
		nextFlags = in.groupFlags | flag
	} else {
		nextFlags = in.groupFlags &^ flag
	}
	if nextFlags == in.groupFlags {
		return
	}
	oldEff := effectiveLookFlags(in.groupFlags)
	newEff := effectiveLookFlags(nextFlags)
	in.groupFlags = nextFlags
	if oldEff == newEff || in.groupLook == 0 || v.surf == nil || v.surf.Bindings() == nil {
		return
	}
	tbl := v.surf.Bindings()
	var mot *motion.Manager
	if csp, _ := v.nodeStatePaint(id); csp != nil && csp.hasTrans {
		mot = v.surf.Motion()
	}
	diff := oldEff ^ newEff
	for _, bit := range [4]binding.LookFlags{binding.LookHovered, binding.LookPressed, binding.LookFocused, binding.LookDisabled} {
		if diff&bit != 0 {
			tbl.SetLookFlag(mot, in.groupLook, bit, newEff&bit != 0)
		}
	}
	v.surf.MarkDirty(input.DirtyMotion)
}

func (v *View) beginPointerPress(target NodeID) {
	if len(v.pressedChain) > 0 {
		v.clearPointerPress()
	}
	for cur := target; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		v.pressedChain = append(v.pressedChain, cur)
		v.setNodeInteractiveFlag(cur, binding.LookPressed, true)
	}
}

func (v *View) clearPointerPress() {
	if len(v.pressedChain) == 0 {
		return
	}
	for _, id := range v.pressedChain {
		v.setNodeInteractiveFlag(id, binding.LookPressed, false)
	}
	v.pressedChain = v.pressedChain[:0]
}

func (v *View) removeFromPressedChain(id NodeID) {
	if !containsNodeID(v.pressedChain, id) {
		return
	}
	v.setNodeInteractiveFlag(id, binding.LookPressed, false)
	filterOutNodeID(&v.pressedChain, id)
}

func (v *View) reclaimSettledStateLooks() {
	if len(v.activeStateLookNodes) == 0 || v.surf == nil {
		return
	}
	tbl := v.surf.Bindings()
	mot := v.surf.Motion()
	for i := 0; i < len(v.activeStateLookNodes); {
		id := v.activeStateLookNodes[i]
		csp, cse := v.nodeStatePaint(id)
		if csp == nil || cse == nil || !csp.hasTrans || cse.look == 0 {
			if cse != nil {
				cse.inActiveList = false
			}
			last := len(v.activeStateLookNodes) - 1
			v.activeStateLookNodes[i] = v.activeStateLookNodes[last]
			v.activeStateLookNodes = v.activeStateLookNodes[:last]
			continue
		}
		if effectiveLookFlags(csp.activeFlags) == 0 && (tbl == nil || tbl.LookIsAtRest(mot, cse.look)) {
			v.freeColdStateLookBindings(cse)
			cse.inActiveList = false
			last := len(v.activeStateLookNodes) - 1
			v.activeStateLookNodes[i] = v.activeStateLookNodes[last]
			v.activeStateLookNodes = v.activeStateLookNodes[:last]
			v.markNodeDirty(id, nodeDirtyCommit|nodeDirtyStatePaint)
			v.surf.MarkDirty(input.DirtyPaint)
			continue
		}
		i++
	}
}

func resolveInstantStateBg(baseRGBA uint32, baseHasBg bool, csp *coldStatePaint) (rgba uint32, hasBg, overridden bool) {
	if csp == nil {
		return baseRGBA, baseHasBg, false
	}
	eff := effectiveLookFlags(csp.activeFlags)
	if eff == 0 {
		return baseRGBA, baseHasBg, false
	}
	for _, ch := range statePrecedenceDesc {
		if eff&lookFlagForChannel(ch) != 0 && csp.masks[ch]&stateMaskBg != 0 {
			c := csp.bgRGBA[ch]
			return c, c != 0, true
		}
	}
	return baseRGBA, baseHasBg, false
}

func resolveInstantStateFg(csp *coldStatePaint) (rgba uint32, overridden bool) {
	if csp == nil {
		return 0, false
	}
	eff := effectiveLookFlags(csp.activeFlags)
	if eff == 0 {
		return 0, false
	}
	for _, ch := range statePrecedenceDesc {
		if eff&lookFlagForChannel(ch) != 0 && csp.masks[ch]&stateMaskFg != 0 {
			return csp.fgRGBA[ch], true
		}
	}
	return 0, false
}

func resolveInstantStateBorder(base borderSpec, hasBase bool, csp *coldStatePaint, cse *coldStateExtra) (borderSpec, bool, bool) {
	if csp == nil || cse == nil {
		return base, hasBase, false
	}
	eff := effectiveLookFlags(csp.activeFlags)
	if eff == 0 {
		return base, hasBase, false
	}
	for _, ch := range statePrecedenceDesc {
		if eff&lookFlagForChannel(ch) != 0 && csp.masks[ch]&stateMaskBorder != 0 {
			b := cse.borders[ch]
			return b, b.active(), true
		}
	}
	return base, hasBase, false
}

func resolveInstantStateOpacity(baseOp float32, csp *coldStatePaint) float32 {
	if csp == nil {
		return baseOp
	}
	eff := effectiveLookFlags(csp.activeFlags)
	if eff == 0 {
		return baseOp
	}
	for _, ch := range statePrecedenceDesc {
		if eff&lookFlagForChannel(ch) != 0 && csp.masks[ch]&stateMaskOpacity != 0 {
			return csp.opacity[ch]
		}
	}
	return baseOp
}

func (v *View) syncAnimatedStateColor(param *scene.ParamID, bind *binding.ColorBindingID, basePremul [4]float32, stateRGBA [4]uint32, masks [4]uint8, maskBit uint8, look binding.LookID) scene.ParamID {
	sc := v.surf.Scene()
	tbl := v.surf.Bindings()
	var stateCols [4][4]float32
	var stateMask uint8
	for _, ch := range statePrecedenceAsc {
		if masks[ch]&maskBit != 0 {
			stateMask |= 1 << ch
			stateCols[ch] = unpackRGBA8Premul(stateRGBA[ch])
		}
	}
	if stateMask == 0 || look == 0 || sc == nil || tbl == nil {
		if *bind != 0 && tbl != nil {
			tbl.FreeColorBinding(*bind)
			*bind = 0
		}
		if *param != 0 && sc != nil {
			sc.Params().Free(*param)
			*param = 0
		}
		return 0
	}
	if *param == 0 {
		p, ok := sc.Params().Alloc(scene.ParamEntry{Color: basePremul})
		if !ok {
			return 0
		}
		*param = p
	}
	spec := binding.ColorBindingSpec{
		Target:         *param,
		BaseColor:      basePremul,
		StateColors:    stateCols,
		StateColorMask: stateMask,
		Look:           look,
		Mix:            binding.MixOklab,
	}
	if *bind == 0 {
		*bind = tbl.AddColorBinding(spec)
	} else {
		tbl.SetColorBinding(*bind, spec)
	}
	return *param
}

func (v *View) resolveAnimatedBorderGeom(base borderSpec, hasBase bool, csp *coldStatePaint, cse *coldStateExtra) (geomB borderSpec, hasGeom bool) {
	if hasBase {
		return base, true
	}
	eff := effectiveLookFlags(csp.activeFlags)
	for _, ch := range statePrecedenceDesc {
		if eff&lookFlagForChannel(ch) != 0 && csp.masks[ch]&stateMaskBorder != 0 && cse.borders[ch].active() {
			return cse.borders[ch], true
		}
	}
	tbl := v.surf.Bindings()
	if tbl != nil && cse.look != 0 {
		var bestW float32
		var best borderSpec
		var found bool
		for _, ch := range statePrecedenceDesc {
			if csp.masks[ch]&stateMaskBorder != 0 && cse.borders[ch].active() {
				w := tbl.LookWeight(cse.look, ch)
				if !found || w > bestW {
					best = cse.borders[ch]
					bestW = w
					found = true
				}
			}
		}
		if found {
			return best, true
		}
	}
	return borderSpec{}, false
}

func (v *View) syncAnimatedStateBorder(csp *coldStatePaint, cse *coldStateExtra, base borderSpec, hasBase bool) scene.ParamID {
	var stateRGBA [4]uint32
	for _, ch := range statePrecedenceAsc {
		if csp.masks[ch]&stateMaskBorder != 0 {
			stateRGBA[ch] = cse.borders[ch].Color.PackRGBA8()
		}
	}
	var basePremul [4]float32
	if hasBase {
		basePremul = base.Color.Premul()
	}
	return v.syncAnimatedStateColor(&cse.borderParam, &cse.borderBind, basePremul, stateRGBA, csp.masks, stateMaskBorder, cse.look)
}
