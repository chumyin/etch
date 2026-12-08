package ui

import (
)

func (v *View) attachStickyFacet(id NodeID, opts StickyOpts) {
	n := v.nodes.at(int(id))
	var flags uint8 = stickyActive
	if opts.PinTop {
		flags |= stickyPinTop
	}
	if opts.PinBottom {
		flags |= stickyPinBottom
	}
	if opts.PinLeft {
		flags |= stickyPinLeft
	}
	if opts.PinRight {
		flags |= stickyPinRight
	}
	if st.top != opts.Top || st.bottom != opts.Bottom || st.left != opts.Left || st.right != opts.Right || st.flags != flags {
		st.top = opts.Top
		st.bottom = opts.Bottom
		st.left = opts.Left
		st.right = opts.Right
		st.flags = flags
	}
}

