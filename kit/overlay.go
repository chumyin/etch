package kit

import (
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// PopoverOpts configures a headless kit.Popover overlay backed by ui.Portal
// and optional ui.Presence enter/exit lifecycle.
type PopoverOpts struct {
	AnchorKey          ui.NodeKey
	Anchor             ui.AnchorOpts
	ZOrder             int32
	Presence           *motion.TransitionSpec
	NoDismissOnOutside bool
	NoDismissOnEscape  bool
	FocusTrap          bool
	Modal              bool
	Role               input.AccessRole
	Label              string
	OnDismiss          func()
}

// Popover renders an isolated overlay subtree inside ui.Portal whenever open is
// true (or while Presence exit transitions run). Dismisses automatically on
// outside press and Escape unless disabled via PopoverOpts.
func Popover(
	c *ui.Ctx,
	open *ui.State[bool],
	render func(c *ui.Ctx, portal ui.Handle, st ui.PresenceState),
	opts ...PopoverOpts,
) {
	if render == nil {
		return
	}
	var o PopoverOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	ui.Scope(c, func(c *ui.Ctx) {
		isOpen := false
		if open != nil {
			isOpen = open.Get(c)
		}
		build := func(c *ui.Ctx, st ui.PresenceState) {
			p := ui.Portal(c, ui.PortalOpts{
				ZOrder:           o.ZOrder,
				Modal:            o.Modal,
				DismissOnOutside: !o.NoDismissOnOutside,
				DismissOnEscape:  !o.NoDismissOnEscape,
				FocusTrap:        o.FocusTrap,
				AnchorKey:        o.AnchorKey,
				Anchor:           o.Anchor,
				OnDismiss: func() {
					if open != nil {
						open.Set(false)
					}
					if o.OnDismiss != nil {
						o.OnDismiss()
					}
				},
			})
			if o.Role != 0 || o.Label != "" {
				p = p.Access(ui.Access{
					Role:  o.Role,
					Label: o.Label,
				})
			}
			render(c, p, st)
		}
		if o.Presence != nil {
			ui.Presence(c, isOpen, *o.Presence, build)
			return
		}
		if !isOpen {
			return
		}
		build(c, ui.PresenceState{
			Phase:    ui.PresencePresent,
			Shown:    true,
			Progress: ui.F(1),
		})
	})
}

// MenuOpts configures a headless keyboard-navigable kit.Menu overlay.
type MenuOpts struct {
	AnchorKey ui.NodeKey
	Anchor    ui.AnchorOpts
	ZOrder    int32
	Presence  *motion.TransitionSpec
	Label     string
	// Surface customizes the outer Portal container (size, padding, background, border, shadow, inset).
	Surface  func(portal ui.Handle)
	OnSelect func(index int)
}

// Menu renders a keyboard-navigable (ArrowUp/ArrowDown/Home/End/Enter/Escape)
// headless dropdown menu anchored to AnchorKey (or positioned via Surface).
func Menu[T any](
	c *ui.Ctx,
	open *ui.State[bool],
	items []T,
	renderItem func(c *ui.Ctx, item ui.Handle, val T, highlighted bool),
	opts ...MenuOpts,
) {
	var o MenuOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	z := o.ZOrder
	if z == 0 {
		z = 50
	}
	Popover(c, open, func(c *ui.Ctx, portal ui.Handle, _ ui.PresenceState) {
		hilite := ui.Use(c, func() *ui.State[int] { return ui.NewState(-1) })
		itemKeys := ui.Use(c, func() *[]ui.NodeKey {
			s := make([]ui.NodeKey, len(items))
			return &s
		})
		if len(*itemKeys) < len(items) {
			*itemKeys = make([]ui.NodeKey, len(items))
		} else {
			*itemKeys = (*itemKeys)[:len(items)]
		}
		selectIdx := func(i int) {
			if i < 0 || i >= len(items) {
				return
			}
			if open != nil {
				open.Set(false)
			}
			if o.OnSelect != nil {
				o.OnSelect(i)
			}
		}
		moveHighlight := func(nxt int) {
			if nxt < 0 || nxt >= len(items) {
				return
			}
			hilite.Set(nxt)
			if k := (*itemKeys)[nxt]; k != 0 {
				c.Focus(k)
			}
		}
		currentHighlight := func() int {
			if cur := hilite.Peek(); cur >= 0 && cur < len(items) {
				return cur
			}
			if fk, ok := c.FocusedKey(); ok && fk != 0 {
				for i, k := range *itemKeys {
					if k == fk {
						return i
					}
				}
			}
			return -1
		}

		portal.OnKeyDown(func(ev *ui.InputEvent) {
			if len(items) == 0 {
				return
			}
			cur := currentHighlight()
			switch ev.Key {
			case input.KeyDown:
				nxt := cur + 1
				if nxt >= len(items) {
					nxt = 0
				}
				moveHighlight(nxt)
				ev.StopPropagation()
			case input.KeyUp:
				nxt := cur - 1
				if nxt < 0 {
					nxt = len(items) - 1
				}
				moveHighlight(nxt)
				ev.StopPropagation()
			case input.KeyHome:
				moveHighlight(0)
				ev.StopPropagation()
			case input.KeyEnd:
				moveHighlight(len(items) - 1)
				ev.StopPropagation()
			case input.KeyEnter, input.KeySpace:
				if cur >= 0 && cur < len(items) {
					selectIdx(cur)
					ev.StopPropagation()
				}
			}
		})
		if o.Surface != nil {
			o.Surface(portal)
		}
		portal.Body(func() {
			ui.Col(c).Size(ui.Fill, ui.Hug).Body(func() {
				hi := hilite.Get(c)
				for i, itemVal := range items {
					idx := i
					v := itemVal
					ih := ui.Row(c.KeyInt(idx)).
						Focusable().
						Cursor(input.CursorPointer).
						Access(ui.Access{
							Role:     input.RoleMenuItem,
							PosInSet: idx + 1,
							SetSize:  len(items),
							Actions:  input.ActionPress,
							OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
								if kind == input.AccessPress {
									selectIdx(idx)
									return true
								}
								return false
							},
						}).
						OnClick(func(*ui.InputEvent) {
							selectIdx(idx)
						}).
						OnKeyDown(func(ev *ui.InputEvent) {
							if ev.Key == input.KeyEnter || ev.Key == input.KeySpace {
								selectIdx(idx)
								ev.StopPropagation()
							}
						})
					(*itemKeys)[idx] = ih.Key()
					if renderItem != nil {
						renderItem(c, ih, v, idx == hi)
					}
				}
			})
		})
	}, PopoverOpts{
		AnchorKey: o.AnchorKey,
		Anchor:    o.Anchor,
		ZOrder:    z,
		Presence:  o.Presence,
		Role:      input.RoleMenu,
		Label:     o.Label,
	})
}

// DialogOpts configures a headless modal kit.Dialog overlay.
type DialogOpts struct {
	ZOrder             int32
	Presence           *motion.TransitionSpec
	NoDismissOnOutside bool
	NoDismissOnEscape  bool
	Label              string
	OnDismiss          func()
}

// Dialog renders a modal, focus-trapped headless RoleDialog portal overlay with
// Escape/outside dismissal and optional Presence transition lifecycle.
func Dialog(
	c *ui.Ctx,
	open *ui.State[bool],
	render func(c *ui.Ctx, portal ui.Handle, st ui.PresenceState),
	opts ...DialogOpts,
) {
	var o DialogOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	z := o.ZOrder
	if z == 0 {
		z = 100
	}
	Popover(c, open, render, PopoverOpts{
		ZOrder:             z,
		Modal:              true,
		FocusTrap:          true,
		Presence:           o.Presence,
		NoDismissOnOutside: o.NoDismissOnOutside,
		NoDismissOnEscape:  o.NoDismissOnEscape,
		Role:               input.RoleDialog,
		Label:              o.Label,
		OnDismiss:          o.OnDismiss,
	})
}
