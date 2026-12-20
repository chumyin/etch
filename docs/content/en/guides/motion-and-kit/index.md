+++
title = "Motion & L3 Kit"
nav_title = "Motion & L3 Kit"
description = "Display-refresh L1 motion on ChannelBank and seven headless, accessible L3 kit/* widget packages."
badge = "L1 + L3"
collapsed = true
+++

# Motion & L3 Kit

Two opt-in layers sit above L1 and L2 `ui` :badge[60–120+ Hz]{variant="accent"} :badge[Zero L2 Rebuilds]{variant="tip"} :badge[WAI-ARIA]{variant="info"}:

- **L1 Motion & Gestures (`motion`, `ui`)**: Implicit property & FLIP animations (`Handle.Animate`), unified `Handle.Interactive` (hover/press/focus), springs, transitions, tweens, presence, scroll physics, sticky headers, and pan gestures step in the pointer-free :hl[`ChannelBank`]{color="accent" variant="soft"} with zero L2 rebuilds.
- **L3 Headless Kit (`kit/*`)**: Seven unstyled packages (`focus`, `control`, `edit`, `nav`, `collection`, `overlay`, `pane`) supplying WAI-ARIA roles, roving focus, IME editing, virtualization, and OS flyout menus — built exclusively on public APIs (see [L3 Kit Overview](./kit-overview.md)).

## Choosing the Right Primitive

::blueprint
+++
label = "Decision map from interaction need to L1 motion primitive or L3 headless kit package."
grid = [56, 17]
parts = [
  { id = "need", at = [0.5, 7], size = [7, 3], label = "Need", note = "what changes?", fill = "solid" },
  { id = "motion", kind = "region", at = [11.5, 0.8], size = [21.5, 15.2], label = "L1 Motion (zero L2 rebuilds)" },
  { id = "hover", at = [13, 2.3], size = [18.5, 2.4], label = "Handle.Interactive", note = "hover · press · focus" },
  { id = "chan", at = [13, 5.7], size = [18.5, 2.4], label = "Spring / Transition / Tween", note = "ui.Float + h.Bind()", accent = true },
  { id = "pres", at = [13, 9.1], size = [18.5, 2.4], label = "ui.Presence", note = "enter / exit + From" },
  { id = "flip", at = [13, 12.5], size = [18.5, 2.4], label = "Handle.Animate", note = "implicit visual + FLIP" },
  { id = "kit", kind = "region", at = [36, 0.8], size = [19.5, 15.2], label = "L3 Headless Kit (kit/*)" },
  { id = "ctrl", at = [37.5, 2.3], size = [16.5, 2.4], label = "control · edit", note = "inputs, forms, IME" },
  { id = "coll", at = [37.5, 5.7], size = [16.5, 2.4], label = "collection · nav", note = "lists, tables, tabs" },
  { id = "ovl", at = [37.5, 9.1], size = [16.5, 2.4], label = "overlay · focus", note = "modals, menus, roving" },
  { id = "pane", at = [37.5, 12.5], size = [16.5, 2.4], label = "pane", note = "ScrollArea, SplitPane" },
]
wires = [
  { from = "need.e", to = "motion.w", label = "animate", style = "signal" },
  { from = "need.s", to = "kit.s", via = [[4, 16.5], [45.75, 16.5]], label = "widget", style = "dashed" },
]
+++
::

## Guides

### Motion, Transitions & Viewport

:::cards{cols=2}
::card{title="Motion & ChannelBank" href="/guides/motion-and-kit/motion" badge="L1" description="Implicit Handle.Animate, unified Handle.Interactive (hover/press/focus), spring/transition/tween specs, ui.Float + h.Bind(), ReduceMotion, and clock control."}
::
::card{title="Presence & Layout Transitions (FLIP)" href="/guides/motion-and-kit/presence-and-flip" badge="L1" description="Mount/unmount lifecycles with ui.Presence (including declarative From styles) and zero-rebuild implicit visual & 2D FLIP animations via Handle.Animate."}
::
::card{title="Scroll, Pan, Sticky & Panes" href="/guides/motion-and-kit/scroll-and-pan" badge="L1 + L3" description="Inertial Handle.Scroll, sticky headers, Handle.OnPan gestures, and headless ScrollArea / SplitPane."}
::
:::

### L3 Headless Kit

:::cards{cols=2}
::card{title="L3 Kit Overview" href="/guides/motion-and-kit/kit-overview" badge="L3" description="Public-API-only boundary, 4 composition patterns (*Parts, callbacks, Attach*), scope isolation, and ItemKey/RowKey rules."}
::
::card{title="Controls & Text Editing" href="/guides/motion-and-kit/kit-controls-and-edit" badge="kit/control · kit/edit" description="Interactive controls, FormField, ColorPicker, UTF-16 IME TextBuffer/TextInput/TextArea, and NumberInput."}
::
::card{title="Collections & Navigation" href="/guides/motion-and-kit/kit-collections-and-nav" badge="kit/collection · kit/nav" description="Virtualized Listbox, Select, Combobox, Table/GridMode, TreeView, Tabs, spring Segmented, Breadcrumb, and Toolbar."}
::
::card{title="Overlays & Focus Primitives" href="/guides/motion-and-kit/kit-overlays-and-focus" badge="kit/overlay · kit/focus" description="Dialogs, Sheets, Popovers, Tooltips, Menus with OS Flyouts, Toasts, RovingController, SelectionModel, and Typeahead."}
::
:::

## See Also

- [Architecture](../getting-started/architecture.md) — L0 GPU, L1 `Surface`/`ChannelBank`, L2 `ui`, and L3 `kit`
- [Views, Scopes & State](../core/views-scopes-and-state.md) — `ui.State`, `ui.Use`, `ui.Scope`, `ui.Memo`
- [Flyouts & Portals](../core/flyouts-and-portals.md) — `Handle.Portal` and `Ctx.OpenFlyout`
- [Testing with `uitest`](../tooling-and-testing/testing-with-uitest.md) — Deterministic frame stepping and settling
- [API References](../../reference/kit-api.md) — `kit/*`, [`etch`/`ui`](../../reference/etch-and-ui-api.md), and [`motion`/`uitest`](../../reference/motion-and-testing-api.md)
