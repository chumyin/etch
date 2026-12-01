package gpu

import (
	"errors"
	"image"

	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

// RendererFactory recreates a Renderer for device-loss recovery after ErrDeviceLost.
type RendererFactory func(width, height int, scale float32) (Renderer, error)

// SurfaceDriver coordinates scene compilation, buffer-age queries, resize,
// residency forwarding, and automatic device-loss recovery for one surface.
type SurfaceDriver struct {
	scene    *scene.Scene
	res      Resources
	renderer Renderer
	factory  RendererFactory

	width  int
	height int
	scale  float32
}

// NewSurfaceDriver binds sc, res, r, and an optional recovery factory into one driver.
func NewSurfaceDriver(sc *scene.Scene, res Resources, r Renderer, factory RendererFactory) *SurfaceDriver {
	return &SurfaceDriver{
		scene:    sc,
		res:      res,
		renderer: r,
		factory:  factory,
	}
}

// Scene returns the bound retained scene.
func (d *SurfaceDriver) Scene() *scene.Scene { return d.scene }

// Renderer returns the currently active GPU or software Renderer.
func (d *SurfaceDriver) Renderer() Renderer { return d.renderer }

// Resize updates surface bounds/scale, resetting swapchain damage history cleanly.
func (d *SurfaceDriver) Resize(width, height int, scale float32) error {
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale > 0 {
		d.scale = scale
	}
	d.width = width
	d.height = height
	if d.scene != nil {
		d.scene.ResetSwapchainHistory()
	}
	if d.renderer == nil {
		return nil
	}
	err := d.renderer.Resize(width, height, d.scale)
	if errors.Is(err, ErrDeviceLost) {
		return d.recoverDeviceLost(width, height, d.scale)
	}
	return err
}

// SetResidency forwards OS residency tier changes to the active Renderer.
func (d *SurfaceDriver) SetResidency(tier platform.ResidencyTier) {
	if d.renderer != nil {
		d.renderer.SetResidency(tier)
	}
}

// Frame queries buffer age, compiles sc for viewport at scale, renders, and presents.
// Transient ErrFrameSkipped stops before Present without triggering recovery.
// ErrDeviceLost rebuilds the Renderer via factory and retries once cleanly.
func (d *SurfaceDriver) Frame(viewport image.Rectangle, scale float32) (FrameStats, error) {
	if viewport.Dx() > 0 && viewport.Dy() > 0 {
		d.width = viewport.Dx()
		d.height = viewport.Dy()
	}
	if scale > 0 {
		d.scale = scale
	}
	if d.renderer == nil {
		if rerr := d.recoverDeviceLost(d.width, d.height, d.scale); rerr != nil {
			return FrameStats{}, rerr
		}
	}
	age := d.renderer.BufferAge()
	plan := d.scene.Compile(viewport, scale, age)
	stats, err := d.renderer.Render(plan, d.res)
	if err != nil {
		if errors.Is(err, ErrFrameSkipped) {
			if d.scene != nil {
				d.scene.ResetSwapchainHistory()
			}
			return stats, err
		}
		if errors.Is(err, ErrDeviceLost) {
			if rerr := d.recoverDeviceLost(d.width, d.height, d.scale); rerr != nil {
				return stats, rerr
			}
			plan = d.scene.Compile(viewport, scale, 0)
			stats, err = d.renderer.Render(plan, d.res)
			if err != nil {
				return stats, err
			}
			return stats, d.renderer.Present()
		}
		return stats, err
	}
	if perr := d.renderer.Present(); perr != nil {
		if errors.Is(perr, ErrFrameSkipped) {
			if d.scene != nil {
				d.scene.ResetSwapchainHistory()
			}
			return stats, perr
		}
		if errors.Is(perr, ErrDeviceLost) {
			if rerr := d.recoverDeviceLost(d.width, d.height, d.scale); rerr != nil {
				return stats, rerr
			}
			plan = d.scene.Compile(viewport, scale, 0)
			stats, err = d.renderer.Render(plan, d.res)
			if err != nil {
				return stats, err
			}
			return stats, d.renderer.Present()
		}
		return stats, perr
	}
	return stats, nil
}

// Renew recreates the bound Renderer via factory after native handle replacement
// (e.g. platform.SurfaceRenew) and resets swapchain damage history.
func (d *SurfaceDriver) Renew() error {
	if d == nil {
		return nil
	}
	return d.recoverDeviceLost(d.width, d.height, d.scale)
}

func (d *SurfaceDriver) recoverDeviceLost(width, height int, scale float32) error {
	if d.renderer != nil {
		d.renderer.Destroy()
		d.renderer = nil
	}
	if d.factory == nil {
		return ErrDeviceLost
	}
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale <= 0 {
		scale = 1
	}
	next, err := d.factory(width, height, scale)
	if err != nil {
		return err
	}
	d.renderer = next
	if d.scene != nil {
		d.scene.ResetSwapchainHistory()
	}
	return nil
}

// Destroy releases the bound Renderer.
func (d *SurfaceDriver) Destroy() {
	if d.renderer != nil {
		d.renderer.Destroy()
		d.renderer = nil
	}
}
