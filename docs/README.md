# Etch 1.0 Documentation

Welcome to the official documentation for **Etch 1.0** (`github.com/ekesti/etch`) — a native, cross-platform desktop UI framework written in pure Go (**`CGO_ENABLED=0`** across macOS, Windows, and Linux Wayland).

**What Etch Gives You:**
- **Pure-Go native apps with zero CGO:** Direct **Metal**, **Direct3D 12**, **Vulkan 1.3**, and deterministic **Software** rendering plus native OS windows, menus, dialogs, clipboard, accessibility, and system text shaping — no Electron, no webview, and no C compiler.
- **Declarative Go UI with 120+ Hz GPU motion:** Retained UI scopes, reactive `ui.State[T]` bindings, Flex/Wrap/Grid layout, headless accessible `kit/*` widgets, pure-Go AOT `*.etch.wgsl` shaders, and smooth springs/FLIP animations that run without rebuilding Go UI trees.
- **Built-in hot reload, DevTools & headless testing:** Zero-flicker `etch dev --live` reloading, scriptable `etch ctl` live inspection, deterministic headless `ui/uitest` suites in standard `go test`, and pure-Go `.app`/`.exe`/`.deb`/`.tar.gz` packaging.

> [!TIP]
> **Using an AI coding agent?** Start with [`llms.txt`](../llms.txt) (compact task router + token-budgeted doc index), [`AGENTS.md`](../AGENTS.md), and the [AI Agent Guide](agent-guide.md) (canonical import map, anti-hallucination lookup, hard invariants, and autonomous `ui/uitest` + `etch ctl` verification loop).

---

## Reading Paths by Role & Goal

Choose the path that matches what you want to build or understand right now:

1. **New to Etch** — Install Go 1.27.3+ with `CGO_ENABLED=0`, build your first GPU-rendered window, complete a full multi-pane desktop app, bookmark the troubleshooting FAQ, and explore the layered architecture:
   [Installation](getting-started/installation.md) → [Quickstart](getting-started/quickstart.md) → [Notes App Tutorial](getting-started/tutorial-notes-app.md) → [Troubleshooting & FAQ](getting-started/troubleshooting.md) → [Architecture Overview](getting-started/architecture.md)
2. **Building Desktop UIs** — Master `etch.App`, windows & flyouts, retained scopes & reactive state, Flex/Wrap/Grid/Custom layout, wide-gamut styling & themes, input/focus/IME/DnD/accessibility, and native-shaped text:
   [App & Windows](core/app-and-windows.md) → [Views, Scopes & State](core/views-scopes-and-state.md) → [Layout](core/layout.md) → [Styling & Chrome](core/styling-and-chrome.md) → [Input, Focus & DnD](core/input-focus-and-dnd.md) → [Text & Rich Text](core/text-and-rich-text.md) → [Flyouts & Portals](core/flyouts-and-portals.md)
3. **Motion & Headless Kit** — Animate at 120+ Hz with zero UI rebuilds, choreograph enter/exit presence & FLIP transitions, configure GPU scrolling & split panes, and compose accessible L3 `kit/*` widgets:
   [Motion & ChannelBank](motion-and-kit/motion.md) → [Presence & FLIP](motion-and-kit/presence-and-flip.md) → [Scroll, Pan, Sticky & Panes](motion-and-kit/scroll-and-pan.md) → [L3 Kit Overview](motion-and-kit/kit-overview.md) → [Controls & Edit](motion-and-kit/kit-controls-and-edit.md) → [Collections & Nav](motion-and-kit/kit-collections-and-nav.md) → [Overlays & Focus](motion-and-kit/kit-overlays-and-focus.md)
4. **Custom WGSL Shaders & GPU IO** — Draw with retained 2D `ui.Canvas`, embed bitmaps & pure-Go SVGs, author pure-Go AOT `*.etch.wgsl` fragment shaders with typed `Params`, composite zero-copy external video/GPU textures, and tune backend performance:
   [Canvas, Images & SVG](graphics-and-shaders/canvas-images-and-svg.md) → [Custom Shaders & AOT WGSL](graphics-and-shaders/shaders-wgsl-aot.md) → [External Textures & GPU IO](graphics-and-shaders/external-textures-gpu-io.md) → [GPU Backends & Performance](graphics-and-shaders/backends-and-performance.md)
