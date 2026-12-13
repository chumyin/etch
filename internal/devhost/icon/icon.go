package icon

import (
	"hash/fnv"
	"math"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/gfx/svgbridge"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

type strokeExpandKey struct {
	pathHash uint64
	swBits   uint32
}

type strokeExpandVal struct {
	cmds []svg.PathCmd
}

var (
	strokeExpandMu    sync.RWMutex
	strokeExpandCache = make(map[strokeExpandKey]strokeExpandVal, 128)
)

const maxStrokeExpandCacheEntries = 2048

func hashPathCmds(cmds []svg.PathCmd) uint64 {
	h := fnv.New64a()
	var buf [25]byte
	for _, c := range cmds {
		buf[0] = byte(c.Op)
		vals := [6]float32{c.X0, c.Y0, c.X1, c.Y1, c.X2, c.Y2}
		off := 1
		for _, v := range vals {
			u := math.Float32bits(v)
			buf[off+0] = byte(u)
			buf[off+1] = byte(u >> 8)
			buf[off+2] = byte(u >> 16)
			buf[off+3] = byte(u >> 24)
			off += 4
		}
		_, _ = h.Write(buf[:])
	}
	if sum := h.Sum64(); sum != 0 {
		return sum
	}
	return 1
}

func expandStrokeCached(pathHash uint64, cmds []svg.PathCmd, sw float32) []svg.PathCmd {
	if len(cmds) == 0 {
		return nil
	}
	if pathHash == 0 {
		pathHash = hashPathCmds(cmds)
	}
	key := strokeExpandKey{pathHash: pathHash, swBits: math.Float32bits(sw)}
	strokeExpandMu.RLock()
	v, ok := strokeExpandCache[key]
	strokeExpandMu.RUnlock()
	if ok {
		return v.cmds
	}
	exp := svg.ExpandStroke(cmds, svg.StrokeStyle{
		Width:      sw,
		MiterLimit: 4,
		Cap:        svg.CapRound,
		Join:       svg.JoinRound,
	})
	strokeExpandMu.Lock()
	if cur, exists := strokeExpandCache[key]; exists {
		strokeExpandMu.Unlock()
		return cur.cmds
	}
	if len(strokeExpandCache) >= maxStrokeExpandCacheEntries {
		clear(strokeExpandCache)
	}
	strokeExpandCache[key] = strokeExpandVal{cmds: exp}
	strokeExpandMu.Unlock()
	return exp
}

func internCurveKey(pathHash uint64, isStroke bool, fillRule svg.FillRule, sw float32) uint64 {
	k := pathHash ^ 0x9e3779b97f4a7c15
	if isStroke {
		k ^= uint64(math.Float32bits(sw))<<32 | 0xA55AA55A
	} else {
		k ^= uint64(fillRule)<<16 | 0x5AA55AA5
	}
	if k == 0 {
		return 1
	}
	return k
}

// Path describes one vector subpath sequence and its fill/stroke styling.
type Path struct {
	Cmds        []svg.PathCmd
	Fill        bool
	Stroke      bool
	FillRule    svg.FillRule
	StrokeWidth float32

	pathHash uint64
}

// Def defines a reusable multi-path vector icon in viewBox coordinates.
type Def struct {
	Name          string
	ViewBoxW      float32
	ViewBoxH      float32
	DefaultStroke float32
	Paths         []Path
}

// StrokeDef constructs a stroked icon Def over a square viewBox from SVG path strings.
func StrokeDef(name string, viewBox, strokeW float32, d ...string) Def {
	paths := make([]Path, len(d))
	for i, s := range d {
		paths[i] = Path{
			Cmds:   MustParsePath(s),
			Stroke: true,
		}
	}
	return CompileDef(Def{
		Name:          name,
		ViewBoxW:      viewBox,
		ViewBoxH:      viewBox,
		DefaultStroke: strokeW,
		Paths:         paths,
	})
}

// FillDef constructs a non-zero filled icon Def over a square viewBox from SVG path strings.
func FillDef(name string, viewBox float32, d ...string) Def {
	paths := make([]Path, len(d))
	for i, s := range d {
		paths[i] = Path{
			Cmds:     MustParsePath(s),
			Fill:     true,
			FillRule: svg.FillNonZero,
		}
	}
	return CompileDef(Def{
		Name:     name,
		ViewBoxW: viewBox,
		ViewBoxH: viewBox,
		Paths:    paths,
	})
}

// CompileDef returns a copy of def with pre-hashed path keys and pre-expanded
// default strokes for O(1) GPU curve interning on every frame.
func CompileDef(def Def) Def {
	if len(def.Paths) == 0 {
		return def
	}
	cp := make([]Path, len(def.Paths))
	copy(cp, def.Paths)
	defStroke := def.DefaultStroke
	if defStroke <= 0 {
		defStroke = 1.75
	}
	for i := range cp {
		pt := &cp[i]
		if len(pt.Cmds) == 0 {
			continue
		}
		if pt.pathHash == 0 {
			pt.pathHash = hashPathCmds(pt.Cmds)
		}
		if pt.Stroke || !pt.Fill {
			sw := pt.StrokeWidth
			if sw <= 0 {
				sw = defStroke
			}
			_ = expandStrokeCached(pt.pathHash, pt.Cmds, sw)
		}
	}
	def.Paths = cp
	return def
}

// IconOpts configures rendering and accessibility metadata for Icon.
type IconOpts struct {
	Size        float32
	Color       ui.Color
	StrokeWidth float32
	Label       string
	TestID      string
}

// Icon renders a GPU-native vector icon scaled uniformly to fit its bounds.
// Size defaults to 16, Color defaults to opaque white when alpha <= 0, and
// StrokeWidth defaults to def.DefaultStroke (or 1.75).
func Icon(c *ui.Ctx, def Def, opts ...IconOpts) ui.Handle {
	var o IconOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	vbW := def.ViewBoxW
	if vbW <= 0 {
		vbW = 24
	}
	vbH := def.ViewBoxH
	if vbH <= 0 {
		vbH = 24
	}
	strokeW := o.StrokeWidth
	if strokeW <= 0 {
		strokeW = def.DefaultStroke
	}
	if strokeW <= 0 {
		strokeW = 1.75
	}
	color := o.Color
	if color.Premul()[3] <= 0 {
		color = ui.RGBA(1, 1, 1, 1)
	}
	col := color.Premul()

	h := ui.Box(c).Size(ui.Px(sz), ui.Px(sz))
	if o.Label != "" || o.TestID != "" {
		h = h.Access(ui.Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}

	return h.Draw(func(cv *ui.Canvas, bounds geom.RectF) {
		enc := uibridge.CanvasEncoder(cv)
		bw := float32(bounds.W)
		bh := float32(bounds.H)
		if enc == nil || bw <= 0 || bh <= 0 || len(def.Paths) == 0 {
			return
		}
		s := min(bw/vbW, bh/vbH)
		if s <= 0 {
			return
		}
		ox := (bw - vbW*s) * 0.5
		oy := (bh - vbH*s) * 0.5
		local := scene.Transform2D{s, 0, 0, s, float32(bounds.X) + ox, float32(bounds.Y) + oy}
		enc.PushLocalTransform2D(local, false)
		defer enc.PopTransform()

		for i := range def.Paths {
			pt := &def.Paths[i]
			if len(pt.Cmds) == 0 {
				continue
			}
			ph := pt.pathHash
			if ph == 0 {
				ph = hashPathCmds(pt.Cmds)
			}
			if pt.Fill {
				fillKey := internCurveKey(ph, false, pt.FillRule, 0)
				if shapeID, bbox, shared, ok := enc.InternCurve(fillKey, true, func(b *scene.CurveBuilder) {
					svgbridge.FeedCurveBuilder(pt.Cmds, b)
				}); ok {
					var flags scene.ItemFlags
					if pt.FillRule == svg.FillEvenOdd {
						flags |= scene.FlagCurveEvenOdd
					}
					enc.EmitCurve(shapeID, bbox, shared, flags, col)
				}
			}
			if pt.Stroke || !pt.Fill {
				sw := pt.StrokeWidth
				if sw <= 0 {
					sw = strokeW
				}
				strokeKey := internCurveKey(ph, true, svg.FillNonZero, sw)
				if shapeID, bbox, shared, ok := enc.InternCurve(strokeKey, true, func(b *scene.CurveBuilder) {
					exp := expandStrokeCached(ph, pt.Cmds, sw)
					svgbridge.FeedCurveBuilder(exp, b)
				}); ok {
					enc.EmitCurve(shapeID, bbox, shared, 0, col)
				}
			}
		}
	})
}

// ImageOpts configures sizing, rounded corners, UV crop, tint, and accessibility
// metadata for Image.
type ImageOpts struct {
	Size   float32
	W      float32
	H      float32
	Tint   ui.Color
	Radius float32
	UV     geom.RectF
	Label  string
	TestID string
}

// Image renders a retained GPU image into a box node using rt.Encoder.
func Image(c *ui.Ctx, img gpu.ImageHandle, opts ...ImageOpts) ui.Handle {
	var o ImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	w, h := o.W, o.H
	if w <= 0 {
		w = sz
	}
	if h <= 0 {
		h = sz
	}

	uv := o.UV
	if uv.W <= 0 || uv.H <= 0 {
		uv = geom.RectF{X: 0, Y: 0, W: 1, H: 1}
	}

	tintColor := o.Tint
	if tintColor.Premul()[3] <= 0 {
		tintColor = ui.RGBA(1, 1, 1, 1)
	}

	handle := ui.Box(c).Size(ui.Px(w), ui.Px(h))
	if o.Label != "" || o.TestID != "" {
		handle = handle.Access(ui.Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}

	return handle.Draw(func(cv *ui.Canvas, bounds geom.RectF) {
		if !img.Valid() || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		cv.DrawImage(bounds, img, uv, tintColor, o.Radius)
	})
}

// SVG renders a compiled *svg.Doc inside UI layout using native GPU curves.
func SVG(c *ui.Ctx, doc *svg.Doc, opts ...ui.SVGOpts) ui.Handle {
	return ui.SVG(c, doc, opts...)
}

// IconFromSVG renders a compiled *svg.Doc as a monochrome square icon tinted with Color.
func IconFromSVG(c *ui.Ctx, doc *svg.Doc, opts ...IconOpts) ui.Handle {
	var o IconOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	col := o.Color
	if col.Premul()[3] <= 0 {
		col = ui.RGBA(1, 1, 1, 1)
	}
	return ui.SVG(c, doc, ui.SVGOpts{
		Width:        sz,
		Height:       sz,
		CurrentColor: col,
		Tint:         col,
		Fit:          svg.FitContain,
		Alt:          o.Label,
		TestID:       o.TestID,
	})
}
