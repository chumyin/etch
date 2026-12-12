package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

type devNodeOverride struct {
	patch      ctl.NodeOverridePatch
	origSaved  bool
	origW      Size
	origH      Size
	origPad    Edge
	origGapRow float32
	origGapCol float32
	origHasBg  bool
	origBg     [4]float32
	origHasOp  bool
	origOp     float32
	origRadii  [4]float32
	origHidden bool
}

func (v *View) applyOverrideToNode(id NodeID, ov *devNodeOverride) {
	if !v.nodeAlive(id) || ov == nil {
		return
	}
	st, vis, hdr := v.sty(id), v.vis(id), v.hdr(id)
	if !ov.origSaved {
		ov.origW, ov.origH = st.W, st.H
		ov.origPad = st.Pad
		ov.origGapRow, ov.origGapCol = st.GapRow, st.GapCol
		ov.origHasBg, ov.origBg = vis.HasBg, vis.BgRGBA
		ov.origHasOp, ov.origOp = vis.HasOpacity, vis.Opacity
		ov.origRadii = vis.Radii
		ov.origHidden = hdr.Flags&nodeFlagHidden != 0
		ov.origSaved = true
	}
	p := ov.patch
	if p.W != nil {
		st.W = Px(max(*p.W, 0))
	} else {
		st.W = ov.origW
	}
	if p.H != nil {
		st.H = Px(max(*p.H, 0))
	} else {
		st.H = ov.origH
	}
	if p.Pad != nil {
		st.Pad = Edge{Top: (*p.Pad)[0], Right: (*p.Pad)[1], Bottom: (*p.Pad)[2], Left: (*p.Pad)[3]}
	} else {
		st.Pad = ov.origPad
	}
	if p.Gap != nil {
		st.GapRow = *p.Gap
		st.GapCol = *p.Gap
	} else {
		st.GapRow = ov.origGapRow
		st.GapCol = ov.origGapCol
	}
	if p.Bg != nil {
		if col, ok := ParseHexColor(*p.Bg); ok {
			vis.BgRGBA = col.Premul()
			vis.HasBg = true
		}
	} else {
		vis.HasBg = ov.origHasBg
		vis.BgRGBA = ov.origBg
	}
	if p.Opacity != nil {
		vis.Opacity = clamp01(*p.Opacity)
		vis.HasOpacity = true
	} else {
		vis.HasOpacity = ov.origHasOp
		vis.Opacity = ov.origOp
	}
	if p.Radius != nil {
		r := max(*p.Radius, 0)
		vis.Radii = [4]float32{r, r, r, r}
	} else {
		vis.Radii = ov.origRadii
	}
	if p.Hidden != nil {
		if *p.Hidden {
			hdr.Flags |= nodeFlagHidden
		} else {
			hdr.Flags &^= nodeFlagHidden
		}
	} else if ov.origHidden {
		hdr.Flags |= nodeFlagHidden
	} else {
		hdr.Flags &^= nodeFlagHidden
	}
}

func (v *View) applyDevOverridesBeforeLayout() {
	if v == nil || v.dev == nil || !v.dev.hasOverrides.Load() {
		return
	}
	for id, ov := range v.dev.overrides {
		if v.nodeAlive(id) {
			v.applyOverrideToNode(id, ov)
		} else {
			delete(v.dev.overrides, id)
		}
	}
	v.dev.hasOverrides.Store(len(v.dev.overrides) > 0)
}

