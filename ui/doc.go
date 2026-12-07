// Package ui provides Etch's declarative, retained-arena UI layer (L2).
//
// L2 is organized around a 3-tier mental model so everyday code stays compact
// while animations, scroll, and large dynamic trees remain allocation-free:
//
// Tier 1 — Everyday 90% (Primitives, Layout, Styling, State):
//   - Containers & leaves: Box, Row, Col, Wrap, ZStack, Grid, Spacer, Text, Image, AsyncImage, RichText, SVG.
//   - Lexical identity: Key(c, k, fn) for conditional/reordered siblings; For(c, items, keyFn, rowFn) for memoized lists.
//   - Reactive state: NewState(v) or UseState(c, v); read inside builds with st.Get(c), mutate from anywhere with st.Set(v).
//   - Direct targeting: NewRef() / UseRef(c) attached via h.Ref(ref) for Ref.Focus, Ref.ScrollIntoView, Ref.RequestDraw, and Access relations.
//   - Plain-value styling: Px, Pct, Fill, Hug, PadAll/PadXY/PadTRBL, Center/Cross/Align, Stroke/StrokeSides,
//     NoWrap/Ellipsis, FontSize/Weight/UpdateTextStyle, Opacity(float32), Translate/Scale/Rotate(float32),
//     Hover/Press/Focus/DisabledStyle (plus HoverBg/HoverBorder/PressBg/FocusBorder).
//   - Reusable styling: prefer ordinary Go decorator functions taking and returning Handle
//     (e.g. func card(h ui.Handle) ui.Handle) rather than mutable style objects.
//   - Composable input handlers: OnClick, OnHover, OnKeyDown, OnPointerDown (multiple calls on the same Handle chain cleanly).
//
// Tier 2 — Scale & Zero-Rebuild Channels (Animation, Scroll, Context, Subtrees):
//   - Subtree boundaries: Boundary(c, fn) isolates inner State updates while still accepting fresh parent props;
//     Scope(c, fn) / ScopeWhen(c, dirty, fn) memoize subtrees when inputs have not changed.
//   - Environment cascade: NewContext, Provide, ProvideState, Read (built-in EnvDisabled, EnvTextStyle, EnvFg, WithTextStyle).
//   - Zero-rebuild leaf adapters: TextState, StateColor, StateFloat, ConstFloat update leaf visuals without rebuilding Go closures.
//   - Imperative controllers: UseScrollState/NewScrollState, UseSpringState/NewSpringState.
//   - GPU-bound zero-rebuild motion: Spring / SpringFrom, Transition / TransitionFrom, Presence / PresenceWith,
//     LayoutTransition / Shared, and Handle.BindOpacity / BindTranslate / BindTranslateX / BindTranslateY /
//     BindScale / BindScaleX / BindScaleY / BindScaleXY / BindRotate drive L1 tracks directly on the GPU without Go rebuilds.
//   - Scope-rebuilding layout motion: AnimateFloat / AnimateFloatFrom rebuild the calling Scope per tick so animated
//     values can drive layout geometry (width, height, padding) when GPU transform bindings are insufficient.
//
// Lifetimes:
//   - Handle, Float, and Color are build-pass values backed by per-frame scratch arenas — do not store them across frames
//     or mutate them from background goroutines.
//   - *State[T], *Ref, *ScrollState, and *SpringState are persistent controllers retained across frames (goroutine-safe where documented).
//
// Tier 3 — Escape Hatches & Subpackages:
//   - Custom containers & rendering: Custom (with CustomLayout), Handle.Draw, Handle.DrawOver, Shader, Portal, AnchorTo, Responsive.
//   - Dev & diagnostics: View.Dev() (inspector, overrides, AuditIdle/AuditLayout/AuditParity, DevArenaStats) and etch/ui/dev.
//   - Offscreen / 3D routing: etch/ui/offscreen (OffscreenView, SurfaceMap, SurfaceInputRouter, Texture) and Handle.ExportTexture.
package ui
