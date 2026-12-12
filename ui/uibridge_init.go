package ui

import (
	igpu "github.com/ekesti/etch/internal/gfx/gpu"
	osinput "github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
)

func init() {
	uibridge.DispatchEvent = func(view any, ev osinput.SurfaceEvent) osinput.EventOutcome {
		if v, ok := view.(*View); ok && v != nil {
			return v.dispatchEvent(ev)
		}
		return osinput.OutcomeIgnored
	}
	uibridge.NewView = func(surf *rt.Surface, root any, opts any) any {
		var rootFn func(*Ctx)
		if fn, ok := root.(func(*Ctx)); ok {
			rootFn = fn
		}
		var o ViewOptions
		switch v := opts.(type) {
		case ViewOptions:
			o = v
		case *ViewOptions:
			if v != nil {
				o = *v
			}
		}
		return newView(surf, rootFn, o)
	}
	uibridge.NewHeadlessView = func(r igpu.Renderer, w, h, scale float32, root any, opts any) any {
		var rootFn func(*Ctx)
		if fn, ok := root.(func(*Ctx)); ok {
			rootFn = fn
		}
		var o ViewOptions
		switch v := opts.(type) {
		case ViewOptions:
			o = v
		case *ViewOptions:
			if v != nil {
				o = *v
			}
		}
		return newHeadlessView(r, w, h, scale, rootFn, o)
	}
	uibridge.Surface = func(view any) *rt.Surface {
		if v, ok := view.(*View); ok && v != nil {
			return v.surf
		}
		return nil
	}
	uibridge.CtxSurface = func(ctx any) *rt.Surface {
		if c, ok := ctx.(*Ctx); ok && c != nil && c.v != nil {
			return c.v.surf
		}
		return nil
	}
	uibridge.CanvasEncoder = func(canvas any) *rt.Encoder {
		if cv, ok := canvas.(*Canvas); ok && cv != nil {
			return cv.enc
		}
		return nil
	}
	uibridge.AnchorSurface = func(anchor any) *rt.Surface {
		if a, ok := anchor.(*NodeAnchor); ok && a != nil {
			return a.surface
		}
		return nil
	}
	uibridge.AuditLayout = func(view any) ctl.AuditLayoutResult {
		if v, ok := view.(*View); ok && v != nil {
			return v.Dev().auditLayout()
		}
		return ctl.AuditLayoutResult{}
	}
	uibridge.AuditIdle = func(view any) ctl.AuditIdleResult {
		if v, ok := view.(*View); ok && v != nil {
			return v.Dev().auditIdle()
		}
		return ctl.AuditIdleResult{Idle: true}
	}
	uibridge.TasksSnapshot = func(view any, limit int) ctl.TasksResult {
		if v, ok := view.(*View); ok && v != nil {
			return v.Dev().tasksSnapshot(limit)
		}
		return ctl.TasksResult{}
	}
	uibridge.SetNodeOverride = func(view any, id uint32, patch ctl.NodeOverridePatch) error {
		if v, ok := view.(*View); ok && v != nil {
			return v.Dev().setNodeOverride(NodeID(id), patch)
		}
		return nil
	}
	uibridge.FocusState = func(view any) ctl.FocusStateResult {
		if v, ok := view.(*View); ok && v != nil {
			return v.Dev().focusState()
		}
		return ctl.FocusStateResult{}
	}
	uibridge.WarningsSnapshot = func(view any) ctl.DevWarningsResult {
		if v, ok := view.(*View); ok && v != nil {
			return v.Dev().warningsSnapshot()
		}
		return ctl.DevWarningsResult{}
	}
}