// SetNodeOverride applies a non-destructive transient layout/visual override onto nodeID.
func (dv DevView) setNodeOverride(id NodeID, patch ctl.NodeOverridePatch) error {
	v := dv.v
	if v == nil || !v.nodeAlive(id) {
		return fmt.Errorf("node #%d not found", id)
	}
	if patch.Bg != nil {
		if _, ok := ParseHexColor(*patch.Bg); !ok {
			return fmt.Errorf("invalid hex color %q", *patch.Bg)
		}
	}
	if v.dev == nil {
		v.attachDev()
	}
	if v.dev.overrides == nil {
		v.dev.overrides = make(map[NodeID]*devNodeOverride, 8)
	}
	patch.NodeID = uint64(id)
	ov := v.dev.overrides[id]
	if ov == nil {
		ov = &devNodeOverride{patch: patch}
		v.dev.overrides[id] = ov
	} else {
		if patch.Bg != nil {
			ov.patch.Bg = patch.Bg
		}
		if patch.Opacity != nil {
			ov.patch.Opacity = patch.Opacity
		}
		if patch.Pad != nil {
			ov.patch.Pad = patch.Pad
		}
		if patch.Gap != nil {
			ov.patch.Gap = patch.Gap
		}
		if patch.W != nil {
			ov.patch.W = patch.W
		}
		if patch.H != nil {
			ov.patch.H = patch.H
		}
		if patch.Radius != nil {
			ov.patch.Radius = patch.Radius
		}
		if patch.Hidden != nil {
			ov.patch.Hidden = patch.Hidden
		}
	}
	v.dev.hasOverrides.Store(true)
	v.applyOverrideToNode(id, ov)
	v.markNodeDirty(id, nodeDirtyLayout|nodeDirtySubtreeEmit)
	v.RebuildFrame()
	return nil
}

// ClearNodeOverride reverts any transient override on nodeID.
func (dv DevView) ClearNodeOverride(id NodeID) {
	v := dv.v
	if v == nil || v.dev == nil || v.dev.overrides == nil {
		return
	}
	ov := v.dev.overrides[id]
	if ov == nil {
		return
	}
	ov.patch = ctl.NodeOverridePatch{NodeID: uint64(id)}
	v.applyOverrideToNode(id, ov)
	delete(v.dev.overrides, id)
	v.dev.hasOverrides.Store(len(v.dev.overrides) > 0)
	if v.nodeAlive(id) {
		v.markNodeDirty(id, nodeDirtyLayout|nodeDirtySubtreeEmit)
	}
	v.RebuildFrame()
}

// ClearAllOverrides reverts all transient node overrides on View.
func (dv DevView) ClearAllOverrides() {
	v := dv.v
	if v == nil || v.dev == nil || len(v.dev.overrides) == 0 {
		return
	}
	for id, ov := range v.dev.overrides {
		ov.patch = ctl.NodeOverridePatch{NodeID: uint64(id)}
		v.applyOverrideToNode(id, ov)
		if v.nodeAlive(id) {
			v.markNodeDirty(id, nodeDirtyLayout|nodeDirtySubtreeEmit)
		}
	}
	clear(v.dev.overrides)
	v.dev.hasOverrides.Store(false)
	v.RebuildFrame()
}

func (dv DevView) overridesResult(filterID uint64) ctl.NodeOverrideResult {
	res := ctl.NodeOverrideResult{Active: []ctl.NodeOverridePatch{}}
	if dv.v != nil && dv.v.dev != nil {
		for _, ov := range dv.v.dev.overrides {
			if filterID == 0 || ov.patch.NodeID == filterID {
				res.Active = append(res.Active, ov.patch)
			}
		}
	}
	return res
}

