// Package ui provides Etch's declarative, retained-arena UI layer (L2).
//
// L2 is organized around a 3-tier mental model so everyday code stays compact
// while animations, scroll, and large dynamic trees remain allocation-free:
//
// Tier 1 — Everyday 90% (Primitives, Layout, Styling, State):
//   - View construction: ui.New(root, opts...) returns a *View whose Content() attaches directly to etch.WindowOptions or etch.FlyoutOptions.
//   - Containers & leaves: Box, Row, Col, Wrap, ZStack, Grid, Spacer, Text, Image, Texture, AsyncImage, RichText, SVG.
//   - Lexical identity: Key(c, k, fn) for conditional/reordered siblings; For(c, items, keyFn, rowFn) for memoized lists.
//   - Reactive state: NewState(v) or UseState(c, v); read inside builds with st.Get(c), mutate from anywhere with st.Set(v).
//   - Direct targeting: NewRef() / UseRef(c) attached via h.Ref(ref) for Ref.Focus, Ref.ScrollIntoView, Ref.RequestDraw, and Access relations.
//   - Plain-value styling: immutable Size constants Auto/Hug/Fill plus Px/Pct/Flex, PadAll/PadXY/PadTRBL/PadLogical/PadStart/PadEnd,
//     Center/Cross/Align, Stroke/StrokeSides, NoWrap/Ellipsis, FontSize/Weight/UpdateTextStyle, Opacity(float32),
//     Translate/Scale/Rotate, wide-color Color (RGBA, Hex, ParseHex, DisplayP3, Oklch, Transparent), Material (MaterialNativeGlass,
//     MaterialFrosted, MaterialShader), and GPU-animated Handle.Interactive / Handle.InteractiveOpts.
//   - Reusable styling: prefer ordinary Go decorator functions taking and returning Handle
//     (e.g. func card(h ui.Handle) ui.Handle) rather than mutable style objects.
//   - Composable input handlers & shortcuts: OnClick, OnHover, OnKeyDown, OnPointerDown, OnPan, Handle.OnShortcut (subtree-scoped),
//     and OnWindowShortcut (modal- and text-input-aware window shortcut).
//
// Tier 2 — Scale & Zero-Rebuild Channels (Animation, Scroll, Context, Subtrees):
//   - Subtree boundaries: Scope(c, fn) isolates inner State updates while still accepting fresh parent props;
//     Memo(c, deps, fn) explicitly memoizes subtrees when comparable deps and inner State/Context/Env are unchanged.
//   - Environment cascade: NewContext, Provide, ProvideState, ContextKey.Get (built-in EnvDisabled(), EnvTextStyle(), EnvFg(),
//     WithDisabled, WithFg, WithTextStyle); c.Env(), c.TextScale(), and c.HighContrast() auto-subscribe child scopes.
//   - Zero-rebuild leaf adapters: TextState, StateColor, StateFloat, ConstFloat update leaf visuals without rebuilding Go closures.
//   - Imperative controllers: UseScrollState/NewScrollState, UseSpringState/NewSpringState.
//   - GPU-bound zero-rebuild motion: Spring(c, target, spec, from...), Transition(c, target, spec, from...), Presence,
//     LayoutTransition, and Handle.BindOpacity / BindTranslate / BindTranslateX / BindTranslateY /
//     BindScale / BindScaleX / BindScaleY / BindScaleXY / BindRotate / BindWidth / BindHeight drive L1 tracks directly on the GPU without Go rebuilds.
//   - Scope-rebuilding layout motion: AnimateFloat(c, target, spec, from...) rebuilds the calling Scope per tick so animated
//     values can drive layout geometry (width, height, padding) when GPU transform bindings are insufficient.
//
// Lifetimes:
//   - Handle, Float, and Color are build-pass values backed by per-frame scratch arenas — do not store reactive Handles/Floats/Colors across frames
//     or mutate them from background goroutines.
//   - *State[T], *Ref, *ScrollState, and *SpringState are persistent controllers retained across frames (goroutine-safe where documented).
//
// Tier 3 — Escape Hatches & Diagnostics:
//   - Custom containers & rendering: Custom (with CustomLayout), Handle.Draw, Handle.DrawOver, Shader, Portal, AnchorTo, Responsive,
//     Handle.Filters, Handle.BackdropFilters, and View/Ctx resource registration
//     (RegisterMaterial, RegisterTexture, UploadImage).
//   - Dev & diagnostics: View.Dev() (inspector, overrides, AuditParity, Diagnostics) and ui/uitest for deterministic virtual-clock testing.
package ui
