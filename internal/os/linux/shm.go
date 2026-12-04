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

// shmSwapchain manages double-buffered wl_shm buffers for software rendering
// (PresentPixels / PresentDamage).
type shmSwapchain struct {
	slots [2]shmSlot
}

func newShmSwapchain() *shmSwapchain {
	s := &shmSwapchain{}
	s.slots[0].fd = -1
	s.slots[1].fd = -1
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
		// Both busy; reuse slot 0 rather than dropping the frame.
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
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wayland: ftruncate: %w", err)
	}
	mem, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wayland: mmap shm: %w", err)
	}

	pool := wl.marshal(shm, 0 /* WL_SHM_CREATE_POOL */, wl.ifaceShmPool, 1, 0,
		0, // new_id
		uint64(fd),
		int32Arg(int32(size)),
	)
	if pool == 0 {
		_ = unix.Munmap(mem)
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wayland: wl_shm_create_pool failed")
	}

	buf := wl.marshal(pool, 0 /* WL_SHM_POOL_CREATE_BUFFER */, wl.ifaceBuffer, 1, 0,
		0, // new_id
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
	slot, err := sc.acquire(wl, shm, width, height, opaque)
	if err != nil || slot == nil {
		return
	}
	rowBytes := width * 4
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
		wl.marshal(surface, 1 /* WL_SURFACE_ATTACH */, 0, surfVer, 0, uint64(slot.buffer), 0, 0)
		wl.marshal(surface, 10 /* WL_SURFACE_OFFSET */, 0, surfVer, 0, int32Arg(int32(offX)), int32Arg(int32(offY)))
	} else {
		wl.marshal(surface, 1 /* WL_SURFACE_ATTACH */, 0, surfVer, 0,
			uint64(slot.buffer), int32Arg(int32(offX)), int32Arg(int32(offY)),
		)
	}
	damageOp := uint32(9) // WL_SURFACE_DAMAGE_BUFFER (wl_surface v4+)
	if surfVer < 4 {
		damageOp = 2 // WL_SURFACE_DAMAGE
	}
	if len(damage) == 0 {
		wl.marshal(surface, damageOp, 0, surfVer, 0,
			0, 0, int32Arg(int32(width)), int32Arg(int32(height)),
		)
	} else {
		for _, r := range damage {
			if r.Empty() {
				continue
			}
			wl.marshal(surface, damageOp, 0, surfVer, 0,
				int32Arg(int32(r.Min.X)),
				int32Arg(int32(r.Min.Y)),
				int32Arg(int32(r.Dx())),
				int32Arg(int32(r.Dy())),
			)
		}
	}
	wl.marshal(surface, 6 /* WL_SURFACE_COMMIT */, 0, surfVer, 0)
}
