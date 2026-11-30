package platform

import (
	"fmt"
	"testing"
)

func benchAccessRows(rows int) *AccessTree {
	nodes := make([]AccessNode, rows+1)
	nodes[0] = AccessNode{ID: 1, Parent: -1, Role: RoleList, Label: "Rows", SetSize: rows}
	for i := range rows {
		nodes[i+1] = AccessNode{
			ID:       uint64(i + 2),
			Parent:   0,
			ParentID: 1,
			Role:     RoleRow,
			Label:    fmt.Sprintf("Row %03d", i),
			PosInSet: i + 1,
		}
	}
	return &AccessTree{Nodes: nodes, Focus: 2}
}

// BenchmarkAccessDeltaApply measures pure-Go AccessDelta.Apply cost on a
// 400-row accessibility tree before incremental native bridges consume it.
func BenchmarkAccessDeltaApply(b *testing.B) {
	base := benchAccessRows(400)

	b.Run("one_row_upsert", func(b *testing.B) {
		delta := &AccessDelta{
			Upserts: []AccessNode{{
				ID:       201,
				ParentID: 1,
				Role:     RoleRow,
				Label:    "Row 199 (updated)",
				PosInSet: 200,
			}},
		}
		var count int
		b.ReportAllocs()
		for b.Loop() {
			out := delta.Apply(base)
			count += len(out.Nodes)
		}
		if count == 0 {
			b.Fatal("expected nodes")
		}
	})

	b.Run("ten_rows_insert_remove", func(b *testing.B) {
		upserts := make([]AccessNode, 10)
		removes := make([]uint64, 10)
		for i := range 10 {
			removes[i] = uint64(300 + i)
			upserts[i] = AccessNode{
				ID:       uint64(1000 + i),
				ParentID: 1,
				Role:     RoleRow,
				Label:    "Inserted row",
				PosInSet: 400 + i + 1,
			}
		}
		delta := &AccessDelta{Upserts: upserts, Removes: removes}
		var count int
		b.ReportAllocs()
		for b.Loop() {
			out := delta.Apply(base)
			count += len(out.Nodes)
		}
		if count == 0 {
			b.Fatal("expected nodes")
		}
	})
}

// BenchmarkInRegion measures hit-test cost across shaped window input regions.
func BenchmarkInRegion(b *testing.B) {
	for _, n := range []int{8, 64} {
		b.Run(fmt.Sprintf("rects_%d", n), func(b *testing.B) {
			region := make([]Rect, n)
			for i := range region {
				region[i] = Rect{X: (i % 8) * 100, Y: (i / 8) * 60, Width: 80, Height: 48}
			}
			tail := region[len(region)-1]
			hitX, hitY := float64(tail.X+tail.Width/2), float64(tail.Y+tail.Height/2)
			missX, missY := float64(tail.X+tail.Width+5), float64(tail.Y+5)
			var hits int
			b.ReportAllocs()
			for b.Loop() {
				if InRegion(region, hitX, hitY) {
					hits++
				}
				if InRegion(region, missX, missY) {
					hits++
				}
			}
			if hits == 0 {
				b.Fatal("expected hit on tail rect")
			}
		})
	}
}
