package overlay

import (
	"time"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TooltipGroup provides a shared HoverDelayGroup through ui.Context so sibling
// tooltips coordinate warmup and instant handoff across triggers.
var TooltipGroup = ui.NewContext[*focus.HoverDelayGroup](nil)

// ProvideTooltipGroup creates and retains a HoverDelayGroup for all Tooltip
// descendants within body.
func ProvideTooltipGroup(c *ui.Ctx, opts focus.HoverDelayOpts, body func()) {
	if body == nil {
		return
	}
	grp := ui.Use(c, func() *focus.HoverDelayGroup {
		return focus.NewHoverDelayGroup(opts)
	})
	ui.Provide(c, TooltipGroup, grp, body)
}

// TooltipOpts configures a headless Tooltip overlay.
type TooltipOpts struct {
	Group       *focus.HoverDelayGroup
	OpenDelay   *time.Duration
	CloseDelay  time.Duration
	Interactive bool
	BridgeGrace time.Duration
	ZOrder      int32
	Anchor      ui.AnchorOpts
	Disabled    bool
	Label       string
	Description string
	TestID      string
	Transition  ui.TransitionSpec
}

type tooltipSlot struct {
	open         *ui.State[bool]
	wantOpen     *ui.State[bool]
	pendingOpen  *ui.State[bool]
	pendingClose *ui.State[bool]
	openDelay    time.Duration
	closeDelay   time.Duration
	lastTS       time.Duration
	groupID      uint64
	groupBound   *focus.HoverDelayGroup
	trigHover    bool
	tipHover     bool
	hoverWant    bool
	focusWant    bool
}

func (s *tooltipSlot) Dispose() {
	if s.groupBound != nil && s.groupID != 0 {
		s.groupBound.Deactivate(s.groupID, s.lastTS)
		s.groupID = 0
		s.groupBound = nil
	}
}

// Tooltip attaches virtual-clock hover and keyboard-focus tooltip behavior to
// a trigger handle and renders content inside a pass-through, anchored portal
// with RoleTooltip and DescribedBy linkage. It returns the trigger handle
// (style it inside renderTrigger).
func Tooltip(
	c *ui.Ctx,
	renderTrigger func(c *ui.Ctx, h ui.Handle),
	renderTip func(c *ui.Ctx, h ui.Handle, st OverlayState),
	opts ...TooltipOpts,
) ui.Handle {
	var o TooltipOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return attachTooltipCore(c, ui.Handle{}, func(c *ui.Ctx, trigRef *ui.Ref) ui.Handle {
		trigH := ui.Box(c).
			Ref(trigRef).
			Focusable().
			Disabled(o.Disabled)
		if renderTrigger != nil {
			renderTrigger(c, trigH)
		}
		return trigH
	}, renderTip, o, true)
}

// AttachTooltip attaches virtual-clock hover and keyboard-focus tooltip behavior
// to an already-created trigger handle el and renders content inside a
// pass-through, anchored portal with RoleTooltip and DescribedBy linkage.
func AttachTooltip(
	c *ui.Ctx,
	el ui.Handle,
	renderTip func(c *ui.Ctx, h ui.Handle, st OverlayState),
	opts ...TooltipOpts,
) ui.Handle {
	if c == nil || el.Key() == 0 {
		return el
	}
	var o TooltipOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return attachTooltipCore(c, el, nil, renderTip, o, false)
}

func attachTooltipCore(
	c *ui.Ctx,
	existing ui.Handle,
	buildTrigger func(c *ui.Ctx, trigRef *ui.Ref) ui.Handle,
	renderTip func(c *ui.Ctx, h ui.Handle, st OverlayState),
	o TooltipOpts,
	ownsTrigger bool,
) ui.Handle {
	anchor := o.Anchor
	if anchor == (ui.AnchorOpts{}) {
		anchor = ui.AnchorOpts{
			Side:   ui.AnchorBottom,
			Align:  ui.AnchorCenter,
			Offset: 6,
			Margin: 6,
		}
	}

	out := existing
	ui.Boundary(c, func(c *ui.Ctx) {
		grp := o.Group
		if grp == nil {
			grp = ui.Read(c, TooltipGroup)
		}

		slot := ui.Use(c, func() *tooltipSlot {
			return &tooltipSlot{
				open:         ui.NewState(false),
				wantOpen:     ui.NewState(false),
				pendingOpen:  ui.NewState(false),
				pendingClose: ui.NewState(false),
			}
		})
		trigRef := ui.UseRef(c)
		tipRef := ui.UseRef(c)
		if slot.groupBound != grp {
			if slot.groupBound != nil && slot.groupID != 0 {
				slot.groupBound.Deactivate(slot.groupID, slot.lastTS)
			}
			slot.groupBound = grp
			if grp != nil {
				slot.groupID = grp.AllocID()
			} else {
				slot.groupID = 0
			}
		}

		openDelay := 400 * time.Millisecond
		if o.OpenDelay != nil {
			openDelay = *o.OpenDelay
		} else if grp != nil {
			openDelay = grp.OpenDelay()
		}
		closeDelay := o.CloseDelay
		if closeDelay == 0 && grp != nil {
			closeDelay = grp.CloseDelay()
		}
		bridgeGrace := o.BridgeGrace
		if o.Interactive && bridgeGrace <= 0 {
			bridgeGrace = 100 * time.Millisecond
		}
		leaveDelay := closeDelay
		if o.Interactive && leaveDelay < bridgeGrace {
			leaveDelay = bridgeGrace
		}

		isOpen := slot.open.Get(c)
		wantOpen := slot.wantOpen.Get(c)
		pendingOpen := slot.pendingOpen.Get(c)
		pendingClose := slot.pendingClose.Get(c)

		if grp != nil {
			activeID := grp.ActiveID(c)
			if isOpen && activeID != 0 && activeID != slot.groupID {
				slot.trigHover = false
				slot.tipHover = false
				slot.hoverWant = false
				slot.focusWant = false
				slot.wantOpen.Set(false)
				slot.pendingOpen.Set(false)
				slot.pendingClose.Set(false)
				slot.open.Set(false)
				isOpen = false
			}
		}

		if o.Disabled {
			slot.trigHover = false
			slot.tipHover = false
			slot.hoverWant = false
			slot.focusWant = false
			if isOpen {
				slot.open.Set(false)
				isOpen = false
				if grp != nil {
					grp.Deactivate(slot.groupID, slot.lastTS)
				}
			}
			slot.wantOpen.Set(false)
			slot.pendingOpen.Set(false)
			slot.pendingClose.Set(false)
			wantOpen = false
			pendingOpen = false
			pendingClose = false
		}

		closeImmediate := func(ts time.Duration) {
			slot.trigHover = false
			slot.tipHover = false
			slot.hoverWant = false
			slot.focusWant = false
			slot.wantOpen.Set(false)
			slot.pendingOpen.Set(false)
			slot.pendingClose.Set(false)
			if slot.open.Peek() {
				slot.open.Set(false)
				if grp != nil {
					grp.Deactivate(slot.groupID, ts)
				}
			}
		}

		showImmediate := func() {
			slot.pendingOpen.Set(false)
			slot.pendingClose.Set(false)
			if grp != nil {
				grp.Activate(slot.groupID)
			}
			slot.open.Set(true)
		}

		scheduleLeave := func(ts time.Duration) {
			slot.hoverWant = slot.trigHover || (o.Interactive && slot.tipHover)
			if slot.hoverWant || slot.focusWant {
				return
			}
			slot.wantOpen.Set(false)
			slot.pendingOpen.Set(false)
			if !slot.open.Peek() {
				return
			}
			if leaveDelay <= 0 {
				closeImmediate(ts)
			} else {
				slot.closeDelay = leaveDelay
				slot.pendingClose.Set(true)
			}
		}

		onHoverChange := func(entered bool, ev *ui.InputEvent) {
			var ts time.Duration
			if ev != nil {
				ts = ev.Timestamp
			}
			slot.lastTS = ts
			if o.Disabled {
				return
			}
			if entered {
				slot.trigHover = true
				slot.hoverWant = true
				slot.pendingClose.Set(false)
				slot.wantOpen.Set(true)
				if slot.open.Peek() {
					return
				}
				delay := openDelay
				if grp != nil && grp.IsWarm(ts) {
					delay = 0
				}
				if delay <= 0 {
					showImmediate()
				} else {
					slot.openDelay = delay
					slot.pendingOpen.Set(true)
				}
				return
			}

			slot.trigHover = false
			scheduleLeave(ts)
		}

		onTipHover := func(entered bool, ev *ui.InputEvent) {
			var ts time.Duration
			if ev != nil {
				ts = ev.Timestamp
			}
			slot.lastTS = ts
			if !o.Interactive || o.Disabled {
				return
			}
			if entered {
				slot.tipHover = true
				slot.hoverWant = true
				slot.pendingClose.Set(false)
				slot.wantOpen.Set(true)
				return
			}
			slot.tipHover = false
			scheduleLeave(ts)
		}

		ui.Key(c, "open-timer", func() {
			ui.After(c, pendingOpen && !isOpen && wantOpen && !o.Disabled, slot.openDelay, func() {
				slot.pendingOpen.Set(false)
				if slot.wantOpen.Peek() && !o.Disabled {
					if grp != nil {
						grp.Activate(slot.groupID)
					}
					slot.open.Set(true)
				}
			})
		})

		closeTimerDelay := slot.closeDelay
		if closeTimerDelay <= 0 {
			closeTimerDelay = leaveDelay
		}
		ui.Key(c, "close-timer", func() {
			ui.After(c, pendingClose && isOpen && !wantOpen, closeTimerDelay, func() {
				slot.pendingClose.Set(false)
				if !slot.wantOpen.Peek() && slot.open.Peek() {
					slot.open.Set(false)
					if grp != nil {
						ts := slot.lastTS
						if ts > 0 {
							ts += closeTimerDelay
						}
						grp.Deactivate(slot.groupID, ts)
					}
				}
			})
		})

		trigH := existing
		if ownsTrigger {
			trigH = buildTrigger(c, trigRef)
		} else {
			trigH = trigH.Ref(trigRef)
		}
		trigH = trigH.
			Input(ui.Input{
				OnPointerHover: onHoverChange,
				OnPointerDown: func(ev *ui.InputEvent) {
					slot.lastTS = ev.Timestamp
					closeImmediate(ev.Timestamp)
				},
				OnKeyDown: func(ev *ui.InputEvent) {
					if ev.Key == input.KeyEscape && (slot.open.Peek() || slot.pendingOpen.Peek()) {
						slot.lastTS = ev.Timestamp
						closeImmediate(ev.Timestamp)
						ev.StopPropagation()
					}
				},
			}).
			OnFocus(func(visible bool) {
				if o.Disabled || !visible {
					return
				}
				slot.focusWant = true
				slot.wantOpen.Set(true)
				showImmediate()
			}).
			OnBlur(func() {
				slot.focusWant = false
				if slot.hoverWant {
					return
				}
				closeImmediate(slot.lastTS)
			})

		if isOpen && !o.Disabled {
			trigH = trigH.AddDescribedBy(tipRef)
		}
		out = trigH

		zOrder := o.ZOrder
		if zOrder == 0 {
			zOrder = 20000
		}
		shown := isOpen && !o.Disabled
		runOverlayTransition(c, shown, o.Transition, func(c *ui.Ctx, st OverlayState) {
			portal := ui.Portal(c, ui.PortalOpts{
				ZOrder:          zOrder,
				ModalExempt:     true,
				DismissOnEscape: true,
				AnchorRef:       trigRef,
				Anchor:          anchor,
				OnDismiss: func(ui.DismissReason) {
					closeImmediate(slot.lastTS)
				},
			}).
				Ref(tipRef).
				Access(ui.Access{
					Role:        input.RoleTooltip,
					Label:       o.Label,
					Description: o.Description,
				})
			if o.Interactive {
				portal = portal.Input(ui.Input{
					OnPointerHover: onTipHover,
				})
			} else {
				portal = portal.PassThrough()
			}
			if renderTip != nil {
				renderTip(c, portal, st)
			}
		})
	})
	return out
}
