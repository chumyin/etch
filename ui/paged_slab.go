package ui

import (
	"cmp"
	"slices"
	"unsafe"
)

const (
	slabPageShift = 12
	slabPageSize  = 1 << slabPageShift
	slabPageMask  = slabPageSize - 1
)

// pagedSlab stores arena elements across fixed 4,096-entry pages (with an
// adaptive <= 4,096 page 0) so growth never copies large contiguous slabs and
// TrimMemory can drop unused trailing pages in O(1).
type pagedSlab[T any] struct {
	pages [][]T
	n     int
}

func newPagedSlab[T any](initLen, initCap int) pagedSlab[T] {
	if initCap < initLen {
		initCap = initLen
	}
	if initCap <= 0 {
		return pagedSlab[T]{n: initLen}
	}
	if initCap <= slabPageSize {
		return pagedSlab[T]{
			pages: [][]T{make([]T, initCap)},
			n:     initLen,
		}
	}
	numPages := (initCap + slabPageMask) >> slabPageShift
	pages := make([][]T, numPages)
	for i := range pages {
		pages[i] = make([]T, slabPageSize)
	}
	return pagedSlab[T]{
		pages: pages,
		n:     initLen,
	}
}

func (s *pagedSlab[T]) len() int {
	return s.n
}

func (s *pagedSlab[T]) cap() int {
	np := len(s.pages)
	if np == 0 {
		return 0
	}
	if np == 1 {
		return len(s.pages[0])
	}
	return np << slabPageShift
}

func (s *pagedSlab[T]) at(idx int) *T {
	return &s.pages[idx>>slabPageShift][idx&slabPageMask]
}

func (s *pagedSlab[T]) push(elem T) int {
	idx := s.n
	pi := idx >> slabPageShift
	if pi < len(s.pages) {
		page := s.pages[pi]
		off := idx & slabPageMask
		if off < len(page) {
			page[off] = elem
			s.n = idx + 1
			return idx
		}
	}
	return s.pushSlow(elem)
}

func (s *pagedSlab[T]) pushSlow(elem T) int {
	idx := s.n
	s.reserve(idx + 1)
	*s.at(idx) = elem
	s.n = idx + 1
	return idx
}

func (s *pagedSlab[T]) reserve(minCap int) {
	if minCap <= s.cap() {
		return
	}
	if len(s.pages) == 0 {
		c0 := min(max(minCap, 16), slabPageSize)
		s.pages = append(s.pages, make([]T, c0))
	} else if len(s.pages[0]) < slabPageSize {
		old0 := s.pages[0]
		target0 := min(max(len(old0)*2, max(minCap, 16)), slabPageSize)
		if minCap > slabPageSize {
			target0 = slabPageSize
		}
		new0 := make([]T, target0)
		if copyN := min(s.n, len(old0)); copyN > 0 {
			copy(new0, old0[:copyN])
		}
		s.pages[0] = new0
	}
	if minCap <= s.cap() {
		return
	}
	needPages := (minCap + slabPageMask) >> slabPageShift
	for len(s.pages) < needPages {
		s.pages = append(s.pages, make([]T, slabPageSize))
	}
}

func (s *pagedSlab[T]) clearRange(from, to int) {
	if from >= to {
		return
	}
	for from < to {
		pi := from >> slabPageShift
		if pi >= len(s.pages) {
			break
		}
		page := s.pages[pi]
		off := from & slabPageMask
		end := min(len(page), off+(to-from))
		clear(page[off:end])
		from += end - off
	}
}

func (s *pagedSlab[T]) trim(newLen, minCap int, aggressive bool) int {
	oldCap := s.cap()
	if newLen < s.n {
		s.clearRange(newLen, s.n)
		s.n = newLen
	}
	if len(s.pages) == 0 {
		return 0
	}
	keepPages := 1
	if s.n > slabPageSize {
		keepPages = (s.n + slabPageMask) >> slabPageShift
	}
	if keepPages < len(s.pages) {
		clear(s.pages[keepPages:])
		s.pages = s.pages[:keepPages]
	}
	if keepPages == 1 && len(s.pages[0]) > minCap && slabOverThreshold(len(s.pages[0]), s.n, minCap, aggressive) {
		targetCap := max(s.n, minCap)
		if !aggressive {
			targetCap = max(s.n+s.n/4, minCap)
		}
		targetCap = min(targetCap, slabPageSize)
		if targetCap < len(s.pages[0]) {
			shrunk := make([]T, targetCap)
			if s.n > 0 {
				copy(shrunk, s.pages[0][:s.n])
			}
			s.pages[0] = shrunk
		}
	}
	if aggressive && cap(s.pages) > max(keepPages*2, 16) {
		pages := make([][]T, keepPages)
		copy(pages, s.pages[:keepPages])
		s.pages = pages
	}
	return max(oldCap-s.cap(), 0)
}

func trimTrailingFreePaged[T any, I ~uint32](s *pagedSlab[T], free []I, bits []uint64, minLen, minCap int, aggressive bool) ([]I, []uint64, int) {
	curLen := s.len()
	if curLen <= minLen && s.cap() <= minCap && cap(free) <= minCap {
		return free, bits, 0
	}
	words := (curLen + 63) / 64
	if cap(bits) < words {
		bits = make([]uint64, words)
	} else {
		bits = bits[:words]
		clear(bits)
	}
	for _, f := range free {
		idx := int(f)
		if idx >= minLen && idx < curLen {
			bits[idx>>6] |= 1 << (uint(idx) & 63)
		}
	}
	newLen := curLen
	for newLen > minLen {
		idx := newLen - 1
		if bits[idx>>6]&(1<<(uint(idx)&63)) == 0 {
			break
		}
		newLen--
	}
	oldFreeCap := cap(free)
	if newLen < curLen {
		out := free[:0]
		for _, f := range free {
			if int(f) < newLen {
				out = append(out, f)
			}
		}
		clear(free[len(out):])
		free = out
	}
	if len(free) > 1 {
		// Sort descending so LIFO pops reuse lowest indices first and pack slabs downward.
		slices.SortFunc(free, func(a, b I) int { return cmp.Compare(b, a) })
	}
	reclaimedSlots := s.trim(newLen, minCap, aggressive)
	if slabOverThreshold(cap(free), len(free), minCap, aggressive) {
		var shrunkFree []I
		if len(free) > 0 || !aggressive {
			targetCap := max(len(free), minCap)
			shrunkFree = make([]I, len(free), targetCap)
			copy(shrunkFree, free)
		}
		free = shrunkFree
	}
	reclaimed := reclaimedSlots*int(unsafe.Sizeof(*new(T))) +
		max(oldFreeCap-cap(free), 0)*int(unsafe.Sizeof(*new(I)))
	return free, bits, reclaimed
}
