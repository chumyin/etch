// Package nav provides pure headless L3 navigation components — Tabs, Toolbar,
// Breadcrumb, and Segmented — built on kit/focus roving focus and the ui and
// sys/input APIs, with zero style lock-in and full WAI-ARIA accessibility.
//
// Tabs and Segmented accept any item type T. Comparable item types are matched
// with ==; non-comparable item types must supply an ItemKey func in their opts
// that returns a stable identity string per item.
package nav
