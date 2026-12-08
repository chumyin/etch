package ui

import (
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"math/rand/v2"
	"testing"
	"time"
)

type taffyBenchBox struct {
	row      bool
	grow     float32
	shrink   float32
	w, h     Size
	pad      float32
	children []*taffyBenchBox
}

type taffyBenchTree struct {
	rng   *rand.Rand
	style func(r *rand.Rand) *taffyBenchBox
	count int
}

func newTaffyBenchTree(style func(r *rand.Rand) *taffyBenchBox) *taffyBenchTree {
	return &taffyBenchTree{rng: rand.New(rand.NewPCG(12345, 0)), style: style}
}

func (t *taffyBenchTree) box(children []*taffyBenchBox) *taffyBenchBox {
	b := t.style(t.rng)
	b.children = children
	t.count++
	return b
}

func taffyRandomLength(r *rand.Rand) Size {
	switch v := r.Float32(); {
	case v < 0.2:
		return Auto
	case v < 0.8:
		return Px(r.Float32() * 500)
	default:
		return Pct(r.Float32())
	}
}

func taffyRandomBox(r *rand.Rand) *taffyBenchBox {
	return &taffyBenchBox{row: true, shrink: 1, w: taffyRandomLength(r), h: taffyRandomLength(r)}
}

func taffyFixedBox(b taffyBenchBox) func(*rand.Rand) *taffyBenchBox {
	return func(*rand.Rand) *taffyBenchBox { c := b; return &c }
}

func (t *taffyBenchTree) deep(n, branching int) []*taffyBenchBox {
	var out []*taffyBenchBox
	if n <= branching {
		for range n {
			out = append(out, t.box(nil))
		}
		return out
	}
	for range branching {
		out = append(out, t.box(t.deep((n-branching)/branching, branching)))
	}
	return out
}

func (t *taffyBenchTree) flat(n int) []*taffyBenchBox {
	var out []*taffyBenchBox
	for t.count < n {
		leaves := make([]*taffyBenchBox, 1+t.rng.IntN(4))
		for i := range leaves {
			leaves[i] = t.box(nil)
		}
		out = append(out, t.box(leaves))
	}
	return out
}

func (t *taffyBenchTree) superDeep(depth, perLevel int) []*taffyBenchBox {
	var level []*taffyBenchBox
	for range depth {
		next := []*taffyBenchBox{t.box(level)}
		for range perLevel - 1 {
			next = append(next, t.box(nil))
		}
		level = next
	}
	return level
}

type taffyLayoutBenchCase struct {
	name  string
	build func() []*taffyBenchBox
}

var taffyLayoutBenches = []taffyLayoutBenchCase{
	{"HugeNested/10000", func() []*taffyBenchBox {
		return newTaffyBenchTree(taffyFixedBox(taffyBenchBox{w: Px(10), h: Px(10), shrink: 1, row: true})).deep(10000, 10)
	}},
	{"Wide/1000", func() []*taffyBenchBox { return newTaffyBenchTree(taffyRandomBox).flat(1000) }},
	{"Wide/10000", func() []*taffyBenchBox { return newTaffyBenchTree(taffyRandomBox).flat(10000) }},
	{"Wide/100000", func() []*taffyBenchBox { return newTaffyBenchTree(taffyRandomBox).flat(100000) }},
	{"DeepRandom/4000", func() []*taffyBenchBox { return newTaffyBenchTree(taffyRandomBox).deep(4000, 2) }},
	{"DeepRandom/10000", func() []*taffyBenchBox { return newTaffyBenchTree(taffyRandomBox).deep(10000, 2) }},
	{"DeepAuto/4000", func() []*taffyBenchBox {
		return newTaffyBenchTree(taffyFixedBox(taffyBenchBox{row: true, w: Fill, shrink: 1, pad: 10})).deep(4000, 2)
	}},
	{"DeepAuto/10000", func() []*taffyBenchBox {
		return newTaffyBenchTree(taffyFixedBox(taffyBenchBox{row: true, w: Fill, shrink: 1, pad: 10})).deep(10000, 2)
	}},
	{"DeepAutoPure/4000", func() []*taffyBenchBox {
		return newTaffyBenchTree(taffyFixedBox(taffyBenchBox{row: true, shrink: 1, pad: 10})).deep(4000, 2)
	}},
	{"SuperDeep/100", func() []*taffyBenchBox {
		return newTaffyBenchTree(taffyFixedBox(taffyBenchBox{row: true, w: Fill, shrink: 1, pad: 10})).superDeep(100, 3)
	}},
	{"SuperDeepPureAuto/100", func() []*taffyBenchBox {
		return newTaffyBenchTree(taffyFixedBox(taffyBenchBox{row: true, shrink: 1, pad: 10})).superDeep(100, 3)
	}},
}

