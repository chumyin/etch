package atlas

import "image"

// EnsurePageSnapshot ensures page slot id exists and is initialized cleanly for
// an external snapshot/delta stream with matching (w, h, bpp, gen). Intermediate
// unallocated slots stay inactive.
func (pa *PagedAtlas) EnsurePageSnapshot(id PageID, w, h, bpp int, gen uint64) *Page {
	if pa == nil || int(id) >= MaxPages || w <= 0 || h <= 0 || (bpp != 1 && bpp != 4) {
		return nil
	}
	if pa.opts.BPP == 0 {
		pa.opts.BPP = bpp
	}
	for len(pa.pages) <= int(id) {
		pid := PageID(len(pa.pages))
		pa.pages = append(pa.pages, &Page{ID: pid})
	}
	p := pa.pages[id]
	if p == nil {
		p = &Page{ID: id}
		pa.pages[id] = p
	}
	if !p.active || p.W != w || p.H != h || p.BPP != bpp || p.gen != gen {
		p.init(bpp, w, h, gen)
		pa.setPageGen(id, gen)
		if gen >= pa.nextGen {
			pa.nextGen = gen + 1
		}
		pa.syncBackingBytes()
		pa.version++
		pa.repackEpoch.Add(1)
	}
	return p
}

// ApplyRect applies a pixel sub-rectangle received from a delta stream onto an
// active snapshot page whose generation matches gen, recording the dirty rect
// in the page change log so downstream GPU uploaders perform partial uploads.
func (pa *PagedAtlas) ApplyRect(id PageID, gen uint64, rect image.Rectangle, pix []byte, stride int) bool {
	if pa == nil || int(id) >= len(pa.pages) {
		return false
	}
	p := pa.pages[id]
	if p == nil || !p.active || p.gen != gen || p.Pix == nil {
		return false
	}
	bounds := image.Rect(0, 0, p.W, p.H)
	r := rect.Intersect(bounds)
	if r.Empty() {
		return false
	}
	bpp := p.BPP
	rowBytes := r.Dx() * bpp
	if stride <= 0 {
		stride = rect.Dx() * bpp
	}
	if stride < rowBytes {
		return false
	}
	srcOffBase := (r.Min.Y-rect.Min.Y)*stride + (r.Min.X-rect.Min.X)*bpp
	if srcOffBase < 0 || srcOffBase+(r.Dy()-1)*stride+rowBytes > len(pix) {
		return false
	}
	dstStride := p.W * bpp
	for y := 0; y < r.Dy(); y++ {
		dstOff := (r.Min.Y+y)*dstStride + r.Min.X*bpp
		srcOff := srcOffBase + y*stride
		copy(p.Pix[dstOff:dstOff+rowBytes], pix[srcOff:srcOff+rowBytes])
	}
	p.version++
	p.log = append(p.log, atlasChange{version: p.version, r: r})
	if len(p.log) > atlasLog {
		p.compactLog()
	}
	pa.version++
	return true
}

// ReleasePageSnapshot marks snapshot page id inactive and updates atlas accounting.
func (pa *PagedAtlas) ReleasePageSnapshot(id PageID) {
	if pa == nil || int(id) >= len(pa.pages) {
		return
	}
	p := pa.pages[id]
	if p == nil || !p.active {
		return
	}
	p.release(pa.allocGen())
	pa.setPageGen(id, 0)
	pa.trimTrailingInactive()
	pa.syncBackingBytes()
	pa.version++
	pa.repackEpoch.Add(1)
}

// CloneSnapshots returns an independent PagedAtlas containing immutable copies of all
// active pages so off-main-thread software fallback renders never race with live updates.
func (pa *PagedAtlas) CloneSnapshots() *PagedAtlas {
	if pa == nil {
		return nil
	}
	opts := pa.opts
	opts.LazyFirstPage = true
	out := NewPaged(opts)
	for i, p := range pa.pages {
		if p == nil || !p.active || p.W <= 0 || p.H <= 0 || len(p.Pix) == 0 {
			continue
		}
		pid := PageID(i)
		dstP := out.EnsurePageSnapshot(pid, p.W, p.H, p.BPP, p.gen)
		if dstP != nil && len(dstP.Pix) == len(p.Pix) {
			copy(dstP.Pix, p.Pix)
			dstP.version = p.version
		}
	}
	return out
}
