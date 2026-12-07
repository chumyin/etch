package nav

import (
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// ToolbarOpts configures a headless Toolbar container.
type ToolbarOpts struct {
	Orientation focus.Orientation
	Loop        *bool
	RTL         bool
	Label       string
	TestID      string
}

type toolbarEntry struct {
	h        ui.Handle
	disabled bool
}

type toolbarState struct {
	roving  *focus.RovingController
	refs    []*ui.Ref
	entries []toolbarEntry
}

// ToolbarScope tracks dynamically registered heterogeneous controls and
// separators inside a Toolbar build pass.
type ToolbarScope struct {
	c           *ui.Ctx
	st          *toolbarState
	orientation focus.Orientation
}

// Item registers h as a roving-focusable toolbar item and attaches Focusable,
// Disabled, and roving TabIndex semantics before returning h for further
// caller chaining.
func (tb *ToolbarScope) Item(c *ui.Ctx, h ui.Handle, disabled ...bool) ui.Handle {
	if tb == nil || tb.st == nil {
		return h
	}
	dis := len(disabled) > 0 && disabled[0]
	idx := len(tb.st.entries)
	var ref *ui.Ref
	if idx < len(tb.st.refs) {
		ref = tb.st.refs[idx]
	} else {
		ref = ui.NewRef()
		tb.st.refs = append(tb.st.refs, ref)
	}
	h = h.Ref(ref)

	if dis {
		h = h.Disabled(true)
	} else {
		h = h.Focusable().Disabled(false)
	}

	tb.st.entries = append(tb.st.entries, toolbarEntry{h: h, disabled: dis})
	tb.st.roving.Register(idx, ref, dis)
	return h
}

// Separator emits a headless ui.Box with RoleSeparator and the opposite
// orientation of the enclosing Toolbar (AccessVertical in horizontal toolbars,
// AccessHorizontal in vertical toolbars).
func (tb *ToolbarScope) Separator(c *ui.Ctx) ui.Handle {
	h := ui.Box(c)
	sepOrient := input.AccessVertical
	if tb != nil && tb.orientation == focus.Vertical {
		sepOrient = input.AccessHorizontal
	}
	return h.Access(ui.Access{
		Role:   input.RoleSeparator,
		States: sepOrient,
	})
}

// Toolbar creates a horizontal (Row) or vertical (Col) toolbar container first
// (preserving caller key binding), attaches RoleToolbar + orientation ARIA
// metadata and roving keyboard navigation, isolates roving state via ui.Use,
// and returns the root ui.Handle for caller styling.
func Toolbar(c *ui.Ctx, opts ToolbarOpts, body func(tb *ToolbarScope)) ui.Handle {
	var root ui.Handle
	if opts.Orientation == focus.Vertical {
		root = ui.Col(c)
	} else {
		root = ui.Row(c)
	}

	var orientState input.AccessStates
	switch opts.Orientation {
	case focus.Vertical:
		orientState = input.AccessVertical
	case focus.Horizontal:
		orientState = input.AccessHorizontal
	default:
		orientState = input.AccessHorizontal | input.AccessVertical
	}

	root = root.Access(ui.Access{
		Role:   input.RoleToolbar,
		Label:  opts.Label,
		TestID: opts.TestID,
		States: orientState,
	})

	return root.Body(func() {
		loop := true
		if opts.Loop != nil {
			loop = *opts.Loop
		}
		rovingOpts := focus.RovingOpts{
			Orientation: opts.Orientation,
			Loop:        loop,
			RTL:         opts.RTL,
		}

		st := ui.Use(c, func() *toolbarState {
			return &toolbarState{
				roving: focus.NewRovingController(rovingOpts, 0),
			}
		})
		st.roving.SetOpts(rovingOpts)
		st.roving.Begin(0)
		st.entries = st.entries[:0]

		tb := &ToolbarScope{
			c:           c,
			st:          st,
			orientation: opts.Orientation,
		}
		if body != nil {
			body(tb)
		}

		// Apply TabIndex after all items in the pass have been registered so
		// RovingController knows the complete item count and disabled states.
		for i, e := range st.entries {
			if e.disabled {
				e.h.TabIndex(-1)
			} else {
				e.h.TabIndex(st.roving.TabIndex(c, i))
			}
		}

		root.OnKeyDown(func(ev *ui.InputEvent) {
			if len(st.entries) == 0 {
				return
			}
			curIdx := -1
			for i := 0; i < len(st.entries); i++ {
				ref := st.roving.RefAt(i)
				if ref != nil && (ref.FocusWithin() || (ev.Target != 0 && ref.Key() == ev.Target)) {
					curIdx = i
					break
				}
			}
			if curIdx < 0 {
				curIdx = st.roving.ActiveIndex()
			}
			st.roving.HandleKey(c, curIdx, ev)
		})
	})
}
