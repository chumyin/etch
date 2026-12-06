package etch

import "github.com/ekesti/etch/internal/devparam"

// DevParamScalar constrains all scalar types (including user-defined named
// types with matching underlying types) eligible for Tier 0 live-patching.
type DevParamScalar interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64 | ~string | ~bool
}

// DevParam reads a live-patchable literal slot indexed by id, returning any
// active runtime override converted to T, or def when unpatched. Call sites are
// emitted by `etch dev`'s Tier 0 instrumentation overlay.
func DevParam[T DevParamScalar](id uint32, def T) T {
	return devparam.Get(id, def)
}
