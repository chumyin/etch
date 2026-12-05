//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"fmt"
	"image"

	"golang.org/x/sys/unix"
)

const (
	wlShmFormatARGB8888 = 0 // premultiplied BGRA in memory on little-endian
	wlShmFormatXRGB8888 = 1
)

type shmSlot struct {
	fd     int
	mem    []byte
	pool   uintptr
	buffer uintptr
	width  int
	height int
	stride int
	format uint32
	busy   bool
}

func (s *shmSlot) destroy(wl *wlLib) {
	if s.buffer != 0 {
		wl.marshalDestroy(s.buffer, 0 /* WL_BUFFER_DESTROY */)
		s.buffer = 0
	}
	if s.pool != 0 {
		wl.marshalDestroy(s.pool, 1 /* WL_SHM_POOL_DESTROY */)
		s.pool = 0
	}
	if s.mem != nil {
		_ = unix.Munmap(s.mem)
		s.mem = nil
	}
	if s.fd >= 0 {
		_ = unix.Close(s.fd)
		s.fd = -1
	}
	s.width, s.height, s.stride, s.busy = 0, 0, 0, false
}

// shmSwapchain manages up to 4 lazily allocated wl_shm buffers for software
// rendering (PresentPixels / PresentDamage) so bursts of immediate frames do
// not overwrite an in-flight compositor buffer.
type shmSwapchain struct {
	slots [4]shmSlot
}

func newShmSwapchain() *shmSwapchain {
	s := &shmSwapchain{}
	for i := range s.slots {
		s.slots[i].fd = -1
	}
	return s
}

func (sc *shmSwapchain) destroy(wl *wlLib) {
	if sc == nil {
		return
	}
	for i := range sc.slots {
		sc.slots[i].destroy(wl)
	}
}

func (sc *shmSwapchain) acquire(wl *wlLib, shm uintptr, width, height int, opaque bool) (*shmSlot, error) {
	if shm == 0 || width <= 0 || height <= 0 {
		return nil, fmt.Errorf("wayland: invalid shm parameters %dx%d", width, height)
	}
	var slot *shmSlot
	for i := range sc.slots {
		if !sc.slots[i].busy {
			slot = &sc.slots[i]
			break
		}
	}
	if slot == nil {
		// All slots busy; reuse slot 0 rather than dropping the frame.
		slot = &sc.slots[0]
	}

	stride := width * 4
	size := stride * height
	format := uint32(wlShmFormatARGB8888)
	if opaque {
		format = wlShmFormatXRGB8888
	}
	if slot.buffer != 0 && slot.width == width && slot.height == height && slot.format == format && len(slot.mem) >= size {
		return slot, nil
	}

	slot.destroy(wl)

	fd, err := unix.MemfdCreate("etch-shm", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("wayland: memfd_create: %w", err)
	}
	for {
		err = unix.Ftruncate(fd, int64(size))
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wayland: ftruncate: %w", err)
	}
	mem, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wayland: mmap shm: %w", err)
	}

	pool := wl.create(shm, 0 /* WL_SHM_CREATE_POOL */, wl.ifaceShmPool,
		uint64(fd),
		int32Arg(int32(size)),
	)
	if pool == 0 {
		_ = unix.Munmap(mem)
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wayland: wl_shm_create_pool failed")
	}

	buf := wl.create(pool, 0 /* WL_SHM_POOL_CREATE_BUFFER */, wl.ifaceBuffer,
		0, // offset
		int32Arg(int32(width)),
		int32Arg(int32(height)),
		int32Arg(int32(stride)),
		uint64(format),
	)
	if buf == 0 {
		wl.marshalDestroy(pool, 1)
		_ = unix.Munmap(mem)
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wayland: wl_shm_pool_create_buffer failed")
	}

	slot.fd = fd
	slot.mem = mem
	slot.pool = pool
	slot.buffer = buf
	slot.width = width
	slot.height = height
	slot.stride = stride
	slot.format = format
	slot.busy = false

	captured := slot
	wl.listen(buf, func(opcode uint32, _ []uint64) {
		if opcode == 0 { // wl_buffer.release
			captured.busy = false
		}
	})
	return slot, nil
}

func (sc *shmSwapchain) present(
	wl *wlLib,
	shm, surface uintptr,
	pix []byte,
	stride, width, height int,
	opaque bool,
	damage []image.Rectangle,
) {
	sc.presentOffset(wl, shm, surface, pix, stride, width, height, 0, 0, opaque, damage)
}

func (sc *shmSwapchain) presentOffset(
	wl *wlLib,
	shm, surface uintptr,
	pix []byte,
	stride, width, height, offX, offY int,
	opaque bool,
	damage []image.Rectangle,
) {
	rowBytes := width * 4
	if stride < rowBytes {
		return
	}
	slot, err := sc.acquire(wl, shm, width, height, opaque)
	if err != nil || slot == nil {
		return
	}
	if stride == rowBytes && len(pix) >= rowBytes*height {
		copy(slot.mem[:rowBytes*height], pix[:rowBytes*height])
	} else {
		for y := range height {
			srcOff := y * stride
			dstOff := y * slot.stride
			if srcOff+rowBytes > len(pix) || dstOff+rowBytes > len(slot.mem) {
				break
			}
			copy(slot.mem[dstOff:dstOff+rowBytes], pix[srcOff:srcOff+rowBytes])
		}
	}

	slot.busy = true
	surfVer := wl.proxyGetVersion(surface)
	if (offX != 0 || offY != 0) && surfVer >= 5 {
		wl.call(surface, 1 /* WL_SURFACE_ATTACH */, uint64(slot.buffer), 0, 0)
		wl.call(surface, 10 /* WL_SURFACE_OFFSET */, int32Arg(int32(offX)), int32Arg(int32(offY)))
	} else {
		wl.call(surface, 1 /* WL_SURFACE_ATTACH */, uint64(slot.buffer), int32Arg(int32(offX)), int32Arg(int32(offY)))
	}
	damageOp := uint32(9) // WL_SURFACE_DAMAGE_BUFFER (wl_surface v4+)
	if surfVer < 4 {
		damageOp = 2 // WL_SURFACE_DAMAGE
	}
	if len(damage) == 0 {
		wl.call(surface, damageOp, 0, 0, int32Arg(int32(width)), int32Arg(int32(height)))
	} else {
		for _, r := range damage {
			if r.Empty() {
				continue
			}
			wl.call(surface, damageOp,
				int32Arg(int32(r.Min.X)),
				int32Arg(int32(r.Min.Y)),
				int32Arg(int32(r.Dx())),
				int32Arg(int32(r.Dy())),
			)
		}
	}
	wl.commit(surface)
}
