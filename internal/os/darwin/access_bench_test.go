//go:build darwin && !ios

package darwin

import (
	"fmt"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

func benchmarkAccessTree(rows int) *driver.AccessTree {
	nodes := make([]driver.AccessNode, rows+1)
	nodes[0] = driver.AccessNode{
		ID:      1,
		Parent:  -1,
		Role:    driver.RoleList,
		Label:   "Rows",
		Bounds:  driver.RectF{W: 600, H: 800},
		SetSize: rows,
	}
	for i := range rows {
		nodes[i+1] = driver.AccessNode{
			ID:       uint64(i + 2),
			Parent:   0,
			Role:     driver.RoleRow,
			Label:    fmt.Sprintf("Row %03d", i),
			Bounds:   driver.RectF{Y: float64(i * 24), W: 600, H: 24},
			PosInSet: i + 1,
		}
	}
	return &driver.AccessTree{Nodes: nodes, Focus: 2}
}

// BenchmarkAccessTreeUpdate measures real AppKit NSAccessibilityElement sync cost
// across a 400-row list for steady trees vs. single-row label mutations (L2 target).
func BenchmarkAccessTreeUpdate(b *testing.B) {
	b.Run("steady_400", func(b *testing.B) {
		s := accessFixture(b)
		tree := benchmarkAccessTree(400)
		withPool(func() { s.UpdateAccessibility(tree) })
		b.ReportAllocs()
		for b.Loop() {
			withPool(func() { s.UpdateAccessibility(tree) })
		}
	})

	b.Run("one_row_changed", func(b *testing.B) {
		s := accessFixture(b)
		treeA := benchmarkAccessTree(400)
		treeB := benchmarkAccessTree(400)
		treeB.Nodes[200].Label = "Row 199 (edited)"
		withPool(func() { s.UpdateAccessibility(treeA) })
		var flip bool
		b.ReportAllocs()
		for b.Loop() {
			flip = !flip
			t := treeA
			if flip {
				t = treeB
			}
			withPool(func() { s.UpdateAccessibility(t) })
		}
	})
}
