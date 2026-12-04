package content

import "testing"

func TestConnDirtyCoalescing(t *testing.T) {
	var c Conn
	if got := c.DrainDirty(); got != DirtyNone {
		t.Fatalf("initial DrainDirty = %v, want DirtyNone", got)
	}
	if c.MarkDirty(DirtyNone) {
		t.Fatal("MarkDirty(DirtyNone) reported new dirtiness")
	}
	if !c.MarkDirty(DirtyParam) {
		t.Fatal("first MarkDirty(DirtyParam) did not report transition from clean")
	}
	if c.MarkDirty(DirtyParam) {
		t.Fatal("duplicate MarkDirty(DirtyParam) reported transition from clean")
	}
	// Adding new scope bits while already dirty coalesces without returning true.
	if c.MarkDirty(DirtyLayout | DirtyTree) {
		t.Fatal("escalating dirty scope reported transition from clean")
	}
	want := DirtyParam | DirtyLayout | DirtyTree
	if got := c.DrainDirty(); got != want {
		t.Fatalf("DrainDirty = %v, want %v", got, want)
	}
	if got := c.DrainDirty(); got != DirtyNone {
		t.Fatalf("second DrainDirty = %v, want DirtyNone", got)
	}
	if !c.MarkDirty(DirtyAccess) {
		t.Fatal("MarkDirty after DrainDirty did not report transition from clean")
	}
	if got := c.DrainDirty(); got != DirtyAccess {
		t.Fatalf("DrainDirty after re-dirty = %v, want DirtyAccess", got)
	}
}

func TestEnvMasks(t *testing.T) {
	wantAll := EnvTheme | EnvIntl | EnvTitleBar | EnvActive | EnvContentCorners | EnvVibrancy | EnvScale | EnvWideGamut | EnvRefreshPeriod | EnvOccluded | EnvFocused | EnvAccessibility | EnvWindowButtons
	if EnvAll != wantAll {
		t.Fatalf("EnvAll = %#x does not equal the union of all masks %#x", uint32(EnvAll), uint32(wantAll))
	}
	if EnvTheme&EnvIntl != 0 {
		t.Fatalf("EnvTheme (%#x) overlaps EnvIntl (%#x)", uint32(EnvTheme), uint32(EnvIntl))
	}
	if DirtyAll&(DirtyPaint|DirtyMotion) != (DirtyPaint | DirtyMotion) {
		t.Fatalf("DirtyAll = %#x missing DirtyPaint/DirtyMotion", uint8(DirtyAll))
	}
}

func BenchmarkConnDirty(b *testing.B) {
	b.Run("same_scope", func(b *testing.B) {
		var c Conn
		c.MarkDirty(DirtyTree)
		var any bool
		b.ReportAllocs()
		for b.Loop() {
			any = c.MarkDirty(DirtyTree)
		}
		if any {
			b.Fatal("expected coalesced duplicate MarkDirty to return false")
		}
	})

	b.Run("escalate_drain", func(b *testing.B) {
		var c Conn
		var drained DirtyScope
		b.ReportAllocs()
		for b.Loop() {
			c.MarkDirty(DirtyParam)
			c.MarkDirty(DirtyLayout)
			c.MarkDirty(DirtyTree)
			drained |= c.DrainDirty()
		}
		if drained != DirtyParam|DirtyLayout|DirtyTree {
			b.Fatalf("unexpected drained mask: %v", drained)
		}
	})

	b.Run("parallel_mark", func(b *testing.B) {
		var c Conn
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			var i uint32
			for pb.Next() {
				scope := DirtyScope(1 << (i & 3))
				_ = c.MarkDirty(scope)
				if i&63 == 0 {
					_ = c.DrainDirty()
				}
				i++
			}
		})
	})
}