func emitTaffyBenchNodes(c *Ctx, boxes []*taffyBenchBox) {
	for _, b := range boxes {
		var h Handle
		if b.row {
			h = Row(c)
		} else {
			h = Col(c)
		}
		w := b.w
		if b.grow > 0 && w.Kind == SizeAuto {
			w = Flex(b.grow)
		}
		h = h.Size(w, b.h)
		if b.shrink != 0 {
			h = h.Shrink(b.shrink)
		}
		if b.pad > 0 {
			h = h.PadAll(b.pad)
		}
		if len(b.children) > 0 {
			h.Body(func() {
				emitTaffyBenchNodes(c, b.children)
			})
		}
	}
}

func newTaffyBenchView(boxes []*taffyBenchBox, w, h float64) (*engine.Runtime, *View) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	v := NewView(rt, func(c *Ctx) {
		Row(c).Size(Px(float32(w)), Px(float32(h))).Align(AlignStart, AlignStretch).Body(func() {
			emitTaffyBenchNodes(c, boxes)
		})
	}, ViewOptions{})
	v.Surface().AttachTarget(engine.SurfaceTarget{
		InitialWidth:  w,
		InitialHeight: h,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, Active: true, Focused: true},
	})
	v.Surface().MarkDirty(input.DirtyTree)
	v.Surface().StepFrame(input.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	return rt, v
}

func forgetEtchLayout(v *View) {
	v.fullLayoutNeeded = true
	for i := 1; i < v.nodes.len(); i++ {
		if v.nodes.at(int(i)).isAlive() {
			v.nodes.at(int(i)).dirty |= nodeDirtyLayout | nodeDirtySubtreeLayout
			v.nodes.at(int(i)).rect = [4]float32{}
		}
	}
	for i := 1; i < v.coldLayouts.len(); i++ {
		cl := v.coldLayouts.at(int(i))
		cl.memoFlags = 0
		cl.memoAvailW, cl.memoAvailH = 0, 0
		cl.baseline = 0
		cl.cacheGen = 0
		if cl.measIdx != 0 {
			mc := v.coldMeasureCaches.at(int(cl.measIdx))
			mc.intrGen = 0
			mc.cacheLen = 0
			mc.cacheNext = 0
		}
	}
}

// BenchmarkTaffyLayoutCold measures pure solver speed on cold Taffy flexbox trees
// (memo + dirty state reset before every layoutAll iteration).
func BenchmarkTaffyLayoutCold(b *testing.B) {
	for _, tc := range taffyLayoutBenches {
		b.Run(tc.name, func(b *testing.B) {
			rt, v := newTaffyBenchView(tc.build(), 1000, 800)
			defer rt.Close()
			defer v.Detach()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				b.StopTimer()
				forgetEtchLayout(v)
				b.StartTimer()
				v.layoutAll()
			}
		})
	}
}

// BenchmarkTaffyLayoutFirstFrame measures frame-1 cold layoutAll() on a freshly
// built arena (before any measure cache or coldLayouts growth has occurred).
func BenchmarkTaffyLayoutFirstFrame(b *testing.B) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	for _, tc := range taffyLayoutBenches {
		boxes := tc.build()
		b.Run(tc.name, func(b *testing.B) {
			var prev *View
			defer func() {
				if prev != nil {
					prev.Detach()
				}
			}()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				b.StopTimer()
				if prev != nil {
					prev.Detach()
					prev = nil
				}
				v := NewView(rt, func(c *Ctx) {
					Row(c).Size(Px(1000), Px(800)).Align(AlignStart, AlignStretch).Body(func() {
						emitTaffyBenchNodes(c, boxes)
					})
				}, ViewOptions{})
				v.Surface().AttachTarget(engine.SurfaceTarget{
					InitialWidth:  1000,
					InitialHeight: 800,
					InitialScale:  1,
					InitialEnv:    input.Env{Scale: 1, Active: true, Focused: true},
				})
				v.onBuild(v.surf, input.DirtyTree)
				prev = v
				b.StartTimer()
				v.layoutAll()
			}
		})
	}
}
