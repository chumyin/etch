package ui

import (
	"fmt"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/text"
)

func TestTextStyleInterningDeduplicationAndInvalidation(t *testing.T) {
	t.Parallel()
	if sz := unsafe.Sizeof(coldText{}); sz > 96 {
		t.Fatalf("expected slimmed coldText <= 96 B after splitting coldTextExtra, got %d", sz)
	}

	useAlt := NewState(false)
	tv, err := NewTestView(func(c *Ctx) {
		alt := useAlt.Get(c)
		stMain := text.Style{Family: "system-ui", Size: 14, Weight: 500}
		stBadge := text.Style{Family: "system-ui", Size: 11, Weight: 600}
		stMuted := text.Style{Family: "system-ui", Size: 13, LineHeight: 1.4}
		Col(c.KeyStr("root")).Size(Px(400), Hug).Body(func() {
			for i := range 333 {
				Text(c, fmt.Sprintf("a-%d", i), stMain).NoWrap(true)
				Text(c, fmt.Sprintf("b-%d", i), stBadge).MaxLines(1)
				if alt && i == 0 {
					Text(c, fmt.Sprintf("c-%d", i), stBadge).NoWrap(true)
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

	if got := len(tv.View.coldTextExtras); got != 1 {
		t.Fatalf("expected 0 coldTextExtras allocated for static text leaves (len=%d, want 1 sentinel)", got)
	}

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

func TestTextLayoutCommitParamsParityAndCacheReuse(t *testing.T) {
	t.Parallel()
	const (
		leftStr  = "left-nowrap-cache-parity"
		truncStr = "truncated-nowrap-cache-parity-exceeds-80px"
		rightStr = "right-nowrap-cache-parity"
	)

	tv, err := NewTestView(func(c *Ctx) {
		st := text.Style{Family: "system-ui", Size: 13}
		var nest func(depth int)
		nest = func(depth int) {
			if depth == 0 {
				Col(c.KeyStr("leaf")).W(Px(160)).H(Hug).Gap(4).Body(func() {
					Text(c, leftStr, st).W(Px(160)).NoWrap(true)
					Text(c, truncStr, st).W(Px(80)).NoWrap(true).Truncate(TruncateEnd)
					Text(c, rightStr, st).W(Px(160)).NoWrap(true).TextAlign(text.End)
				})
				return
			}
			Col(c.KeyStr(fmt.Sprintf("nest-%d", depth))).W(Fill).H(Hug).Body(func() {
				nest(depth - 1)
			})
		}
		Col(c.KeyStr("root")).Size(Px(480), Px(320)).Body(func() {
			nest(10)
		})
	}, TestViewOptions{Width: 480, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	madeAfterFirst := tv.View.rt.Text.LayoutsMade()
	if madeAfterFirst != 3 {
		t.Fatalf("LayoutsMade after first frame = %d, want 3 (prelayout/layout/commit should share cached params)", madeAfterFirst)
	}

	var seenLeft, seenTrunc, seenRight bool
	for idx := range tv.View.nodes {
		id := NodeID(idx)
		n := &tv.View.nodes[id]
		if !n.isAlive() || n.coldText == 0 {
			continue
		}
		ct := &tv.View.coldTexts[n.coldText]
		if ct.block == nil {
			t.Fatalf("node %d (%q) missing materialized text block", id, ct.str)
		}
		lp := tv.View.textParamsFor(id, ct, ct.lastMaxW)
		cp := tv.View.textParamsForCommit(id, ct, ct.lastMaxW)
		if lp != cp {
			t.Fatalf("textParamsFor != textParamsForCommit for %q:\n  layout=%+v\n  commit=%+v", ct.str, lp, cp)
		}
		if got := ct.block.Params(); got != lp {
			t.Fatalf("block.Params() != textParamsFor for %q:\n  block=%+v\n  layout=%+v", ct.str, got, lp)
		}
		switch ct.str {
		case leftStr:
			seenLeft = true
			if lp.Width != 0 {
				t.Fatalf("left-aligned NoWrap text expected normalized Width=0, got %v", lp.Width)
			}
		case truncStr:
			seenTrunc = true
			if lp.MaxLines != 1 {
				t.Fatalf("NoWrap+TruncateEnd text expected normalized MaxLines=1, got %d", lp.MaxLines)
			}
		case rightStr:
			seenRight = true
			if lp.Width <= 0 {
				t.Fatalf("right-aligned NoWrap text expected Width>0, got %v", lp.Width)
			}
		}
	}
	if !seenLeft || !seenTrunc || !seenRight {
		t.Fatalf("missing expected text nodes: left=%v trunc=%v right=%v", seenLeft, seenTrunc, seenRight)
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
		Col(c.KeyStr("scroll")).Size(Px(480), Px(320)).Clip(ClipRect).Scroll(ScrollOpts{Axes: ScrollVertical}).Gap(6).Body(func() {
			for i := 0; i < len(samples); i += 3 {
				Row(c.KeyStr(fmt.Sprintf("card-%d", i))).W(Fill).H(Px(40)).Gap(8).Body(func() {
					Text(c, samples[i], st).NoWrap(true)
					Text(c, samples[i+1], st).NoWrap(true)
					Text(c, samples[i+2], st).NoWrap(true)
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
		Col(c.KeyStr("root")).W(Px(600)).H(Hug).PadAll(12).Gap(8).Body(func() {
			for i := range count {
				Row(c.KeyStr(fmt.Sprintf("msg-%d", i))).
					Size(Fill, Hug).
					PadXY(12, 10).
					Gap(12).
					Body(func() {
						Box(c).Size(Px(36), Px(36))
						Col(c).Size(Flex(1), Hug).MinW(Px(0)).Body(func() {
							Text(c, bodies[i], st)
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
		Col(c.KeyStr("scroll")).Size(Px(640), Px(480)).Clip(ClipRect).Scroll(ScrollOpts{Axes: ScrollVertical}).PadAll(12).Body(func() {
			Grid(c.KeyStr("grid")).
				W(Fill).H(Hug).
				Gap(12).
				GridCols(TrackFr(1), TrackFr(1), TrackFr(1), TrackFr(1)).
				Body(func() {
					for i := range count {
						Box(c.KeyStr(fmt.Sprintf("cell-%d", i))).Size(Fill, Hug).PadAll(6).Body(func() {
							Text(c, bodies[i], st)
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
				Text(c.KeyStr("lbl"), txt, text.Style{Size: 13})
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
	colID := tv.View.nodes[tv.View.rootNode].firstChild
	item2ID := tv.View.nodes[tv.View.nodes[colID].firstChild].nextSibling
	item2Scope := tv.View.nodes[item2ID].ownedScope
	if nid := tv.View.keyToNode[deriveStrKey(item2Scope, "lbl")]; nid == 0 || tv.View.coldTexts[tv.View.nodes[nid].coldText].str != "beta:42" {
		t.Fatalf("item2 label text did not update via forRun: nid=%d", nid)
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

func TestDeriveOrdinalKeyParity(t *testing.T) {
	t.Parallel()
	for _, sc := range []ScopeID{1, 2, 17, 1024} {
		base := fnvMixByte(fnvMixU32(fnvOffset64, uint32(sc)), 0)
		for ord := uint32(1); ord <= 128; ord++ {
			got := deriveOrdinalKey(base, ord)
			want := deriveNodeKey(sc, nil, ord)
			if got != want {
				t.Fatalf("scope=%d ord=%d: deriveOrdinalKey=%d != deriveNodeKey=%d", sc, ord, got, want)
			}
		}
	}
}

func TestHandleFontFeatures(t *testing.T) {
	t.Parallel()
	useTnum := NewState(false)
	var lblKey NodeKey
	tv, err := NewTestView(func(c *Ctx) {
		st := text.Style{Family: "system-ui", Size: 14}
		lbl := Text(c.KeyStr("lbl"), "12345", st)
		if useTnum.Get(c) {
			lbl.FontFeatures("tnum")
		}
		lblKey = lbl.Key()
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
		ct := tv.View.allocColdText(&tv.View.nodes[id])
		if got := tv.View.textStyleEntry(ct).style.Features; got != want {
			t.Fatalf("text style Features = %q, want %q", got, want)
		}
	}
	checkFeatures("")

	useTnum.Set(true)
	tv.StepFrame(8 * time.Millisecond)
	checkFeatures("tnum")
}
