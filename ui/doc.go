// Package ui provides Etch's declarative, retained-arena UI layer (L2).
//
// L2 is organized around a 3-tier mental model so everyday code stays compact
// while animations, scroll, and large dynamic trees remain allocation-free:
//
// Tier 1 — Everyday 90% (Primitives, Layout, Styling, State):
//   - View construction: ui.New(root, opts...) returns a *View whose Content() attaches directly to etch.WindowOptions or etch.FlyoutOptions.
//   - Containers & leaves: Box, Row, Col, Wrap, ZStack, Grid, Spacer, Text, Image, Texture, RichText, SVG.
//   - Lexical identity: Key(c, k, fn) for conditional/reordered siblings; For(c, items, keyFn, rowFn) and ForN(c, count, rowFn) for memoized virtualized lists.
//   - Reactive state & retained slots: Use[T](c, init...), UseState(c, v), NewState(v); State[T], Ref, and ScrollState are zero-value embeddable.
//   - Direct targeting: ui.Use[ui.Ref](c) or &ui.Ref{} attached via h.Ref(ref) for goroutine-safe Ref.Focus, Ref.Blur, Ref.ScrollIntoView, Ref.RequestDraw, and targeted focus queries Ref.IsFocused(c) / Ref.IsFocusVisible(c) / Ref.FocusWithin(c).
//   - Plain-value styling: immutable Size constants Auto/Hug/Fill plus Px/Pct/Flex, PadAll/PadXY/PadTRBL/PadStart/PadEnd,
//     Center/Cross/Align, Stroke/StrokeSides, NoWrap/Truncate, FontSize/Weight/TextStyle, Opacity(float32),
//     Translate/Scale/Rotate, wide-color Color (RGBA, Hex, ParseHex, DisplayP3, Oklch, Transparent), Material (MaterialNativeGlass,
//     MaterialFrosted, MaterialShader), and GPU-animated Handle.Interactive.
//   - Composable input handlers & shortcuts: OnClick, OnHover, OnKeyDown, OnPointerDown, OnPan, OnUnmount,
//     and OnWindowShortcut (modal- and text-input-aware window shortcut).
//
// Tier 2 — Scale & Zero-Rebuild Channels (Animation, Scroll, Context, Subtrees):
//   - Subtree boundaries: Scope(c, fn) isolates inner State updates while still accepting fresh parent props;
//     Memo[P comparable](c, props, fn) memoizes subtrees when props and inner State/Context/Focus/Env are unchanged.
//   - Environment cascade: NewContext, Provide, ContextKey.Get (built-in EnvDisabled(), EnvTextStyle(), EnvFg(),
//     WithTextStyle); c.Env(), c.TextScale(), and c.HighContrast() auto-subscribe child scopes.
//   - GPU-bound zero-rebuild motion: Spring(c, target, spec, from...), Transition(c, target, spec, from...), Presence,
//     LayoutTransition, and h.Bind().Opacity / Radius / BorderWidth / BorderOpacity / TranslateX / TranslateY /
//     Scale / ScaleX / ScaleY / Rotate / Width / Height drive L1 tracks directly on the GPU without Go rebuilds.
//   - Scope-rebuilding layout motion: AnimateFloat(c, target, spec, from...) rebuilds the calling Scope per tick so animated
//     values can drive layout geometry (width, height, padding) when GPU transform bindings are insufficient.
//
// Lifetimes:
//   - Handle, Float, and Color are build-pass values backed by per-frame scratch arenas — do not store reactive Handles/Floats/Colors across frames
//     or mutate them from background goroutines.
//   - *State[T], *Ref, and *ScrollState are zero-value embeddable persistent controllers retained across frames (goroutine-safe where documented).
//
// Tier 3 — Escape Hatches & Diagnostics:
//   - Custom containers & rendering: Custom (with CustomLayout), Handle.Draw, Handle.DrawOver, Shader, Handle.Portal,
//     Handle.Filters, Handle.BackdropFilters, and View/Ctx.Resources() resource registration
//     (RegisterMaterial, RegisterTexture, UploadImage).
//   - Dev & diagnostics: View.Dev() (inspector, overrides, AuditParity, Diagnostics) and ui/uitest for deterministic virtual-clock testing.
package ui
