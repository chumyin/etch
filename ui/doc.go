// Package ui provides Etch's declarative, retained-arena UI layer (L2).
//
// L2 is organized around a 3-tier mental model so everyday code stays compact
// while animations, scroll, and large dynamic trees remain allocation-free:
//
// Tier 1 — Everyday 90% (Primitives, Layout, Styling, State):
//   - Containers & leaves: Box, Row, Col, Wrap, Stack, ZStack, Grid, Spacer, Text, Image, RichText, SVG.
//   - Lexical identity: Key(c, k, fn) for conditional/reordered siblings; For(c, items, keyFn, rowFn) for lists.
//   - Reactive state: NewState(v) or UseState(c, v); read inside builds with st.Get(c), mutate from anywhere with st.Set(v).
//   - Direct targeting: NewRef() / UseRef(c) attached via h.Ref(ref) for Ref.Focus, Ref.ScrollIntoView, and Access relations.
//   - Plain-value styling: Px, Pct, Fill, Hug, PadAll/PadXY/PadTRBL, Opacity(float32), Translate/Scale/Rotate(float32), Hover/Press/Focus/DisabledStyle.
//   - Composable input handlers: OnClick, OnHover, OnKeyDown, OnPointerDown (multiple calls on the same Handle chain cleanly).
//
// Tier 2 — Scale & Zero-Rebuild Channels (Animation, Scroll, Context, Subtrees):
//   - Subtree boundaries: Scope(c, fn) isolates fine-grained reactive rebuilds.
//   - Environment cascade: NewContext, Provide, ProvideState, Read (built-in EnvDisabled, EnvTextStyle, EnvFg, EnvDensity, WithTextStyle).
//   - Zero-rebuild leaf adapters: TextState, StateColor, StateFloat update leaf visuals without rebuilding Go closures.
//   - Imperative controllers: ScrollState, SpringState, TextInputController, FocusGroup.
//   - Smooth motion & GPU bindings: AnimateFloat / AnimateFloatFrom (with SpringSpec{Instant: true} to snap),
//     Transition / TransitionFrom, Presence / PresenceWith, LayoutTransition / Shared,
//     and Handle.BindOpacity / BindTranslate / BindTranslateX / BindTranslateY / BindScale / BindScaleXY / BindRotate / BindBorder.
//
// Tier 3 — Escape Hatches & Subpackages:
//   - Custom containers & rendering: Custom (with CustomLayout), Handle.Draw, Shader, Portal, AnchorTo, Responsive.
//   - Dev & diagnostics: View.Dev() (inspector, overrides, audits, DevArenaStats) and etch/ui/dev (Persist, UseState, Color, Float).
//   - Offscreen / 3D routing: etch/ui/offscreen (OffscreenView, SurfaceMap, SurfaceInputRouter, Texture) and Handle.ExportTexture.
package ui
