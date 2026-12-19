package overlay

import (
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

const (
	defaultHoverCardOpenDelay  = 300 * time.Millisecond
	defaultHoverCardCloseDelay = 200 * time.Millisecond
)

// HoverCardOpts configures a headless interactive HoverCard overlay anchored to
// its trigger. Unlike Tooltip (non-interactive, PassThrough, ModalExempt),
// HoverCard stays interactive and non-modal-exempt so links and buttons inside
// the card can be hovered and clicked. Unlike Popover, HoverCard opens on
// pointer hover (with optional OpenOnFocus) after OpenDelay and stays open
// while the pointer bridges between the trigger and the card.
type HoverCardOpts struct {
	OpenDelay         time.Duration // defaults to 300ms unless > 0 or HasOpenDelay is true
	HasOpenDelay      bool          // set true to explicitly pass OpenDelay: 0 (instant open)
	CloseDelay        time.Duration // defaults to 200ms unless > 0 or HasCloseDelay is true
	HasCloseDelay     bool          // set true to explicitly pass CloseDelay: 0 (instant close)
	OpenOnFocus       bool
	NoDismissOnEscape bool
	ZOrder            int32
	Anchor            ui.AnchorOpts
	Disabled          bool
	Label             string
	Description       string
	TestID            string
	Transition        ui.TransitionSpec
	OnOpenChange      func(bool)
}

// HoverCardContent exposes the live overlay portal handle, transition lifecycle,
// trigger key, and programmatic Close callback to renderContent.
type HoverCardContent struct {
	Handle     ui.Handle
	State      OverlayState
	TriggerKey ui.NodeKey
	Close      func()
}

type hoverCardSlot struct {
	open         *ui.State[bool]
	wantOpen     *ui.State[bool]
	pendingOpen  *ui.State[bool]
	pendingClose *ui.State[bool]
	trigRef      *ui.Ref
	cardRef      *ui.Ref
	o            HoverCardOpts
	openDelay    time.Duration
	closeDelay   time.Duration
	trigHover    bool
	cardHover    bool
	hoverWant    bool
	focusWant    bool
	wasDisabled  bool
}

func useHoverCardSlot(c *ui.Ctx, o HoverCardOpts) *hoverCardSlot {
	slot := ui.Use(c, func() *hoverCardSlot {
		return &hoverCardSlot{
			open:         ui.NewState(false),
			wantOpen:     ui.NewState(false),
			pendingOpen:  ui.NewState(false),
			pendingClose: ui.NewState(false),
			trigRef:      ui.NewRef(),
			cardRef:      ui.NewRef(),
		}
	})
	openDelay := defaultHoverCardOpenDelay
	if o.OpenDelay > 0 || o.HasOpenDelay {
		openDelay = max(o.OpenDelay, 0)
	}
	closeDelay := defaultHoverCardCloseDelay
	if o.CloseDelay > 0 || o.HasCloseDelay {
		closeDelay = max(o.CloseDelay, 0)
	}
	slot.o = o
	slot.openDelay = openDelay
	slot.closeDelay = closeDelay
	return slot
}

func (s *hoverCardSlot) setOpen(v bool) {
	if s.open.Peek() == v {
		return
	}
	s.open.Set(v)
	if s.o.OnOpenChange != nil {
		s.o.OnOpenChange(v)
	}
}

func (s *hoverCardSlot) closeImmediate(restoreFocus bool) {
	wasInside := restoreFocus && s.cardRef.FocusWithin()
	s.trigHover = false
	s.cardHover = false
	s.hoverWant = false
	s.focusWant = false
	s.wantOpen.Set(false)
	s.pendingOpen.Set(false)
	s.pendingClose.Set(false)
	s.setOpen(false)
	if wasInside {
		s.trigRef.Focus()
	}
}

func (s *hoverCardSlot) showImmediate() {
	s.pendingOpen.Set(false)
	s.pendingClose.Set(false)
	s.setOpen(true)
}

func (s *hoverCardSlot) scheduleLeave() {
	s.hoverWant = s.trigHover || s.cardHover
	if s.hoverWant || s.focusWant {
		return
	}
	s.wantOpen.Set(false)
	s.pendingOpen.Set(false)
	if !s.open.Peek() {
		return
	}
	if s.closeDelay <= 0 {
		s.closeImmediate(false)
	} else {
		s.pendingClose.Set(true)
	}
}

func (s *hoverCardSlot) onTriggerHover(entered bool, _ *ui.InputEvent) {
	if s.o.Disabled {
		return
	}
	if entered {
		s.trigHover = true
		s.hoverWant = true
		s.pendingClose.Set(false)
		s.wantOpen.Set(true)
		if s.open.Peek() {
			return
		}
		if s.openDelay <= 0 {
			s.showImmediate()
		} else {
			s.pendingOpen.Set(true)
		}
		return
	}
	s.trigHover = false
	s.scheduleLeave()
}

func (s *hoverCardSlot) onCardHover(entered bool, _ *ui.InputEvent) {
	if s.o.Disabled {
		return
	}
	if entered {
		s.cardHover = true
		s.hoverWant = true
		s.pendingClose.Set(false)
		s.wantOpen.Set(true)
		return
	}
	s.cardHover = false
	s.scheduleLeave()
}

func (s *hoverCardSlot) onKeyDown(ev *ui.InputEvent) {
	if !s.o.NoDismissOnEscape && ev.Key == input.KeyEscape && (s.open.Peek() || s.pendingOpen.Peek()) {
		s.closeImmediate(true)
		ev.StopPropagation()
	}
}

func (s *hoverCardSlot) wireTrigger(h ui.Handle) ui.Handle {
	return h.
		Ref(s.trigRef).
		Input(ui.Input{
			OnPointerHover: s.onTriggerHover,
			OnKeyDown:      s.onKeyDown,
		}).
		OnFocus(func(visible bool) {
			if s.o.Disabled || !s.o.OpenOnFocus || !visible {
				return
			}
			s.focusWant = true
			s.wantOpen.Set(true)
			s.showImmediate()
		}).
		OnBlur(func() {
			if !s.focusWant {
				return
			}
			if s.cardRef.FocusWithin() {
				return
			}
			s.focusWant = false
			if s.hoverWant {
				return
			}
			s.closeImmediate(false)
		})
}

func defaultHoverCardAnchor(anchor ui.AnchorOpts) ui.AnchorOpts {
	if anchor == (ui.AnchorOpts{}) {
		return ui.AnchorOpts{
			Side:   ui.AnchorBottom,
			Align:  ui.AnchorStart,
			Offset: 4,
			Margin: 8,
		}
	}
	return anchor
}

// HoverCard renders a hover-triggered trigger handle and an interactive,
// anchored portal card (ModalExempt: false, not PassThrough). Leaving both
// trigger and card starts CloseDelay; moving between them cancels dismissal.
// It returns the trigger handle (style it inside renderTrigger).
func HoverCard(
	c *ui.Ctx,
	renderTrigger func(c *ui.Ctx, h ui.Handle, open bool),
	renderContent func(c *ui.Ctx, hc HoverCardContent),
	opts ...HoverCardOpts,
) ui.Handle {
	var o HoverCardOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	anchor := defaultHoverCardAnchor(o.Anchor)
	var out ui.Handle
	ui.Scope(c, func(c *ui.Ctx) {
		slot := useHoverCardSlot(c, o)
		trigH := applyDisabled(ui.Box(c), o.Disabled, &slot.wasDisabled)
		trigH = slot.wireTrigger(trigH)
		isOpen := slot.open.Get(c) && !o.Disabled
		if renderTrigger != nil {
			renderTrigger(c, trigH, isOpen)
		}
		if isOpen {
			trigH.AddControls(slot.cardRef)
		}
		out = trigH
		renderHoverCardPortal(c, slot, trigH.Key(), anchor, renderContent)
	})
	return out
}

// AttachHoverCard attaches interactive HoverCard behavior to an already-created
// trigger handle el and renders the anchored card portal. Slot allocation and
// the portal scope are keyed by el.Key() so conditional attachment and handle
// swaps never shift hook slots or alias state. It returns el.
func AttachHoverCard(
	c *ui.Ctx,
	el ui.Handle,
	renderContent func(c *ui.Ctx, hc HoverCardContent),
	opts ...HoverCardOpts,
) ui.Handle {
	if c == nil || el.Key() == 0 {
		return el
	}
	var o HoverCardOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	anchor := defaultHoverCardAnchor(o.Anchor)
	ui.Key(c, el.Key(), func() {
		ui.Key(c, "hover-card", func() {
			slot := useHoverCardSlot(c, o)
			el = slot.wireTrigger(el).AddControls(slot.cardRef)
			ui.Scope(c, func(c *ui.Ctx) {
				renderHoverCardPortal(c, slot, el.Key(), anchor, renderContent)
			})
		})
	})
	return el
}

func renderHoverCardPortal(
	c *ui.Ctx,
	slot *hoverCardSlot,
	trigKey ui.NodeKey,
	anchor ui.AnchorOpts,
	renderContent func(c *ui.Ctx, hc HoverCardContent),
) {
	o := slot.o
	isOpen := slot.open.Get(c)
	wantOpen := slot.wantOpen.Get(c)
	pendingOpen := slot.pendingOpen.Get(c)
	pendingClose := slot.pendingClose.Get(c)

	if o.Disabled {
		slot.trigHover = false
		slot.cardHover = false
		slot.hoverWant = false
		slot.focusWant = false
		if isOpen {
			slot.setOpen(false)
			isOpen = false
		}
		slot.wantOpen.Set(false)
		slot.pendingOpen.Set(false)
		slot.pendingClose.Set(false)
		wantOpen = false
		pendingOpen = false
		pendingClose = false
	}

	ui.Key(c, "open-timer", func() {
		ui.After(c, pendingOpen && !isOpen && wantOpen && !o.Disabled, slot.openDelay, func() {
			slot.pendingOpen.Set(false)
			if slot.wantOpen.Peek() && !slot.o.Disabled {
				slot.setOpen(true)
			}
		})
	})

	ui.Key(c, "close-timer", func() {
		ui.After(c, pendingClose && isOpen && !wantOpen, slot.closeDelay, func() {
			slot.pendingClose.Set(false)
			if !slot.wantOpen.Peek() && slot.open.Peek() {
				slot.setOpen(false)
			}
		})
	})

	shown := isOpen && !o.Disabled
	runOverlayTransition(c, shown, o.Transition, func(c *ui.Ctx, st OverlayState) {
		portal := ui.Portal(c, ui.PortalOpts{
			ZOrder:          o.ZOrder,
			ModalExempt:     false,
			DismissOnEscape: !o.NoDismissOnEscape && shown,
			AnchorRef:       slot.trigRef,
			Anchor:          anchor,
			OnDismiss: func(ui.DismissReason) {
				slot.closeImmediate(true)
			},
		}).
			Ref(slot.cardRef).
			Access(ui.Access{
				Role:        input.RolePopup,
				Label:       o.Label,
				Description: o.Description,
			}).
			Input(ui.Input{
				OnPointerHover: slot.onCardHover,
				OnKeyDown:      slot.onKeyDown,
			})
		if renderContent != nil {
			renderContent(c, HoverCardContent{
				Handle:     portal,
				State:      st,
				TriggerKey: trigKey,
				Close:      func() { slot.closeImmediate(false) },
			})
		}
	})
}
