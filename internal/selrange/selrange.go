package selrange

// SelectIntRangeFn is registered by kit/focus to enable O(1) dense integer
// range selection on *focus.SelectionModel[int] without circular imports or
// exposing extra public API surface.
var SelectIntRangeFn func(sel any, from, to int) bool

// SelectIntRange delegates dense integer range selection to the registered handler.
func SelectIntRange(sel any, from, to int) bool {
	if SelectIntRangeFn == nil || sel == nil {
		return false
	}
	return SelectIntRangeFn(sel, from, to)
}