5. **Native OS Integration & i18n** — Integrate native menu bars, file/alert dialogs, clipboard & cross-app drag-and-drop, system tray, notifications, keychain secrets, compiled `i18n` localization, and macOS/Windows/Linux escape hatches:
   [Menus, Dialogs & Clipboard](platform-and-system/menus-dialogs-and-clipboard.md) → [Shell & Desktop Integration](platform-and-system/shell-and-desktop.md) → [Internationalization & Localization](platform-and-system/i18n-and-localization.md) → [Native Platform Escape Hatches](platform-and-system/native-platform.md)
6. **DevTools, Testing & Packaging** — Run zero-flicker two-process hot reload (`etch dev --live`), inspect frames with DevTools & `etch ctl`, write deterministic headless `ui/uitest` suites, and sign/notarize/package releases:
   [CLI Reference](tooling-and-testing/cli-reference.md) → [Live Mode & DevTools](tooling-and-testing/live-mode-and-devtools.md) → [Automation & Probing (`etch ctl`)](tooling-and-testing/ctl-automation-and-probing.md) → [Testing with `ui/uitest`](tooling-and-testing/testing-with-uitest.md)
7. **API Reference** — Look up exact exported package boundaries, ownership & threading rules, and Go signatures across the entire public API:
   [Reference Hub & Conventions](reference/README.md) → [Package Map & Import DAG](reference/packages.md) → [`etch` & `ui` API](reference/etch-and-ui-api.md) → [`motion` & `ui/uitest` API](reference/motion-and-testing-api.md) → [L3 Kit API](reference/kit-api.md) → [Graphics, System, Native & i18n API](reference/gfx-sys-native-api.md)
