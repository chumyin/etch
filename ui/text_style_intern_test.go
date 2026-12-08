package ui

import (
	"bytes"
	"fmt"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/text"
)

func TestTextStyleInterningDeduplicationAndInvalidation(t *testing.T) {
	t.Parallel()

	useAlt := NewState(false)
	tv, err := NewTestView(func(c *Ctx) {
		alt := useAlt.Get(c)
		stMain := text.Style{Family: "system-ui", Size: 14, Weight: 500}
		stBadge := text.Style{Family: "system-ui", Size: 11, Weight: 600}
		stMuted := text.Style{Family: "system-ui", Size: 13, LineHeight: 1.4}
		Col(c).Size(Px(400), Hug).Body(func() {
			for i := range 333 {
				Text(c, fmt.Sprintf("a-%d", i), stMain).NoWrap()
				Text(c, fmt.Sprintf("b-%d", i), stBadge).MaxLines(1)
				if alt && i == 0 {
					Text(c, fmt.Sprintf("c-%d", i), stBadge).NoWrap()
				} else {
					Text(c, fmt.Sprintf("c-%d", i), stMuted)
				}
			}
			Text(c, "zero", text.Style{})
		})
	}, TestViewOptions{Width: 420, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)


	// Sentinel 0 + intermediate/final style+opts pairs = 6 entries across 1,000 text nodes.
	if got := len(tv.View.textStyles); got != 6 {
		t.Fatalf("interned textStyles count = %d, want 6", got)
	}

	// Mutating one text's style+opts adds only the newly used combination cleanly.
	useAlt.Set(true)
	tv.StepFrame(8 * time.Millisecond)
	if got := len(tv.View.textStyles); got != 7 {
		t.Fatalf("interned textStyles count after mutation = %d, want 7", got)
	}
}


func TestTextPreLayoutScrollAndMultiScriptCacheParity(t *testing.T) {
	t.Parallel()
	samples := []string{
		"订单管理 · 实时数据",
		"مرحبا بالعالم",
		"Revenue Summary",
		"Active Subscriptions",
		"平均响应延迟",
		"المبيعات اليومية",
		"Checkout Conversion",
		"客户留存率分析",
		"إجمالي الطلبات",
		"Monthly Recurring",
		"异常告警监控",
		"تقرير الأداء",
		"System Throughput",
		"核心指标概览",
		"المستخدمون النشطون",
		"Latency P99 Budget",
		"新增企业客户",
		"نسبة التحويل",
	}

	tv, err := NewTestView(func(c *Ctx) {
		st := text.Style{Family: "system-ui", Size: 13}
		Col(c).Size(Px(480), Px(320)).Clip(ClipRect).Scroll(ScrollOpts{Axes: ScrollVertical}).Gap(6).Body(func() {
			for i := 0; i < len(samples); i += 3 {
				Key(c, i, func() {
					Row(c).W(Fill).H(Px(40)).Gap(8).Body(func() {
						Text(c, samples[i], st).NoWrap()
						Text(c, samples[i+1], st).NoWrap()
						Text(c, samples[i+2], st).NoWrap()
					})
				})
			}
		})
	}, TestViewOptions{Width: 480, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if got := tv.View.rt.Text.LayoutsMade(); got != uint64(len(samples)) {
		t.Fatalf("LayoutsMade = %d, want %d (no duplicate layout/commit shaping)", got, len(samples))
	}
}

func TestTextPreLayoutFlexRowWrappedCacheParity(t *testing.T) {
	t.Parallel()
	const count = 20
	bodies := make([]string, count)
	for i := range count {
		if i%2 == 0 {
			bodies[i] = fmt.Sprintf("Message %d: We reviewed the latency regression report and verified multi-line wrapping inside the flex column without extra shaping.", i)
		} else {
			bodies[i] = fmt.Sprintf("消息 %d：我们排查了消息列表冷切换时的多行自动换行缓存命中情况，确保固定头像与间距后的弹性列宽度一致。", i)
		}
	}

	tv, err := NewTestView(func(c *Ctx) {
		st := text.Style{Family: "system-ui", Size: 13}
		Col(c).W(Px(600)).H(Hug).PadAll(12).Gap(8).Body(func() {
			for i := range count {
				Key(c, i, func() {
					Row(c).
						Size(Fill, Hug).
						PadXY(12, 10).
						Gap(12).
						Body(func() {
							Box(c).Size(Px(36), Px(36))
							Col(c).Size(Flex(1), Hug).MinW(Px(0)).Body(func() {
								Text(c, bodies[i], st)
							})
						})
				})
			}
		})
	}, TestViewOptions{Width: 620, Height: 800, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if got := tv.View.rt.Text.LayoutsMade(); got != count {
		t.Fatalf("LayoutsMade = %d, want %d (flex sibling wrapped text shaped twice)", got, count)
	}
}

func TestTextPreLayoutGridWrappedCacheParity(t *testing.T) {
	t.Parallel()
	const count = 16
	bodies := make([]string, count)
	for i := range count {
		if i%2 == 0 {
			bodies[i] = fmt.Sprintf("Cell %d: PreLayoutBatch computes exact Grid TrackFr column widths before nested text layout.", i)
		} else {
			bodies[i] = fmt.Sprintf("网格 %d：在多列自适应网格布局前精确计算列宽，使中西文混排仅塑形一次。", i)
		}
	}

	tv, err := NewTestView(func(c *Ctx) {
		st := text.Style{Family: "system-ui", Size: 13}
		Col(c).Size(Px(640), Px(480)).Clip(ClipRect).Scroll(ScrollOpts{Axes: ScrollVertical}).PadAll(12).Body(func() {
			Grid(c).
				W(Fill).H(Hug).
				Gap(12).
				GridCols(TrackFr(1), TrackFr(1), TrackFr(1), TrackFr(1)).
				Body(func() {
					for i := range count {
						Key(c, i, func() {
							Box(c).Size(Fill, Hug).PadAll(6).Body(func() {
								Text(c, bodies[i], st)
							})
						})
					}
				})
		})
	}, TestViewOptions{Width: 660, Height: 500, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if got := tv.View.rt.Text.LayoutsMade(); got != count {
		t.Fatalf("LayoutsMade = %d, want %d (Grid wrapped text shaped more than once)", got, count)
	}
}

func TestBuildForSharedBuilderReactiveAndReorder(t *testing.T) {
	t.Parallel()
	type rowItem struct {
		id    int
		label string
	}
	list := NewState([]rowItem{{1, "alpha"}, {2, "beta"}, {3, "gamma"}})
	item2Count := NewState(10)
	rootBuilds := 0
	itemBuilds := map[int]int{}

	tv, err := NewTestView(func(c *Ctx) {
		rootBuilds++
		items := list.Get(c)
		Col(c).Size(Px(240), Px(200)).Body(func() {
			For(c, items, func(it rowItem) int { return it.id }, func(c *Ctx, it rowItem) {
				itemBuilds[it.id]++
				txt := it.label
				if it.id == 2 {
					txt = fmt.Sprintf("%s:%d", it.label, item2Count.Get(c))
				}
				Text(c, txt, text.Style{Size: 13})
			})
		})
	}, TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if rootBuilds != 1 || itemBuilds[1] != 1 || itemBuilds[2] != 1 || itemBuilds[3] != 1 {
		t.Fatalf("initial builds unexpected: root=%d items=%+v", rootBuilds, itemBuilds)
	}

	// Reactive update inside item 2 only must invoke ss.callBuilder via shared forRun without rebuilding siblings or root.
	item2Count.Set(42)
	tv.StepFrame(16 * time.Millisecond)
	if rootBuilds != 1 || itemBuilds[1] != 1 || itemBuilds[2] != 2 || itemBuilds[3] != 1 {
		t.Fatalf("after item2 State update builds unexpected: root=%d items=%+v", rootBuilds, itemBuilds)
	}

	// Reorder and drop item 3 cleanly reuses item 1 & 2 with zero extra builds.
	list.Set([]rowItem{{2, "beta"}, {1, "alpha"}, {4, "delta"}})
	tv.StepFrame(32 * time.Millisecond)
	if rootBuilds != 2 || itemBuilds[1] != 1 || itemBuilds[2] != 2 || itemBuilds[4] != 1 {
		t.Fatalf("after reorder builds unexpected: root=%d items=%+v", rootBuilds, itemBuilds)
	}
	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func TestTextStyleCacheCollisionsAndHits(t *testing.T) {
	t.Parallel()
	v := &View{textStyles: make([]textStyleEntry, 1)}
	var entries []textStyleEntry
	var ids []uint32
	for i := range 24 {
		e := textStyleEntry{
			style: text.Style{
				Family: fmt.Sprintf("Family-%d", i%3),
				Size:   float32(10 + i),
				Weight: 400 + (i%4)*100,
				Italic: i%2 == 1,
			},
			opts: TextOpts{
				MaxLines: i % 5,
				NoWrap:   i%3 == 0,
				Ellipsis: [...]string{"", "...", "…"}[i%3],
				Align:    text.Align(i % 3),
			},
		}
		id := v.internTextStyle(e.style, e.opts)
		if id == 0 {
			t.Fatalf("entry %d got idx 0", i)
		}
		entries = append(entries, e)
		ids = append(ids, id)
	}
	for i, e := range entries {
		if got := v.internTextStyle(e.style, e.opts); got != ids[i] {
			t.Fatalf("style %d re-intern = %d, want %d", i, got, ids[i])
		}
	}
}

func TestHandleFontFeatures(t *testing.T) {
	t.Parallel()
	useTnum := NewState(false)
	var lblKey NodeKey
	tv, err := NewTestView(func(c *Ctx) {
		st := TextStyle{Family: "system-ui", Size: 14}
		if useTnum.Get(c) {
			st.Features = "tnum"
		}
		lblKey = Text(c, "12345", st).Key()
	}, TestViewOptions{Width: 200, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	checkFeatures := func(want string) {
		t.Helper()
		id := tv.View.findNodeByKey(lblKey)
		if id == 0 {
			t.Fatalf("node %v not found", lblKey)
		}
		if got := tv.View.textStyleEntry(ct).style.Features; got != want {
			t.Fatalf("text style Features = %q, want %q", got, want)
		}
	}
	checkFeatures("")

	useTnum.Set(true)
	tv.StepFrame(8 * time.Millisecond)
	checkFeatures("tnum")
}

func TestPlainTextStyleFastInternAndForRebuildNoSlabGrow(t *testing.T) {
	t.Parallel()
	rev := NewState(0)
	flip := NewState(false)
	items := make([]int, 64)
	for i := range items {
		items[i] = i
	}
	tv, err := NewTestView(func(c *Ctx) {
		r := rev.Get(c)
		f := flip.Get(c)
		Col(c).Size(Fill, Fill).Body(func() {
			if f {
				Box(c).Size(Px(40), Px(40))
			} else {
				Text(c, fmt.Sprintf("hdr-%d", r), TextStyle{Size: 15, Weight: 600, LineHeight: 1.43}).NoWrap()
			}
			Scope(c, func(c *Ctx) {
				_ = rev.Get(c)
				Col(c).Size(Fill, Fill).Body(func() {
					slice := items
					if r%2 == 1 {
						slice = items[:32]
					}
					For(c, slice, func(v int) int { return v }, func(c *Ctx, v int) {
						Text(c, fmt.Sprintf("row-%d", v), TextStyle{Size: 13, LineHeight: 1.35}).MaxLines(1)
					})
				})
			})
		})
	}, TestViewOptions{Width: 400, Height: 600, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Reorder/rebuild with <= items must NOT grow nodes/scopes slabs.
	nodeCap0 := tv.View.nodes.cap()
	scopeCap0 := tv.View.scopes.cap()
	rev.Set(1)
	tv.StepFrame(8 * time.Millisecond)
	rev.Set(2)
	tv.StepFrame(8 * time.Millisecond)
	if tv.View.nodes.cap() != nodeCap0 || tv.View.scopes.cap() != scopeCap0 {
		t.Fatalf("For rebuild grew slabs: nodes %d->%d, scopes %d->%d",
			nodeCap0, tv.View.nodes.cap(), scopeCap0, tv.View.scopes.cap())
	}

	// Verify plain internTextStyle hits consistently for identical parameters and 2-way cache works.
	stPlain := TextStyle{Size: 13, LineHeight: 1.35}
	opPlain := TextOpts{MaxLines: 1}
	idx1 := tv.View.internTextStyle(stPlain, opPlain)
	idx2 := tv.View.internTextStyle(stPlain, opPlain)
	if idx1 == 0 || idx1 != idx2 {
		t.Fatalf("plain internTextStyle mismatch: %d vs %d", idx1, idx2)
	}
	stSys := TextStyle{Family: "system-ui", Size: 13, LineHeight: 1.35}
	if s1, s2 := tv.View.internTextStyle(stSys, opPlain), tv.View.internTextStyle(stSys, opPlain); s1 == 0 || s1 != s2 || s1 == idx1 {
		t.Fatalf("system-ui plain internTextStyle mismatch: %d vs %d (empty=%d)", s1, s2, idx1)
	}

	// Exercise positional single-child kind swap (Text <-> Box).
	flip.Set(true)
	tv.StepFrame(8 * time.Millisecond)
	flip.Set(false)
	tv.StepFrame(8 * time.Millisecond)

	// Unmounting the For scope cleanly must NOT grow parent.forBoxFree.
	if parentSS := tv.View.scopes.at(1); len(parentSS.forBoxFree) > 64 {
		t.Fatalf("unexpected unbounded parent forBoxFree len=%d", len(parentSS.forBoxFree))
	}
}

