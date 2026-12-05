package overlay

import (
	"time"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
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
	Group      *focus.HoverDelayGroup
	OpenDelay  *time.Duration
	CloseDelay time.Duration
	Anchor     ui.AnchorOpts
	Transition motion.TransitionSpec
	Disabled   bool
	Label      string
}

type tooltipSlot struct {
	open         *ui.State[bool]
	wantOpen     *ui.State[bool]
	pendingOpen  *ui.State[bool]
	pendingClose *ui.State[bool]
	openDelay    time.Duration
	lastTS       time.Duration
	groupID      uint64
	groupBound   *focus.HoverDelayGroup
	describedBuf []ui.NodeKey
	hoverWant    bool
	focusWant    bool
}

// Tooltip attaches virtual-clock hover and keyboard-focus tooltip behavior to
// a trigger handle and renders content inside a pass-through, anchored portal
// with RoleTooltip and DescribedBy linkage.
func Tooltip(
	c *ui.Ctx,
	renderTrigger func(c *ui.Ctx, h ui.Handle),
	renderContent func(c *ui.Ctx, st ui.PresenceState),
	opts ...TooltipOpts,
) {
	var o TooltipOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	anchor := o.Anchor
	if anchor == (ui.AnchorOpts{}) {
		anchor = ui.AnchorOpts{
			Side:   ui.AnchorBottom,
			Align:  ui.AnchorCenter,
			Offset: 6,
			Margin: 6,
		}
	}

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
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
				describedBuf: make([]ui.NodeKey, 1),
			}
		})
		if grp != nil && slot.groupBound != grp {
			slot.groupBound = grp
			slot.groupID = grp.AllocID()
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

		isOpen := slot.open.Get(c)
		wantOpen := slot.wantOpen.Get(c)
		pendingOpen := slot.pendingOpen.Get(c)
		pendingClose := slot.pendingClose.Get(c)

		if grp != nil {
			activeID := grp.ActiveID(c)
			if isOpen && activeID != 0 && activeID != slot.groupID {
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

			slot.hoverWant = false
			if slot.focusWant {
				return
			}
			slot.wantOpen.Set(false)
			slot.pendingOpen.Set(false)
			if !slot.open.Peek() {
				return
			}
			if closeDelay <= 0 {
				closeImmediate(ts)
			} else {
				slot.pendingClose.Set(true)
			}
		}

		ui.After(c.KeyStr("open-timer"), pendingOpen && !isOpen && wantOpen && !o.Disabled, slot.openDelay, func() {
			slot.pendingOpen.Set(false)
			if slot.wantOpen.Peek() && !o.Disabled {
				if grp != nil {
					grp.Activate(slot.groupID)
				}
				slot.open.Set(true)
			}
		})

		ui.After(c.KeyStr("close-timer"), pendingClose && isOpen && !wantOpen, closeDelay, func() {
			slot.pendingClose.Set(false)
			if !slot.wantOpen.Peek() && slot.open.Peek() {
				slot.open.Set(false)
				if grp != nil {
					ts := slot.lastTS
					if ts > 0 {
						ts += closeDelay
					}
					grp.Deactivate(slot.groupID, ts)
				}
			}
		})

		trigKey := c.KeyStrID("trigger")
		trigH := ui.Box(c.KeyStr("trigger")).
			Focusable().
			Disabled(o.Disabled).
			Access(ui.Access{
				Role:        input.RoleButton,
				DescribedBy: slot.describedBuf,
			}).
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

		if renderTrigger != nil {
			renderTrigger(c, trigH)
		}

		if !isOpen || o.Disabled {
			slot.describedBuf[0] = 0
		}

		ui.PresenceWhen(c, isOpen && !o.Disabled, true, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
			p := ui.Portal(c.KeyStr("tooltip"), ui.PortalOpts{
				ZOrder:    900,
				AnchorKey: trigKey,
				Anchor:    anchor,
			}).
				PassThrough().
				Access(ui.Access{
					Role:  input.RoleTooltip,
					Label: o.Label,
				})

			if !st.Exiting && isOpen && !o.Disabled {
				slot.describedBuf[0] = p.Key()
			} else {
				slot.describedBuf[0] = 0
			}

			if renderContent != nil {
				p.Body(func() {
					renderContent(c, st)
				})
			}
		})
	})
}
