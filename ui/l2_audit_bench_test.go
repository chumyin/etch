package ui

import (
	"fmt"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/internal/rt"
)

type auditWorkspaceModel struct {
	rows        int
	sidebarRows int
	inspectRows int
	rowTitles   []string
	rowBadges   []string
	rowTimes    []string
	sideLabels  []string
	inspKeys    []string
	inspVals    []string
}

func newAuditWorkspaceModel(rows int) *auditWorkspaceModel {
	m := &auditWorkspaceModel{
		rows:        rows,
		sidebarRows: 40,
		inspectRows: 40,
		rowTitles:   make([]string, rows),
		rowBadges:   make([]string, rows),
		rowTimes:    make([]string, rows),
		sideLabels:  make([]string, 40),
		inspKeys:    make([]string, 40),
		inspVals:    make([]string, 40),
	}
	for i := range rows {
		m.rowTitles[i] = fmt.Sprintf("Task #%04d — Sync workspace index & GPU pipeline", i)
		m.rowBadges[i] = "ACTIVE"
		m.rowTimes[i] = fmt.Sprintf("%02d:%02d", (i/60)%24, i%60)
	}
	for i := range 40 {
		m.sideLabels[i] = fmt.Sprintf("Collection %02d", i)
		m.inspKeys[i] = fmt.Sprintf("Property %02d", i)
		m.inspVals[i] = fmt.Sprintf("val-%02d", i)
	}
	return m
}

var (
	auditStyleBody  = text.Style{Size: 13}
	auditStyleSmall = text.Style{Size: 11}
	auditStyleKPI   = text.Style{Size: 20, Weight: 700}
)

func buildAuditSidebar(c *Ctx, m *auditWorkspaceModel) {
	Col(c).Size(Px(220), Fill).Bg(Hex(0x141416)).PadAll(8).Gap(4).Body(func() {
		for i := range m.sidebarRows {
			Row(c).Size(Fill, Px(26)).PadXY(8, 4).Radius(4).Bg(Hex(0x1E1E22)).Body(func() {
				Box(c).Size(Px(8), Px(8)).Radius(4).Bg(Hex(0x6366F1))
				Text(c, m.sideLabels[i], auditStyleBody).Fg(Hex(0xE4E4E7)).NoWrap()
			})
		}
	})
}

func buildAuditTable(c *Ctx, m *auditWorkspaceModel) {
	Col(c).Size(Fill, Fill).PadAll(8).Gap(2).Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
		for i := range m.rows {
			Row(c).Size(Fill, Px(30)).PadXY(10, 4).Gap(8).Cross(AlignCenter).Radius(4).Bg(Hex(0x18181B)).Body(func() {
				Box(c).Size(Px(10), Px(10)).Radius(5).Bg(Hex(0x22C55E))
				Text(c, m.rowTitles[i], auditStyleBody).Fg(Hex(0xF4F4F5)).Size(Flex(1), Auto).NoWrap()
				Box(c).PadXY(6, 2).Radius(4).Bg(Hex(0x27272A)).Body(func() {
					Text(c, m.rowBadges[i], auditStyleSmall).Fg(Hex(0xA1A1AA)).NoWrap()
				})
				Text(c, m.rowTimes[i], auditStyleSmall).Fg(Hex(0x71717A)).NoWrap()
			})
		}
	})
}

func buildAuditInspector(c *Ctx, m *auditWorkspaceModel) {
	Col(c).Size(Px(260), Fill).Bg(Hex(0x141416)).PadAll(8).Gap(4).Body(func() {
		for i := range m.inspectRows {
			Row(c).Size(Fill, Px(24)).Justify(AlignSpaceBetween).Cross(AlignCenter).Body(func() {
				Text(c, m.inspKeys[i], auditStyleSmall).Fg(Hex(0xA1A1AA)).NoWrap()
				Text(c, m.inspVals[i], auditStyleSmall).Fg(Hex(0xF4F4F5)).NoWrap()
			})
		}
	})
}

