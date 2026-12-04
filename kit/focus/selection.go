package focus

import (
	"slices"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// SelectionMode configures how SelectionModel responds to selection mutations.
type SelectionMode uint8

const (
	SelectionSingle SelectionMode = iota
	SelectionMultiple
	SelectionNone
)

// SelectionModel manages reactive single- or multi-item selection with range
// anchor tracking for listboxes, tables, virtual lists, checkbox groups, and trees.
type SelectionModel[T comparable] struct {
	mode      SelectionMode
	selected  map[T]struct{}
	order     []T
	anchor    T
	hasAnchor bool
	ver       *ui.State[uint64]
	onChange  func([]T)
}

// NewSelectionModel creates a reactive SelectionModel seeded with initial items.
func NewSelectionModel[T comparable](mode SelectionMode, initial ...T) *SelectionModel[T] {
	m := &SelectionModel[T]{
		mode:     mode,
		selected: make(map[T]struct{}, len(initial)),
		ver:      ui.NewState(uint64(0)),
	}
	if mode != SelectionNone && len(initial) > 0 {
		if mode == SelectionSingle {
			m.selected[initial[0]] = struct{}{}
			m.order = append(m.order, initial[0])
			m.anchor = initial[0]
			m.hasAnchor = true
		} else {
			for _, v := range initial {
				if _, exists := m.selected[v]; !exists {
					m.selected[v] = struct{}{}
					m.order = append(m.order, v)
				}
			}
			m.anchor = initial[0]
			m.hasAnchor = true
		}
	}
	return m
}

// SetOnChange registers an optional callback invoked whenever selection mutates.
func (m *SelectionModel[T]) SetOnChange(fn func([]T)) {
	if m != nil {
		m.onChange = fn
	}
}

// Mode returns the configured SelectionMode.
func (m *SelectionModel[T]) Mode() SelectionMode {
	if m == nil {
		return SelectionNone
	}
	return m.mode
}

// SetMode changes the selection mode, truncating multi-selection down to the
// first item if switching to SelectionSingle or clearing on SelectionNone.
func (m *SelectionModel[T]) SetMode(mode SelectionMode) {
	if m == nil || m.mode == mode {
		return
	}
	m.mode = mode
	switch mode {
	case SelectionNone:
		if len(m.order) > 0 {
			clear(m.selected)
			m.order = m.order[:0]
			m.hasAnchor = false
			m.bump()
		}
	case SelectionSingle:
		if len(m.order) > 1 {
			first := m.order[0]
			clear(m.selected)
			m.selected[first] = struct{}{}
			m.order = m.order[:1]
			m.order[0] = first
			m.anchor = first
			m.hasAnchor = true
			m.bump()
		}
	}
}

// Version subscribes the current ui.Scope to selection updates and returns the
// monotonic selection revision.
func (m *SelectionModel[T]) Version(c *ui.Ctx) uint64 {
	if m == nil {
		return 0
	}
	if c == nil {
		return m.ver.Peek()
	}
	return m.ver.Get(c)
}

// IsSelected reports whether item is currently selected.
func (m *SelectionModel[T]) IsSelected(item T) bool {
	if m == nil {
		return false
	}
	_, ok := m.selected[item]
	return ok
}

// Count returns the number of selected items.
func (m *SelectionModel[T]) Count() int {
	if m == nil {
		return 0
	}
	return len(m.order)
}

// First returns the first selected item, if any.
func (m *SelectionModel[T]) First() (T, bool) {
	if m == nil || len(m.order) == 0 {
		var zero T
		return zero, false
	}
	return m.order[0], true
}

// Items returns a defensive copy of selected items in selection order.
func (m *SelectionModel[T]) Items() []T {
	if m == nil || len(m.order) == 0 {
		return nil
	}
	return slices.Clone(m.order)
}

// Select replaces the selection with item alone and moves the range anchor to item.
func (m *SelectionModel[T]) Select(item T) {
	if m == nil || m.mode == SelectionNone {
		return
	}
	if len(m.order) == 1 && m.order[0] == item {
		m.anchor = item
		m.hasAnchor = true
		return
	}
	clear(m.selected)
	m.selected[item] = struct{}{}
	m.order = append(m.order[:0], item)
	m.anchor = item
	m.hasAnchor = true
	m.bump()
}

// Deselect removes item from the selection if present.
func (m *SelectionModel[T]) Deselect(item T) {
	if m == nil || m.mode == SelectionNone {
		return
	}
	if _, ok := m.selected[item]; !ok {
		return
	}
	delete(m.selected, item)
	for i, v := range m.order {
		if v == item {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	if m.hasAnchor && m.anchor == item {
		if len(m.order) > 0 {
			m.anchor = m.order[len(m.order)-1]
		} else {
			m.hasAnchor = false
		}
	}
	m.bump()
}

// Toggle adds or removes item. In SelectionSingle, toggles between selected and empty.
func (m *SelectionModel[T]) Toggle(item T) {
	if m == nil || m.mode == SelectionNone {
		return
	}
	if _, ok := m.selected[item]; ok {
		m.Deselect(item)
		return
	}
	if m.mode == SelectionSingle {
		m.Select(item)
		return
	}
	m.selected[item] = struct{}{}
	m.order = append(m.order, item)
	m.anchor = item
	m.hasAnchor = true
	m.bump()
}

// SetSelected replaces the entire selection with items (respecting Mode).
func (m *SelectionModel[T]) SetSelected(items ...T) {
	if m == nil || m.mode == SelectionNone {
		return
	}
	if m.mode == SelectionSingle {
		if len(items) == 0 {
			m.Clear()
		} else {
			m.Select(items[0])
		}
		return
	}
	clear(m.selected)
	m.order = m.order[:0]
	for _, it := range items {
		if _, exists := m.selected[it]; !exists {
			m.selected[it] = struct{}{}
			m.order = append(m.order, it)
		}
	}
	if len(m.order) > 0 {
		m.anchor = m.order[0]
		m.hasAnchor = true
	} else {
		m.hasAnchor = false
	}
	m.bump()
}

// SelectAll selects all non-disabled items in ordered when Mode is SelectionMultiple.
func (m *SelectionModel[T]) SelectAll(ordered []T, disabled func(T) bool) {
	if m == nil || m.mode != SelectionMultiple {
		return
	}
	clear(m.selected)
	m.order = m.order[:0]
	for _, it := range ordered {
		if disabled != nil && disabled(it) {
			continue
		}
		if _, exists := m.selected[it]; !exists {
			m.selected[it] = struct{}{}
			m.order = append(m.order, it)
		}
	}
	if len(m.order) > 0 {
		m.anchor = m.order[0]
		m.hasAnchor = true
	}
	m.bump()
}

// SelectRange selects every non-disabled item in ordered between anchor and target.
// Falls back to Select(target) when Mode is SelectionSingle or no anchor exists.
func (m *SelectionModel[T]) SelectRange(ordered []T, target T, disabled func(T) bool) {
	if m == nil || m.mode == SelectionNone {
		return
	}
	if m.mode != SelectionMultiple || !m.hasAnchor {
		m.Select(target)
		return
	}
	aIdx, bIdx := -1, -1
	for i, v := range ordered {
		if v == m.anchor && aIdx < 0 {
			aIdx = i
		}
		if v == target {
			bIdx = i
		}
	}
	if aIdx < 0 || bIdx < 0 {
		m.Select(target)
		return
	}
	if aIdx > bIdx {
		aIdx, bIdx = bIdx, aIdx
	}
	clear(m.selected)
	m.order = m.order[:0]
	for i := aIdx; i <= bIdx; i++ {
		it := ordered[i]
		if disabled != nil && disabled(it) {
			continue
		}
		if _, exists := m.selected[it]; !exists {
			m.selected[it] = struct{}{}
			m.order = append(m.order, it)
		}
	}
	m.bump()
}

// Clear removes all selected items.
func (m *SelectionModel[T]) Clear() {
	if m == nil || len(m.order) == 0 {
		return
	}
	clear(m.selected)
	m.order = m.order[:0]
	m.hasAnchor = false
	m.bump()
}

// HandleClick applies standard OS pointer selection rules (Shift for range,
// Ctrl/Super for toggle, plain click for single select).
func (m *SelectionModel[T]) HandleClick(ordered []T, target T, mods input.Modifiers, disabled func(T) bool) bool {
	if m == nil || m.mode == SelectionNone {
		return false
	}
	if disabled != nil && disabled(target) {
		return false
	}
	switch {
	case mods&input.ModShift != 0 && m.mode == SelectionMultiple:
		m.SelectRange(ordered, target, disabled)
	case mods&(input.ModCtrl|input.ModSuper) != 0 && m.mode == SelectionMultiple:
		m.Toggle(target)
	default:
		m.Select(target)
	}
	return true
}

func (m *SelectionModel[T]) bump() {
	m.ver.Set(m.ver.Peek() + 1)
	if m.onChange != nil {
		m.onChange(m.Items())
	}
}