func (v *View) handleCtlNode(args []string, rawArgs string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: node <get <id>|focus <id>|override [get [id]|set <json>|clear [id]]|reset <id>|clear>")
	}
	parseNodeID := func(raw string) (uint64, error) {
		id, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("invalid node id %q: %w", raw, err)
		}
		return id, nil
	}
	sub := strings.ToLower(args[0])
	switch sub {
	case "get", "inspect":
		if len(args) < 2 {
			return nil, errors.New("usage: node get <id>")
		}
		id, err := parseNodeID(args[1])
		if err != nil {
			return nil, err
		}
		return v.runOnViewThread(func() (any, error) {
			nid := NodeID(id)
			if !v.nodeAlive(nid) {
				return nil, fmt.Errorf("node #%d not found", id)
			}
			return v.buildDevNodeInfo(nid), nil
		})
	case "focus":
		if len(args) < 2 {
			return nil, errors.New("usage: node focus <id>")
		}
		id, err := parseNodeID(args[1])
		if err != nil {
			return nil, err
		}
		return v.runOnViewThread(func() (any, error) {
			nid := NodeID(id)
			if nid == 0 {
				v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
				v.RebuildFrame()
				return v.Dev().focusState(), nil
			}
			if !v.nodeAlive(nid) {
				return nil, fmt.Errorf("node #%d not found", id)
			}
			if !v.isNodeFocusable(nid) {
				return nil, fmt.Errorf("node #%d is not focusable", id)
			}
			v.setFocusedNode(nid, FocusOpts{}, true)
			v.RebuildFrame()
			return v.Dev().focusState(), nil
		})
	case "clear":
		return v.runOnViewThread(func() (any, error) {
			v.Dev().ClearAllOverrides()
			return v.Dev().overridesResult(0), nil
		})
	case "reset":
		if len(args) < 2 {
			return nil, errors.New("usage: node reset <id>")
		}
		id, err := parseNodeID(args[1])
		if err != nil {
			return nil, err
		}
		return v.runOnViewThread(func() (any, error) {
			v.Dev().ClearNodeOverride(NodeID(id))
			return v.Dev().overridesResult(0), nil
		})
	case "override":
		rest := stripFirstToken(rawArgs)
		if rest == "" {
			return v.runOnViewThread(func() (any, error) {
				return v.Dev().overridesResult(0), nil
			})
		}
		var payload string
		if strings.HasPrefix(rest, "{") {
			payload = rest
		} else {
			op := strings.ToLower(args[1])
			switch op {
			case "get":
				if len(args) > 3 {
					return nil, errors.New("usage: node override get [id]")
				}
				var filterID uint64
				if len(args) == 3 {
					var err error
					if filterID, err = parseNodeID(args[2]); err != nil {
						return nil, err
					}
				}
				return v.runOnViewThread(func() (any, error) {
					return v.Dev().overridesResult(filterID), nil
				})
			case "clear":
				if len(args) > 3 {
					return nil, errors.New("usage: node override clear [id]")
				}
				if len(args) == 3 {
					id, err := parseNodeID(args[2])
					if err != nil {
						return nil, err
					}
					return v.runOnViewThread(func() (any, error) {
						v.Dev().ClearNodeOverride(NodeID(id))
						return v.Dev().overridesResult(0), nil
					})
				}
				return v.runOnViewThread(func() (any, error) {
					v.Dev().ClearAllOverrides()
					return v.Dev().overridesResult(0), nil
				})
			case "set":
				payload = stripFirstToken(rest)
				if payload == "" {
					return nil, errors.New("usage: node override set <json>")
				}
			default:
				return nil, fmt.Errorf("unknown node override op %q (usage: node override [get [id]|set <json>|clear [id]])", args[1])
			}
		}
		var patch ctl.NodeOverridePatch
		if err := json.Unmarshal([]byte(payload), &patch); err != nil {
			return nil, fmt.Errorf("invalid override json: %w", err)
		}
		if patch.NodeID == 0 {
			return nil, errors.New("override requires node_id")
		}
		return v.runOnViewThread(func() (any, error) {
			if err := v.Dev().setNodeOverride(NodeID(patch.NodeID), patch); err != nil {
				return nil, err
			}
			return v.Dev().overridesResult(0), nil
		})
	default:
		return nil, fmt.Errorf("unknown node subcommand %q", sub)
	}
}

func stripFirstToken(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, " \t"); idx >= 0 {
		return strings.TrimSpace(s[idx+1:])
	}
	return ""
}