// 1. Parent rebuild cost on complex multi-panel scenes (~1k, ~3.5k, ~10k nodes).
func BenchmarkL2Audit_ParentRebuild(b *testing.B) {
	for _, rows := range []int{100, 400, 1200} {
		m := newAuditWorkspaceModel(rows)

		b.Run(fmt.Sprintf("rows=%d/ScopeOnly", rows), func(b *testing.B) {
			tick := NewState(0)
			surf := rt.NewSurface(nil, 1920, 1080, 1)
			v := newView(surf, func(c *Ctx) {
				t := tick.Get(c)
				Col(c).Size(Fill, Fill).Bg(Hex(0x09090B)).Body(func() {
					Row(c).Size(Fill, Px(40)).PadXY(12, 0).Cross(AlignCenter).Bg(Hex(0x18181B)).Body(func() {
						Text(c, fmt.Sprintf("Tick %d", t), auditStyleBody).Fg(Hex(0xF4F4F5)).NoWrap()
					})
					Row(c).Size(Fill, Flex(1)).Body(func() {
						Scope(c, func(c *Ctx) { buildAuditSidebar(c, m) })
						Scope(c, func(c *Ctx) { buildAuditTable(c, m) })
						Scope(c, func(c *Ctx) { buildAuditInspector(c, m) })
					})
				})
			}, ViewOptions{DisableTasks: true})
			defer v.Detach()
			v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
			b.ReportMetric(float64(v.nodeLen()), "nodes")

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				tick.Set(i + 1)
				v.stepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
			}
		})

		b.Run(fmt.Sprintf("rows=%d/MemoPropsNamed", rows), func(b *testing.B) {
			tick := NewState(0)
			surf := rt.NewSurface(nil, 1920, 1080, 1)
			v := newView(surf, func(c *Ctx) {
				t := tick.Get(c)
				Col(c).Size(Fill, Fill).Bg(Hex(0x09090B)).Body(func() {
					Row(c).Size(Fill, Px(40)).PadXY(12, 0).Cross(AlignCenter).Bg(Hex(0x18181B)).Body(func() {
						Text(c, fmt.Sprintf("Tick %d", t), auditStyleBody).Fg(Hex(0xF4F4F5)).NoWrap()
					})
					Row(c).Size(Fill, Flex(1)).Body(func() {
						Memo(c, m, buildAuditSidebar)
						Memo(c, m, buildAuditTable)
						Memo(c, m, buildAuditInspector)
					})
				})
			}, ViewOptions{DisableTasks: true})
			defer v.Detach()
			v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
			b.ReportMetric(float64(v.nodeLen()), "nodes")

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				tick.Set(i + 1)
				v.stepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
			}
		})

		b.Run(fmt.Sprintf("rows=%d/IsolatedHotScope", rows), func(b *testing.B) {
			tick := NewState(0)
			surf := rt.NewSurface(nil, 1920, 1080, 1)
			v := newView(surf, func(c *Ctx) {
				Col(c).Size(Fill, Fill).Bg(Hex(0x09090B)).Body(func() {
					Row(c).Size(Fill, Px(40)).PadXY(12, 0).Cross(AlignCenter).Bg(Hex(0x18181B)).Body(func() {
						Scope(c, func(c *Ctx) {
							t := tick.Get(c)
							Text(c, fmt.Sprintf("Tick %d", t), auditStyleBody).Fg(Hex(0xF4F4F5)).NoWrap()
						})
					})
					Row(c).Size(Fill, Flex(1)).Body(func() {
						buildAuditSidebar(c, m)
						buildAuditTable(c, m)
						buildAuditInspector(c, m)
					})
				})
			}, ViewOptions{DisableTasks: true})
			defer v.Detach()
			v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
			b.ReportMetric(float64(v.nodeLen()), "nodes")

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				tick.Set(i + 1)
				v.stepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
			}
		})
	}
}

