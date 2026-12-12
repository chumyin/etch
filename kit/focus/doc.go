// Package focus provides the headless building blocks shared by Etch's L3 kits:
// WAI-ARIA roving tabindex (RovingController), buffered typeahead matching
// (Typeahead), reactive single/multi selection with range anchoring
// (SelectionModel), dismiss reasons for transient surfaces (DismissReason), and
// warmup/cooldown coordination for hover-triggered overlays (HoverDelayGroup).
//
// SelectionModel accepts any item type T. Comparable T is identified by value;
// non-comparable T supplies a stable string key through NewKeyedSelectionModel
// or SetKey (kit/collection widgets install their ItemKey/RowKey option
// automatically). Membership checks never allocate.
package focus
