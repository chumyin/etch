package gpu

import (
	"errors"
	"image"
	"time"

	"github.com/ekesti/etch/gfx/scene"
)

var driverMonoOrigin = time.Now()

func driverMonoNowNS() int64 { return time.Since(driverMonoOrigin).Nanoseconds() }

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

// Ready reports whether the bound Renderer can acquire a swapchain target for
// the next frame without blocking the main thread, arming wake if deferred.
func (d *SurfaceDriver) Ready(wake func()) bool {
	if d == nil || d.renderer == nil {
		return true
	}
	if fw, ok := d.renderer.(FrameWaiter); ok {
		return fw.Ready(wake)
	}
	return true
}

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
func (d *SurfaceDriver) SetResidency(tier ResidencyTier) {
	if d.renderer != nil {
		d.renderer.SetResidency(tier)
	}
}

// SetMotionActive hints whether continuous animation or gesture motion is
// expected so the renderer can avoid idle swapchain prefetch work.
func (d *SurfaceDriver) SetMotionActive(active bool) {
	if d == nil || d.renderer == nil {
		return
	}
	if mh, ok := d.renderer.(MotionHint); ok {
		mh.SetMotionActive(active)
	}
}

// Frame queries buffer age, compiles sc for viewport at scale, renders, and presents.
// Transient ErrFrameSkipped stops before Present without triggering recovery.
// ErrDeviceLost rebuilds the Renderer via factory and retries once cleanly.
func (d *SurfaceDriver) Frame(viewport image.Rectangle, scale float32) (FrameStats, error) {
	return d.FrameWithTiming(viewport, scale, false)
}

// FrameWithTiming performs Frame and, when timing is true, measures Scene.Compile
// and Renderer.Present durations into FrameStats.CompileNS and FrameStats.PresentNS
// without touching the monotonic clock when timing is false.
func (d *SurfaceDriver) FrameWithTiming(viewport image.Rectangle, scale float32, timing bool) (FrameStats, error) {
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

	var tCompile int64
	if timing {
		tCompile = driverMonoNowNS()
	}
	plan := d.scene.Compile(viewport, scale, age)
	var compileNS int64
	if timing {
		compileNS = max(driverMonoNowNS()-tCompile, 0)
	}

	stats, err := d.renderer.Render(plan, d.res)
	stats.CompileNS += compileNS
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
			if timing {
				tCompile = driverMonoNowNS()
			}
			plan = d.scene.Compile(viewport, scale, 0)
			if timing {
				compileNS += max(driverMonoNowNS()-tCompile, 0)
			}
			stats, err = d.renderer.Render(plan, d.res)
			stats.CompileNS += compileNS
			if err != nil {
				return stats, err
			}
			return d.presentWithTiming(stats, timing)
		}
		return stats, err
	}
	stats, perr := d.presentWithTiming(stats, timing)
	if perr != nil {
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
			if timing {
				tCompile = driverMonoNowNS()
			}
			plan = d.scene.Compile(viewport, scale, 0)
			if timing {
				compileNS += max(driverMonoNowNS()-tCompile, 0)
			}
			stats, err = d.renderer.Render(plan, d.res)
			stats.CompileNS += compileNS
			if err != nil {
				return stats, err
			}
			return d.presentWithTiming(stats, timing)
		}
		return stats, perr
	}
	return stats, nil
}

func (d *SurfaceDriver) presentWithTiming(stats FrameStats, timing bool) (FrameStats, error) {
	if !timing {
		return stats, d.renderer.Present()
	}
	t0 := driverMonoNowNS()
	err := d.renderer.Present()
	stats.PresentNS = max(driverMonoNowNS()-t0, 0)
	return stats, err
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