// 2. Live 144Hz leaf text update inside a ~3,300-node complex scene via Scope+Text.
func BenchmarkL2Audit_LiveLeafText(b *testing.B) {
	m := newAuditWorkspaceModel(400)
	vals := make([]string, 256)
	for i := range vals {
		vals[i] = fmt.Sprintf("$%d,%03d.%02d", 100+i, (i*37)%1000, i%100)
	}

	runCase := func(b *testing.B, fixedWidth bool) {
		kpi := NewState(vals[0])
		surf := rt.NewSurface(nil, 1920, 1080, 1)
		v := newView(surf, func(c *Ctx) {
			Col(c).Size(Fill, Fill).Bg(Hex(0x09090B)).Body(func() {
				Row(c).Size(Fill, Px(52)).PadXY(16, 8).Gap(16).Cross(AlignCenter).Bg(Hex(0x18181B)).Body(func() {
					Scope(c, func(c *Ctx) {
						h := Text(c, kpi.Get(c), auditStyleKPI).Fg(Hex(0xF8FAFC)).NoWrap()
						if fixedWidth {
							h.Size(Px(180), Px(28))
						}
					})
					Text(c, "Live Throughput KPI", auditStyleSmall).Fg(Hex(0xA1A1AA)).NoWrap()
				})
				Row(c).Size(Fill, Flex(1)).Body(func() {
					buildAuditSidebar(c, m)
					buildAuditTable(c, m)
					buildAuditInspector(c, m)
				})
			})
		}, ViewOptions{DisableTasks: true})
		defer v.Detach()
		v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
		b.ReportMetric(float64(v.nodeLen()), "nodes")

		fullDirtyCount := 0
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			kpi.Set(vals[(i+1)&255])
			v.stepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
			if surf.WorkScene().FullPoolDirty {
				fullDirtyCount++
			}
		}
		b.ReportMetric(float64(fullDirtyCount), "full_dirty")
	}

	b.Run("ScopeText/FixedSize", func(b *testing.B) { runCase(b, true) })
	b.Run("ScopeText/AutoSize", func(b *testing.B) { runCase(b, false) })
}

// 3. Live 144Hz leaf color update inside a ~3,300-node scene via Scope+Bg.
func BenchmarkL2Audit_LiveLeafColor(b *testing.B) {
	m := newAuditWorkspaceModel(400)
	cols := []Color{Hex(0x22C55E), Hex(0xEF4444), Hex(0xF59E0B), Hex(0x6366F1)}

	b.Run("ScopeBg", func(b *testing.B) {
		st := NewState(cols[0])
		surf := rt.NewSurface(nil, 1920, 1080, 1)
		v := newView(surf, func(c *Ctx) {
			Col(c).Size(Fill, Fill).Bg(Hex(0x09090B)).Body(func() {
				Row(c).Size(Fill, Px(40)).PadXY(16, 8).Cross(AlignCenter).Bg(Hex(0x18181B)).Body(func() {
					Scope(c, func(c *Ctx) {
						Box(c).Size(Px(12), Px(12)).Radius(6).Bg(st.Get(c))
					})
				})
				Row(c).Size(Fill, Flex(1)).Body(func() {
					buildAuditSidebar(c, m)
					buildAuditTable(c, m)
					buildAuditInspector(c, m)
				})
			})
		}, ViewOptions{DisableTasks: true})
		defer v.Detach()
		v.stepFrame(8*time.Millisecond, 8*time.Millisecond)

		fullDirtyCount := 0
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			st.Set(cols[(i+1)&3])
			v.stepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
			if surf.WorkScene().FullPoolDirty {
				fullDirtyCount++
			}
		}
		b.ReportMetric(float64(fullDirtyCount), "full_dirty")
	})
}

