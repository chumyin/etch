// Package ui implements Etch's Tier 1 stable L2 retained declarative UI layer.
//
// # Stability Tier (v1 Contract)
//
// Package ui is part of Etch's primary application-facing v1 contract:
//   - Core primitives: Box, Col, Row, Wrap, Grid, ZStack, Spacer, Text, TextState,
//     TextDocument, RichText, SVG, Custom, Portal, AnchorBox, Responsive, and Handle.
//   - Reactivity & scoping: State[T], Use, Scope, ScopeWhen, For, Provide/Read,
//     After, Every, and scope-bound Task[K].
//   - Styling & motion: Style, Style.Merge, Handle.Apply, Handle.BgBrush,
//     Handle.CornerStyle, Handle.Shadows, Handle.Filters, Handle.BackdropFilters,
//     Spring/Tween/Transition, Presence, and interactive state variants (Hover,
//     Press, Focus, DisabledStyle, Group, LookTransition).
//   - Dev & inspection: View.Dev() exposes Tier 2 inspector/audit hooks without
//     polluting View's Tier 1 application method set.
//   - Sizing & insets: Px (Fixed alias) and Pct (Percent alias) for lengths,
//     Fill/Flex/Hug/Auto for flex sizing, and Pad*/Inset* helpers for Edge values.
//
// # Interface Extensibility
//
// Exported extension interfaces (CustomLayout, AccessProvider, and
// AccessFocusedProvider) remain fixed in their core method sets across v1.x;
// new optional capabilities are added through separate opt-in interfaces or new
// fields on pointer/value parameter structs (LayoutCtx, input.AccessNode) so
// existing v1 implementors continue compiling without modification.
package ui