8. **AI Coding Agents** — Load the minimum-token context first, verify exact Etch 1.0 symbols without hallucinations, avoid silent-bug traps, and run deterministic compile/test/probe verification loops:
   [`llms.txt`](../llms.txt) → [AI Agent Guide](agent-guide.md) → [Package Map & Import DAG](reference/packages.md) → [`etch ctl` Automation](tooling-and-testing/ctl-automation-and-probing.md#agent--ci-verification-quick-recipe)

---

## Architecture at a Glance

Etch separates headless widgets, retained UI, display-rate motion, GPU rendering, and pure-Go OS integration into strict tiers (see [Architecture Overview](getting-started/architecture.md) for the full breakdown):

```mermaid
flowchart TB
    L3["L3 Headless Kit (kit/control, edit, collection, nav, overlay, pane, focus)"]
    L2["L2 Retained UI (ui: View, Ctx, Scopes, State, Layout, Styling, Text, Canvas, Shader)"]
    L1["L1 Motion & Compositor (motion, ChannelBank, Hover Leasing, FLIP, Scroll, HitIndex)"]
    L0["L0 GPU Scene & RDG (Metal 3.0+ / Direct3D 12 / Vulkan 1.3 / Software)"]
    OS["Zero-CGO OS, Text & i18n (etch, sys/*, native/*, gfx/text, i18n)"]
    Tools["Toolchain & Testing (etch dev --live, DevTools, etch ctl, etch shaders, ui/uitest)"]

    L3 --> L2
    L2 --> L1
    L1 --> L0
    L2 --> OS
    L0 --> OS
    Tools -.-> L2
    Tools -.-> L1
    Tools -.-> L0
```

---

## Feature-to-Docs Quick Finder

Jump directly from a real development task to the exact conceptual guide and API reference section:

| Task / Goal | Guide | API Reference |
| :--- | :--- | :--- |
| Install Go 1.27.3+, `etch` CLI & `etch.json` | [Installation & Environment Setup](getting-started/installation.md) | [CLI Reference](tooling-and-testing/cli-reference.md#project-manifest-etchjson) |
| Build your first Etch window & counter | [Quickstart](getting-started/quickstart.md) | [`etch` & `ui` API](reference/etch-and-ui-api.md#package-etch) |
| Study a complete multi-pane desktop app | [Notes App Tutorial](getting-started/tutorial-notes-app.md) | [Package Map & Import DAG](reference/packages.md) |
| Troubleshoot scroll, 0px boxes, stale UI & dev warnings | [Troubleshooting & FAQ](getting-started/troubleshooting.md) | [Dev Warning Reference](getting-started/troubleshooting.md#6-dev-warning-reference) |
| Run background HTTP/DB work (`ui.Task`, `State.Set`, `view.Post`) | [Action-Triggered Async Work](core/views-scopes-and-state.md#action-triggered-async-work-save--refresh) · [Main-Thread Dispatch](core/app-and-windows.md#main-thread-dispatch-rules-runonmain-update-invalidate) | [Reactive State](reference/etch-and-ui-api.md#reactive-state--context-cascade) · [View & Lifecycle](reference/etch-and-ui-api.md#view-ctx-scopes-identity--lifecycle) |
| Embed `//go:embed` PNG/JPEG images, SVGs & fonts | [Embedded Raster Assets](graphics-and-shaders/canvas-images-and-svg.md#embedded-raster-assets-goembed-png--jpeg) · [Text & Rich Text](core/text-and-rich-text.md) | [Drawing, Images & SVG](reference/etch-and-ui-api.md#drawing-images-svg-external-textures--shaders) · [`gfx/svg`](reference/gfx-sys-native-api.md#package-gfxsvg) |
| Switch Light/Dark themes & custom design tokens | [Light/Dark Theme Switching & Tokens](core/styling-and-chrome.md#lightdark-theme-switching--custom-design-tokens) | [`sys/theme`](reference/gfx-sys-native-api.md#package-systheme) · [Reactive State & Context](reference/etch-and-ui-api.md#reactive-state--context-cascade) |
| Build validated forms & accessible inputs | [Validated Form Recipe](motion-and-kit/kit-controls-and-edit.md#complete-recipe-validated-form) | [`kit/control`](reference/kit-api.md#package-kitcontrol) · [`kit/edit`](reference/kit-api.md#package-kitedit) |
| Build multi-view navigation, sidebar routing & back/forward stack | [Multi-View Navigation & Routing](motion-and-kit/kit-collections-and-nav.md#multi-view-navigation-sidebar-routing--backforward-stack) | [`kit/nav`](reference/kit-api.md#package-kitnav) · [`kit/pane`](reference/kit-api.md#package-kitpane) |
| Manage windows, DPI screens & state persistence | [Application Lifecycle & Windows](core/app-and-windows.md) | [`Window`, `WindowOptions` & `WindowState`](reference/etch-and-ui-api.md#window-windowoptions-content--windowstate) |
| Build OS popovers, menus, modals & tooltips | [Flyouts & Portals](core/flyouts-and-portals.md) · [Overlays & Focus](motion-and-kit/kit-overlays-and-focus.md) | [`Flyouts`](reference/etch-and-ui-api.md#flyouts-newflyout-flyoutoptions-placement) · [`kit/overlay`](reference/kit-api.md#package-kitoverlay) |
| Isolate rebuilds, manage state & unmount cleanup | [Views, Scopes & State](core/views-scopes-and-state.md) | [View, Scopes & Lifecycle](reference/etch-and-ui-api.md#view-ctx-scopes-identity--lifecycle) · [Reactive State](reference/etch-and-ui-api.md#reactive-state--context-cascade) |
| Build Flex, Wrap, Grid, Sticky & virtualized layouts | [Layout](core/layout.md) | [Layout, Sizing, Grid & Viewport](reference/etch-and-ui-api.md#layout-sizing-grid-sticky-portals--viewport) |
| Style colors, gradients, squircles, blur & glass | [Styling & Chrome](core/styling-and-chrome.md) | [Styling, Colors & Materials](reference/etch-and-ui-api.md#styling-colors-chrome-filters--materials) |
| Handle keyboard shortcuts, focus traps, IME & DnD | [Input, Focus, IME, DnD & Accessibility](core/input-focus-and-dnd.md) | [Input, Focus, DnD & Accessibility](reference/etch-and-ui-api.md#input-focus-shortcuts-dnd-ime--accessibility) |
| Render rich text, selectable copy & custom shaping | [Text & Rich Text](core/text-and-rich-text.md) | [Text & Rich Text](reference/etch-and-ui-api.md#text--rich-text) · [`gfx/text`](reference/gfx-sys-native-api.md#package-gfxtext) |
| Animate springs, tweens & zero-cost hover states | [Motion & L1 ChannelBank](motion-and-kit/motion.md) | [`motion`](reference/motion-and-testing-api.md#package-motion) · [Motion & Scroll](reference/etch-and-ui-api.md#motion-presence-flip-scroll-pan--flyouts) |
| Animate enter/exit & FLIP layout transitions | [Presence & Layout Transitions (FLIP)](motion-and-kit/presence-and-flip.md) | [Motion, Presence & FLIP](reference/etch-and-ui-api.md#motion-presence-flip-scroll-pan--flyouts) |
| Add inertial scroll, pan gestures & split panes | [Scroll, Pan, Sticky & Panes](motion-and-kit/scroll-and-pan.md) | [`kit/pane`](reference/kit-api.md#package-kitpane) |
| Use headless buttons, sliders, inputs, tables & trees | [Controls & Edit](motion-and-kit/kit-controls-and-edit.md) · [Collections & Nav](motion-and-kit/kit-collections-and-nav.md) | [`kit/control`](reference/kit-api.md#package-kitcontrol) · [`kit/edit`](reference/kit-api.md#package-kitedit) · [`kit/collection`](reference/kit-api.md#package-kitcollection) · [`kit/nav`](reference/kit-api.md#package-kitnav) |
| Draw custom 2D vector charts, images & SVGs | [Canvas, Images & SVG](graphics-and-shaders/canvas-images-and-svg.md) | [Drawing, Images & SVG](reference/etch-and-ui-api.md#drawing-images-svg-external-textures--shaders) · [`gfx/svg`](reference/gfx-sys-native-api.md#package-gfxsvg) |
| Write a custom GPU shader (`*.etch.wgsl`) | [Custom Shaders & AOT WGSL](graphics-and-shaders/shaders-wgsl-aot.md) | [`gfx/gpu`](reference/gfx-sys-native-api.md#package-gfxgpu) · [`etch shaders`](tooling-and-testing/cli-reference.md#etch-shaders) |
| Composite live video or zero-copy external GPU textures | [External Textures & GPU IO](graphics-and-shaders/external-textures-gpu-io.md) | [`gfx/gpu`](reference/gfx-sys-native-api.md#package-gfxgpu) · [`native/*`](reference/gfx-sys-native-api.md#os-specific-escape-hatches-native) |
| Add a native menu bar, file dialog or clipboard watch | [Menus, Dialogs & Clipboard](platform-and-system/menus-dialogs-and-clipboard.md) | [`sys/menu`](reference/gfx-sys-native-api.md#package-sysmenu) · [`sys/dialog`](reference/gfx-sys-native-api.md#package-sysdialog) · [`sys/clipboard`](reference/gfx-sys-native-api.md#package-sysclipboard) |
| Add system tray, notifications, hotkeys or keychain | [Shell & Desktop Integration](platform-and-system/shell-and-desktop.md) | [`sys/shell`](reference/gfx-sys-native-api.md#package-sysshell) · [`sys/paths`](reference/gfx-sys-native-api.md#package-syspaths) · [`sys/theme`](reference/gfx-sys-native-api.md#package-systheme) |
| Localize text, plurals & live RTL switching | [Internationalization & Localization](platform-and-system/i18n-and-localization.md) | [`i18n`](reference/gfx-sys-native-api.md#package-i18n) · [`sys/locale`](reference/gfx-sys-native-api.md#package-syslocale) |
| Use macOS Liquid Glass, Windows Mica or Vulkan handles | [Native Platform Escape Hatches](platform-and-system/native-platform.md) | [`native/macos`](reference/gfx-sys-native-api.md#package-nativemacos) · [`native/windows`](reference/gfx-sys-native-api.md#package-nativewindows) · [`native/linux`](reference/gfx-sys-native-api.md#package-nativelinux) |
| Debug frame jank, dirty rects & GPU passes | [Live Mode & DevTools](tooling-and-testing/live-mode-and-devtools.md) · [`etch ctl` Probing](tooling-and-testing/ctl-automation-and-probing.md) · [Backends & Performance](graphics-and-shaders/backends-and-performance.md) | [`DevView`](reference/etch-and-ui-api.md#dev--diagnostics-devview) |
| Test UI headlessly with virtual clocks & goldens | [Testing with `ui/uitest`](tooling-and-testing/testing-with-uitest.md) | [`ui/uitest`](reference/motion-and-testing-api.md#package-uiuitest) |
| Ship & CI/CD: build, sign, notarize & package `.app` / `.exe` / `.deb` | [End-to-End Shipping Checklist](tooling-and-testing/cli-reference.md#end-to-end-shipping-checklist-macos--windows--linux) · [CI/CD Runner Matrix](tooling-and-testing/cli-reference.md#cicd-runner--tooling-requirements-matrix) | [CLI Reference (`etch build`)](tooling-and-testing/cli-reference.md#etch-build) · [Cross-Compile Matrix](getting-started/installation.md#5-cross-compilation-matrix) |
| AI coding agent workflow, anti-hallucination rules & verification loop | [AI Agent Guide](agent-guide.md) · [`llms.txt`](../llms.txt) | [Package Map & Import DAG](reference/packages.md) · [Agent/CI Probing](tooling-and-testing/ctl-automation-and-probing.md#agent--ci-verification-quick-recipe) |

---

## Complete Section & Page Directory

Every guide and reference page in the Etch 1.0 documentation tree:

### AI Agent Entrypoint
- [AI Agent Guide](agent-guide.md) — Canonical import map, anti-hallucination lookup table, consolidated hard invariants & silent-bug traps, and autonomous build/test/probe verification playbook (also see [`llms.txt`](../llms.txt) and [`AGENTS.md`](../AGENTS.md))

### 1. [Getting Started](getting-started/README.md)
- [Getting Started Hub](getting-started/README.md) — Learning path overview and prerequisites
- [Installation & Environment Setup](getting-started/installation.md) — Go 1.27.3+, `CGO_ENABLED=0`, platform runtimes (incl. Linux Wayland), `etch` CLI, and cross-compilation
- [Quickstart](getting-started/quickstart.md) — Minimal 25-line counter upgraded to production polish with dark mode, `kit/control`, motion, menus, and hot reload
- [Tutorial: Build a Multi-Pane Notes App](getting-started/tutorial-notes-app.md) — Complete end-to-end app covering scopes, `kit/*`, motion/FLIP, menus, `ui/uitest`, bundling, plus optional `i18n` and `.etch.wgsl` shader extensions
- [Troubleshooting & FAQ](getting-started/troubleshooting.md) — Fast fixes for scroll containers, 0px/overflowing boxes, stale UI updates, state/focus resets, blank windows, and all 6 runtime `DevWarning` codes
- [Architecture Overview](getting-started/architecture.md) — Semantic tier DAG, frame lifecycle, L0 GPU/RDG, L1 `ChannelBank`, L2 arena UI, L3 `kit`, and pure-Go platform bindings

### 2. [Core App & UI](core/README.md)
- [Core App & UI Hub](core/README.md) — Mental map of `etch` and `ui`
- [Application Lifecycle and Windows](core/app-and-windows.md) — `etch.App`, `etch.Window`, `WindowState`, `etch.Screen`, main-thread dispatch (`view.Post` vs `win.Update`), teardown & panic contracts
- [Flyouts and Portals](core/flyouts-and-portals.md) — OS-backed `etch.NewFlyout` / `c.OpenFlyout` windows vs. in-window `ui.Portal`, anchoring, and focus-trap edge cases
- [Views, Scopes, and State](core/views-scopes-and-state.md) — Retained arena, `ui.Scope`/`ui.Memo`, `ui.State[T]`, `ui.Use` cleanup, `ui.For`, `ui.Provide`/`ContextKey.Get`, `ui.Ref`, `ui.Task`, timers, and thread-safety matrix
- [Layout](core/layout.md) — Box model, sizing (`Auto`/`Hug`/`Fill`/`Flex`/`Pct`), Flex (`Row`/`Col`), `Wrap`, `Grid`, `ZStack`/`Float`, `Sticky`, `ui.Custom`, `ui.Responsive`, and `ui.Viewport` vs `ui.For`
- [Styling and Chrome](core/styling-and-chrome.md) — Extended-sRGB/P3/Oklch colors, gradient brushes, borders, squircles, shadows, filters, `ui.Material`, and Light/Dark theme switching with custom design tokens
- [Input, Focus, IME, Drag & Drop, and Accessibility](core/input-focus-and-dnd.md) — Pointer/keyboard routing, shortcuts, focus scopes/traps, IME `TextInput` edge cases, DnD, and `ui.Access`
- [Text and Rich Text](core/text-and-rich-text.md) — `ui.Text`, `ui.TextState`, `ui.RichText`, `Handle.Selectable`, and `gfx/text` native platform shaping

### 3. [Motion & L3 Kit](motion-and-kit/README.md)
- [Motion & L3 Kit Hub](motion-and-kit/README.md) — Decision guide for animation and headless widget primitives
- [Motion & L1 ChannelBank](motion-and-kit/motion.md) — Zero-rebuild display-rate motion, `motion` specs, `ui.Float` expressions, `Handle.Interactive` hover leasing, `ReduceMotion`, and pitfalls checklist
- [Presence & Layout Transitions (FLIP)](motion-and-kit/presence-and-flip.md) — Mount/unmount animations with `ui.Presence` and L1 FLIP choreography with `Handle.LayoutTransition`
- [Scroll, Pan, Sticky & Panes](motion-and-kit/scroll-and-pan.md) — GPU-bound inertial scroll, `Handle.Sticky`, `Handle.OnPan`, scrollport sizing traps, and `kit/pane` (`ScrollArea`, `SplitPane`)
- [L3 Kit Overview](motion-and-kit/kit-overview.md) — Headless philosophy, public-API-only boundary, `*Parts` slot styling, `ui.Scope` isolation, and WAI-ARIA guarantees
- [Controls (`kit/control`) & Text Editing (`kit/edit`)](motion-and-kit/kit-controls-and-edit.md) — Buttons, toggles, sliders, validated forms, color pickers, and `TextBuffer`/`TextInput`/`TextArea`/`NumberInput`
- [Collections (`kit/collection`) & Navigation (`kit/nav`)](motion-and-kit/kit-collections-and-nav.md) — `Listbox`, `Select`, `Combobox`, `Table`/`GridMode`, `TreeView`, `Tabs`, `Segmented`, `Breadcrumb`, `Toolbar`, and multi-view sidebar routing
- [Overlays (`kit/overlay`) & Focus Primitives (`kit/focus`)](motion-and-kit/kit-overlays-and-focus.md) — `Dialog`, `AlertDialog`, `Sheet`, `Popover`, `Tooltip`, `Menu`/`ContextMenu`/`MenuBar` (`Flyout`), `Toaster`, roving focus, selection, and typeahead

### 4. [Graphics, Shaders & GPU IO](graphics-and-shaders/README.md)
- [Graphics, Shaders & GPU IO Hub](graphics-and-shaders/README.md) — Pipeline overview and choosing the right graphics primitive
- [Canvas, Images & SVG](graphics-and-shaders/canvas-images-and-svg.md) — Retained `ui.Canvas` drawing, `//go:embed` images (`ui.AsyncImage` & `UploadImage`), pure-Go `gfx/svg`, and `gfx/geom`
- [Custom Shaders & AOT WGSL](graphics-and-shaders/shaders-wgsl-aot.md) — Pure-Go `gogpu/naga` AOT `*.etch.wgsl` pipeline, directives, typed `struct Params`, `gpu.ShaderAsset`, `WithSoftware`, `gpu.MaterialDesc`, and runtime failure pitfalls
- [External Textures & GPU IO](graphics-and-shaders/external-textures-gpu-io.md) — Zero-copy `RegisterTexture`/`UpdateTexture`, RGBA/BGRA/NV12/I420 formats, native handles & fences, and shader sampling (`Tex0..Tex3`)
- [GPU Backends & Performance](graphics-and-shaders/backends-and-performance.md) — Metal TBDR vs. D3D12/Vulkan IMR RDG lowering, 60/120/240 Hz frame-budget triage, profiling loop, device-loss recovery, and residency observability

### 5. [Platform, System Services & Localization](platform-and-system/README.md)
- [Platform, System & Localization Hub](platform-and-system/README.md) — Zero-CGO `sys/*`, `i18n`, `native/*` conventions, and consolidated cross-platform OS parity matrix
- [Menus, Dialogs & Clipboard](platform-and-system/menus-dialogs-and-clipboard.md) — Native `sys/menu` vs `kit/overlay` menus, `sys/dialog`, rich/watched `sys/clipboard`, and `sys/transfer` DnD payloads
- [Shell & Desktop Integration](platform-and-system/shell-and-desktop.md) — `sys/shell` (tray, notifications, deep links, single-instance, power/network, keychain, hotkeys), `sys/paths`, `sys/theme`, and `sys/spelling`
- [Internationalization & Localization](platform-and-system/i18n-and-localization.md) — `etch i18n` compiled catalogs, CLDR plurals, number/date formatting, pseudo-localization, `sys/locale`, and live RTL switching
- [Native Platform Escape Hatches & Input Types](platform-and-system/native-platform.md) — `native/macos` (Vibrancy/Liquid Glass, Dock, Metal/IOSurface), `native/windows` (Mica/Acrylic, JumpList, ThumbBar), `native/linux` (Vulkan/DMA-BUF), and `sys/input`

### 6. [Tooling, DevTools & Testing](tooling-and-testing/README.md)
- [Tooling, DevTools & Testing Hub](tooling-and-testing/README.md) — End-to-end toolchain architecture, quick workflows, and agent/CI verification recipe
- [CLI Reference (`etch`)](tooling-and-testing/cli-reference.md) — All 12 `etch` commands, `etch.json` manifest schema, shipping checklist, CI/CD runner matrix, and `ETCH_*` environment variables
- [Live Mode & DevTools Workbench](tooling-and-testing/live-mode-and-devtools.md) — `etch dev` vs `etch dev --live` decision table, Tier 0/1/2/3 reload, `StateVault`, DevTools Workbench tabs (`F12`), and `DevWarning` codes
- [Automation, Control Plane & Probing (`etch ctl`)](tooling-and-testing/ctl-automation-and-probing.md) — Scriptable live inspection, `chain` verification gate, `input` synthesis, `audit`, `pixel` X-Ray, `rule` triggers, and `screenshot`
- [Testing with `ui/uitest`](tooling-and-testing/testing-with-uitest.md) — Headless `TestView`, node queries, synthetic events, virtual clocks & motion settling, `MockFlyoutHost`, `DevWarning` assertions, and golden-image testing

### 7. [API Reference](reference/README.md)
- [API Reference Hub & Conventions](reference/README.md) — Ownership/lifetimes, thread safety, panic & teardown contracts, handle validity, zero-value defaults, DIP vs. physical pixels, and 1.0 stability table
- [Package Map & Import Rules](reference/packages.md) — Complete public package index and `TestSemanticTierImportDAG` boundary rules
- [Core & UI API Reference](reference/etch-and-ui-api.md) — Exported symbols for `etch` and `ui`
- [Motion & UITest API Reference](reference/motion-and-testing-api.md) — Exported symbols for `motion` and `ui/uitest`
- [L3 Kit API Reference](reference/kit-api.md) — Exported symbols for all 7 `kit/*` packages
- [Graphics, System, Native & i18n API Reference](reference/gfx-sys-native-api.md) — Exported symbols for `gfx/*`, `sys/*`, `native/*`, and `i18n`
