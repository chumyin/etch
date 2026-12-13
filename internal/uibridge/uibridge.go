// Package uibridge connects package ui with internal packages (ui/uitest,
// internal/offscreen, internal/devhost) without exposing internal/rt or
// internal/rt/probe/ctl types on ui's public API surface.
package uibridge

import (
	"time"

	igpu "github.com/ekesti/etch/internal/gfx/gpu"
	osinput "github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

// Hooks registered by package ui at init time (mirroring internal/os/host).
var (
	// NewView creates a *ui.View bound to surf. root must be func(*ui.Ctx);
	// opts may be nil, ui.ViewOptions, or *ui.ViewOptions.
	NewView func(surf *rt.Surface, root any, opts any) any

	// NewHeadlessView creates a *ui.View bound to a headless GPU/software renderer.
	NewHeadlessView func(r igpu.Renderer, w, h, scale float32, root any, opts any) any

	// Surface returns the underlying *rt.Surface for a *ui.View.
	Surface func(view any) *rt.Surface

	// CtxSurface returns the underlying *rt.Surface for a *ui.Ctx.
	CtxSurface func(ctx any) *rt.Surface

	// CanvasEncoder returns the underlying *rt.Encoder for a *ui.Canvas.
	CanvasEncoder func(canvas any) *rt.Encoder

	// AnchorSurface returns the underlying *rt.Surface for a *ui.NodeAnchor.
	AnchorSurface func(anchor any) *rt.Surface

	// DispatchEvent dispatches an internal OS SurfaceEvent to a *ui.View.
	DispatchEvent func(view any, ev osinput.SurfaceEvent) osinput.EventOutcome

	// ExportLayer attaches an internal export layer tag to a ui.Handle.
	ExportLayer func(handle any, id uint16, exportOnly bool)

	// StepFrame drives one synchronous L2+L1 frame tick on a *ui.View.
	StepFrame func(view any, dt, now time.Duration) (bool, error)

	// RebuildFrame runs a synchronous L2 build/layout/emit pass on a *ui.View.
	RebuildFrame func(view any)

	// MeasureFitContent measures intrinsic content bounds on a *ui.View.
	MeasureFitContent func(view any, maxW, maxH float32) (w, h float32)

	// DevView ctl adapters.
	AuditLayout      func(view any) ctl.AuditLayoutResult
	AuditIdle        func(view any) ctl.AuditIdleResult
	TasksSnapshot    func(view any, limit int) ctl.TasksResult
	SetNodeOverride  func(view any, id uint32, patch ctl.NodeOverridePatch) error
	FocusState       func(view any) ctl.FocusStateResult
	WarningsSnapshot func(view any) ctl.DevWarningsResult
)
