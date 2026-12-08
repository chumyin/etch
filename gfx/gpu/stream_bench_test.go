package gpu

import (
	"testing"

)

func BenchmarkImageCacheGet(b *testing.B) {
	c := NewImageCache(8 * 1024 * 1024)
	pix := make([]byte, 16*16*4)
	for id := uint16(1); id <= 64; id++ {
		c.Put(id, 16, 16, 64, FormatRGBA8Premul, pix)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := uint16(i&63) + 1
		if _, ok := c.Get(id, uint64(i)); !ok {
			b.Fatalf("missing id %d", id)
		}
	}
}

func BenchmarkImageCachePut(b *testing.B) {
	c := NewImageCache(8 * 1024 * 1024)
	pix := make([]byte, 16*16*4)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := uint16(i&63) + 1
		c.Put(id, 16, 16, 64, FormatRGBA8Premul, pix)
	}
}

