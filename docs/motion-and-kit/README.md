[Etch Docs](../README.md) › **Motion & L3 Kit**

# Motion & L3 Kit

Etch separates **display-refresh animation** and **headless component behavior** into two clean, opt-in layers built on top of the L1 runtime and L2 `ui` core:

- **L1 Motion & Gestures (`motion`, `ui`)**: Springs, tweens, choreography transitions, hover leasing, enter/exit presence, declarative FLIP layout transitions, inertial scrolling, sticky headers, and pan gestures run directly inside L1's pointer-free `ChannelBank` at native display refresh (60–120+ Hz) with **zero L2 rebuilds**.
- **L3 Headless Kit (`kit/*`)**: Seven composable, zero-theme packages (`kit/focus`, `kit/control`, `kit/edit`, `kit/nav`, `kit/collection`, `kit/overlay`, `kit/pane`) that provide complete WAI-ARIA accessibility, keyboard navigation, focus management, IME text editing, virtualization, and OS flyout menus while leaving 100% of visual design to your application.

---

## Guides in This Section

### Motion, Transitions & Viewport Navigation

| Guide | What You'll Learn |
| --- | --- |
| [Motion & ChannelBank](motion.md) | Why `ChannelBank` animates at display refresh with zero L2 rebuilds; `motion` specs & steppers (`SpringSpec`, `TweenSpec`, `TransitionSpec`, `ScrollSpec`); `ui.Float` channels, expression graphs, color mixing, canonical `Handle.Interactive` / `InteractiveOpts` hover leasing, `Group`/`HoverFloat`, `ReduceMotion`, deterministic clock testing, and production pitfalls. |
| [Presence & Layout Transitions (FLIP)](presence-and-flip.md) | Mount/unmount animations with `ui.Presence` (`PresenceSpec`, `PresenceState`, `KeepMounted`, `SkipInitialEnter`, settle-driven cleanup) and declarative L1 FLIP position/size choreography with `Handle.LayoutTransition` (`LayoutTransitionOpts`, retargeting, and scroll/resize pitfalls). |
| [Scroll, Pan, Sticky & Panes](scroll-and-pan.md) | GPU-bound inertial scrolling (`Handle.Scroll`, `ui.ScrollState`, bounded scrollports & `1e6` DIP rules, rubber-band bounce, snap points, `ScrollIntoView`), canonical `Handle.Sticky` headers, drag-to-pan gestures (`Handle.OnPan`), `kit/pane` (`ScrollArea` and `SplitPane`), and production pitfalls (`ScrollState` thread-safety, `ui.Viewport` vs `ui.For`). |

### L3 Headless Kit

| Guide | What You'll Learn |
| --- | --- |
| [L3 Kit Overview](kit-overview.md) | Headless design philosophy, strict public-API-only dependency boundary, styling patterns (`Handle` chaining, lazy `*Parts` slot builders, `Attach*` decorators), `ui.Boundary` scope isolation, generic `[T any]` `ItemKey`/`RowKey` identity rules, and keyboard/accessibility architecture. |
| [Controls & Text Editing](kit-controls-and-edit.md) | Complete guide and styled recipes for `kit/control` (`Button`, `ToggleButton`, `Link`, `Checkbox`, `Toggle`, `Switch`, `CheckboxGroup`, `RadioGroup`, `Slider`, `RangeSlider`, `Progress`, `Meter`, `Disclosure`, `Accordion`, `FormField`, `ColorPicker`), `kit/edit` (`TextBuffer`, `TextInput`, `TextArea`, `NumberInput`), and a complete Validated Form recipe. |
| [Collections & Navigation](kit-collections-and-nav.md) | Complete guide and recipes for `kit/collection` (`Listbox`, `Select`, `Combobox`, `Table` & `GridMode`, `TreeView`, `ui.Viewport` virtualization), `kit/nav` (`Tabs`, `Segmented`, `Breadcrumb`, `Toolbar`), and Multi-View Navigation / Sidebar Routing with Back/Forward history. |
| [Overlays & Focus Primitives](kit-overlays-and-focus.md) | Complete guide and recipes for `kit/overlay` (`Dialog`, `AlertDialog`, `Sheet`, `Popover`/`AttachPopover`, `Tooltip`/`AttachTooltip`/`ProvideTooltipGroup`, `Menu`, `ContextMenu`/`AttachContextMenu`, `MenuBar`, OS-backed `MenuFlyout` windows, `ToastStore` & `Toaster`) and `kit/focus` (`RovingController`, `DismissReason`, `HoverDelayGroup`, `SelectionModel[T]`, `Typeahead`). |

---

## Choosing the Right Primitive

```mermaid
flowchart TD
    A["What are you building?"] --> B{"Animating a property?"}
    B -- "Hover style (Bg/Fg/Border/Opacity)" --> C["Handle.Interactive / InteractiveOpts"]
    B -- "Driven by state change" --> D["ui.Spring / ui.Transition / ui.Tween / ui.Pulse"]
    B -- "Mount / Unmount animation" --> E["ui.Presence"]
    B -- "Layout position or size change" --> F["Handle.LayoutTransition (FLIP)"]
    A --> G{"Building a UI widget?"}
    G -- "Buttons, toggles, sliders, forms, colors" --> H["kit/control"]
    G -- "Single/multi-line text or numeric input" --> I["kit/edit"]
    G -- "Lists, dropdowns, tables, trees" --> J["kit/collection"]
    G -- "Tabs, segmented, breadcrumbs, toolbars" --> K["kit/nav"]
    G -- "Dialogs, popovers, tooltips, menus, toasts" --> L["kit/overlay"]
    G -- "Scrollbars & resizable split panes" --> M["kit/pane"]
    G -- "Custom accessible widget" --> N["kit/focus + ui"]
```

---

## See Also

- [Architecture](../getting-started/architecture.md) — How L0 GPU, L1 `Surface`/`ChannelBank`, L2 `ui`, and L3 `kit` fit together
- [Views, Scopes & State](../core/views-scopes-and-state.md) — `ui.State`, `ui.Use`, `ui.Boundary`, and fine-grained reactivity
- [Flyouts & Portals](../core/flyouts-and-portals.md) — Underlying `ui.Portal` and `Ctx.OpenFlyout` primitives used by `kit/overlay`
- [Input, Focus & Drag-and-Drop](../core/input-focus-and-dnd.md) — Focus scopes, pointer capture, and event routing
- [Testing with `uitest`](../tooling-and-testing/testing-with-uitest.md) — Deterministic frame stepping, motion settling, and accessibility assertions
- [Kit API Reference](../reference/kit-api.md) — Compact signature reference for all `kit/*` packages
- [Etch & UI API Reference](../reference/etch-and-ui-api.md) — Compact signature reference for `etch` and `ui`
- [Motion & UITest API Reference](../reference/motion-and-testing-api.md) — Compact signature reference for `motion` and `ui/uitest`