// 4. Focus move cost in a 200-control form: targeted O(1) Ref.IsFocused(c) vs per-control state.
func BenchmarkL2Audit_FocusMove200Controls(b *testing.B) {
	b.Run("TargetedRefIsFocused", func(b *testing.B) {
		refs := make([]*Ref, 200)
		for i := range refs {
			refs[i] = &Ref{}
		}
		surf := rt.NewSurface(nil, 1200, 900, 1)
		v := newView(surf, func(c *Ctx) {
			Col(c).Size(Fill, Fill).Gap(2).Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
				for i := range refs {
					r := refs[i]
					Scope(c, func(c *Ctx) {
						bg := Hex(0x18181B)
						if r.IsFocused(c) {
							bg = Hex(0x312E81)
						}
						Box(c).Ref(r).Size(Fill, Px(28)).Bg(bg).FocusNode(FocusNode{TabIndex: 0}).Body(func() {
							Text(c, "Control", auditStyleSmall).Fg(Hex(0xF4F4F5))
						})
					})
				}
			})
		}, ViewOptions{DisableTasks: true})
		defer v.Detach()
		v.stepFrame(8*time.Millisecond, 8*time.Millisecond)

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			refs[i%200].Focus()
			v.stepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
		}
	})

	b.Run("PerControlFocusState", func(b *testing.B) {
		refs := make([]*Ref, 200)
		foc := make([]*State[bool], 200)
		for i := range refs {
			refs[i] = &Ref{}
			foc[i] = NewState(false)
		}
		surf := rt.NewSurface(nil, 1200, 900, 1)
		v := newView(surf, func(c *Ctx) {
			Col(c).Size(Fill, Fill).Gap(2).Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
				for i := range refs {
					r, st := refs[i], foc[i]
					Scope(c, func(c *Ctx) {
						bg := Hex(0x18181B)
						if st.Get(c) {
							bg = Hex(0x312E81)
						}
						Box(c).Ref(r).Size(Fill, Px(28)).Bg(bg).FocusNode(FocusNode{
							TabIndex: 0,
							OnFocus:  func(bool) { st.Set(true) },
							OnBlur:   func() { st.Set(false) },
						}).Body(func() {
							Text(c, "Control", auditStyleSmall).Fg(Hex(0xF4F4F5))
						})
					})
				}
			})
		}, ViewOptions{DisableTasks: true})
		defer v.Detach()
		v.stepFrame(8*time.Millisecond, 8*time.Millisecond)

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			refs[i%200].Focus()
			v.stepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
		}
	})
}

// 5. Rapid debounce re-arming: c.WakeAfter vs direct View timer slot (no rebuild).
func BenchmarkL2Audit_DebounceRearm(b *testing.B) {
	b.Run("ScopeWakeAfter", func(b *testing.B) {
		rev := NewState[uint64](0)
		surf := rt.NewSurface(nil, 800, 600, 1)
		v := newView(surf, func(c *Ctx) {
			Scope(c, func(c *Ctx) {
				if rev.Get(c) > 0 {
					c.WakeAfter(200 * time.Millisecond)
				}
				Box(c).Size(Px(200), Px(32)).Bg(Hex(0x18181B))
			})
		}, ViewOptions{DisableTasks: true})
		defer v.Detach()
		v.stepFrame(8*time.Millisecond, 8*time.Millisecond)

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rev.Set(uint64(i + 1))
			v.stepFrame(8*time.Millisecond, time.Duration(i+2)*time.Millisecond)
		}
	})

	b.Run("ImperativeTimerSlotNoRebuild", func(b *testing.B) {
		var slot *scheduledTimerSlot
		surf := rt.NewSurface(nil, 800, 600, 1)
		v := newView(surf, func(c *Ctx) {
			slot = Use(c, func(s *scheduledTimerSlot) { s.heapIdx = -1 })
			Box(c).Size(Px(200), Px(32)).Bg(Hex(0x18181B))
		}, ViewOptions{DisableTasks: true})
		defer v.Detach()
		v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
		cb := func() {}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			slot.sync(true, v, uint64(i+1), 200*time.Millisecond, 0, true, cb)
		}
	})
}
