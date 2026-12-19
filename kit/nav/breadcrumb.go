package nav

import (
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// BreadcrumbItemState describes the position and interactive status of an item
// passed to Breadcrumb's render callback.
type BreadcrumbItemState struct {
	Index     int
	Count     int
	IsCurrent bool
	Disabled  bool
}

// BreadcrumbOpts configures a headless Breadcrumb navigation trail.
type BreadcrumbOpts[T any] struct {
	Label           string
	Description     string
	TestID          string
	ItemLabel       func(T) string
	ItemTestID      func(T) string
	ItemDisabled    func(T) bool
	OnNavigate      func(item T, index int)
	RenderSeparator func(c *ui.Ctx, index int)
}

// Breadcrumb allocates a root ui.Row first (RoleNavigation, Label defaulting to
// "Breadcrumb"), renders each trail item with RoleLink (marking the last item
// Current: input.CurrentPage and wiring non-last enabled items for click,
// Enter, and AccessPress navigation), emits optional separators between items,
// and returns the root ui.Handle for caller styling.
func Breadcrumb[T any](
	c *ui.Ctx,
	items []T,
	render func(c *ui.Ctx, h ui.Handle, item T, st BreadcrumbItemState),
	opts ...BreadcrumbOpts[T],
) ui.Handle {
	root := ui.Row(c)
	var o BreadcrumbOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	label := o.Label
	if label == "" {
		label = "Breadcrumb"
	}

	root = root.Access(ui.Access{
		Role:        input.RoleNavigation,
		Label:       label,
		Description: o.Description,
		TestID:      o.TestID,
	})

	return root.Body(func() {
		count := len(items)
		for i, itemVal := range items {
			idx := i
			item := itemVal
			isCurrent := idx == count-1
			disabled := o.ItemDisabled != nil && o.ItemDisabled(item)
			itemLabel := resolveTabLabel(item, o.ItemLabel)
			var itemTestID string
			if o.ItemTestID != nil {
				itemTestID = o.ItemTestID(item)
			}

			ui.Key(c, idx, func() {
				h := ui.Row(c)
				if isCurrent {
					var states input.AccessStates
					if disabled {
						states |= input.AccessDisabled
						h = h.Disabled(true)
					}
					h = h.Access(ui.Access{
						Role:     input.RoleLink,
						Label:    itemLabel,
						TestID:   itemTestID,
						States:   states,
						Current:  input.CurrentPage,
						PosInSet: idx + 1,
						SetSize:  count,
					})
				} else {
					var states input.AccessStates
					if disabled {
						states |= input.AccessDisabled
					} else {
						states |= input.AccessFocusable
					}
					trigger := func() {
						if !disabled && o.OnNavigate != nil {
							o.OnNavigate(item, idx)
						}
					}
					h = h.
						Focusable().
						Disabled(disabled).
						Access(ui.Access{
							Role:     input.RoleLink,
							Label:    itemLabel,
							TestID:   itemTestID,
							States:   states,
							Actions:  input.ActionPress,
							PosInSet: idx + 1,
							SetSize:  count,
							OnAction: func(kind input.AccessActionKind, _ input.AccessActionEvent) bool {
								if !disabled && kind == input.AccessPress {
									trigger()
									return true
								}
								return false
							},
						}).
						OnClick(func(*ui.InputEvent) {
							trigger()
						}).
						OnKeyDown(func(ev *ui.InputEvent) {
							if !disabled && isPlainKey(ev, input.KeyEnter) {
								trigger()
								ev.StopPropagation()
							}
						})
					if !disabled {
						h = h.Cursor(input.CursorPointer)
					}
				}

				if render != nil {
					render(c, h, item, BreadcrumbItemState{
						Index:     idx,
						Count:     count,
						IsCurrent: isCurrent,
						Disabled:  disabled,
					})
				}

				if !isCurrent && o.RenderSeparator != nil {
					o.RenderSeparator(c, idx)
				}
			})
		}
	})
}
