//go:build darwin

package metal

import (
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
)

const (
	maxInFlight          = 2
	maxTrackedDirtySpans = 64
	maxTrackedAtlasPages = 64
	defaultStagingBytes  = 64 << 10  // 64 KiB baseline staging ring
	maxIdleStagingBytes  = 256 << 10 // trim back above 256 KiB on Tier1A
)


type umaBuffer struct {
	buf           id
	ptr           unsafe.Pointer
	capBytes      uint64
	volatile      bool
	writeCombined bool
}

func (b *umaBuffer) ensure(mtlDev id, needBytes uint64) (reallocated bool) {
	if needBytes == 0 {
		needBytes = 64
	}
	if b.buf != 0 && !b.volatile && b.capBytes >= needBytes {
		return false
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	if b.buf != 0 && b.volatile {
		b.volatile = false
		prev := msg1(b.buf, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
		if uint64(prev) == mtlPurgeableStateEmpty {
			releaseObj(b.buf)
			b.buf = 0
			b.ptr = nil
			b.capBytes = 0
			reallocated = true
		}
	}
	if b.buf != 0 && b.capBytes >= needBytes {
		return reallocated
	}
	newCap := max(b.capBytes*2, needBytes, 4096)
	opts := mtlResourceStorageModeShared
	if b.writeCombined {
		opts = mtlResourceSharedWriteCombined
	}
	newBuf := msg2(mtlDev, selNewBufferWithLengthOptions, uintptr(newCap), uintptr(opts))
	if newBuf == 0 {
		return false
	}
	if b.buf != 0 {
		releaseObj(b.buf)
	}
	b.buf = newBuf
	b.ptr = msgPtr0(newBuf, selContents)
	b.capBytes = newCap
	b.volatile = false
	return true
}

func (b *umaBuffer) destroy() {
	if b.buf != 0 {
		runtime.LockOSThread()
		pool := poolPush()
		releaseObj(b.buf)
		poolPop(pool)
		runtime.UnlockOSThread()
	}
	b.buf = 0
	b.ptr = nil
	b.capBytes = 0
	b.volatile = false
}

