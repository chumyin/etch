//go:build etch_dev_param

package etch

import hostdevparam "ekesti.dev/etch/internal/devhost/devparam"

type devParamScalar interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64 | ~string | ~bool
}

// DevParam is a compiler-instrumentation hook used by `etch dev` live literal
// hot-patching (`-tags etch_dev_param`). Do not call directly.
func DevParam[T devParamScalar](id uint32, def T) T {
	return hostdevparam.DevParam(id, def)
}
