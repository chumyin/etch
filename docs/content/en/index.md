+++
title = "Etch — Native Desktop UI in Pure Go"
nav_title = "Home"
description = "Native, cross-platform desktop UI for Go: pure Go from the widgets down to the GPU, on Metal, Direct3D 12, Vulkan and a software renderer."
layout = "landing"
+++

::::hero
+++
title = "Native desktop\nUI in pure Go"
lead = "Real windows and GPU rendering on macOS, Windows and Linux. No Electron, no webview."
install = "go get ekesti.dev/etch"
actions = [
  { label = "Read the docs", to = "/overview" },
]
+++

::blueprint
+++
label = "Etch's layers, from your app down to the platform. Imports only point down, and the headless kit reaches past the layer below to motion, graphics and system services."
grid = [34, 25]
projection = "iso"
origin = [10, 16]
parts = [
  { id = "os", at = [0, 0], size = [8, 8], z = 0, label = "Platform", fill = "solid" },
  { id = "l0", at = [0, 0], size = [8, 8], z = 3, label = "Render graph", fill = "hatch" },
  { id = "l1", at = [0, 0], size = [8, 8], z = 6, label = "Compositor", accent = true },
  { id = "l2", at = [0, 0], size = [8, 8], z = 9, label = "Retained UI", fill = "grid" },
  { id = "l3", at = [0, 0], size = [8, 8], z = 12, label = "Headless kit", fill = "dots" },
  { id = "app", at = [0, 0], size = [8, 8], z = 15, label = "Your app" },
]
wires = [
  { from = "l3", to = "l1", at = [7.3, 2.6], style = "signal" },
  { from = "l3", to = "l0", at = [7.3, 4.6], style = "signal" },
  { from = "l3", to = "os", at = [7.3, 6.6], style = "signal" },
]
notes = [
  { to = "app", at = [20, 5], text = "Builds on any public layer" },
  { to = "l3", at = [20, 8], text = "Accessible widgets, unstyled" },
  { to = "l2", at = [20, 11], text = "Rebuilds only what state touches" },
  { to = "l1", at = [20, 14], text = "Motion, scrolling and hit-testing" },
  { to = "l0", at = [20, 17], text = "Turns the scene into GPU passes" },
  { to = "os", at = [20, 20], text = "Windows, input and system services" },
]
dims = [
  { from = [0.8, 5], to = [0.8, 21], label = "imports only point down", offset = 0 },
]
+++
::

::::

::::chapter
+++
title = "One binary,\nevery desktop"
lead = "Cross-compile from any machine. At startup the app takes the fastest GPU path the system has, and falls back to software."
+++

::blueprint
+++
label = "Go source and Etch build into one binary, which picks Metal, Direct3D 12, Vulkan or software at startup"
grid = [54, 18]
parts = [
  { id = "src", at = [0.5, 2.5], size = [8, 3], label = "main.go", note = "your app" },
  { id = "etch", at = [0.5, 10.5], size = [8, 3], label = "Etch", note = "ui · motion · gfx · kit" },
  { id = "build", at = [12, 6], size = [7.5, 4], label = "go build", note = "any OS, any arch", fill = "solid" },
  { id = "bin", at = [25.5, 5.5], size = [9, 5], label = "app", note = "one static binary", accent = true },
  { id = "gpu", kind = "region", at = [38, 0.5], size = [15.5, 16.5], label = "picked at startup" },
  { id = "metal", at = [39, 1.75], size = [13.5, 3], label = "Metal 3", note = "macOS" },
  { id = "d3d", at = [39, 5.5], size = [13.5, 3], label = "Direct3D 12", note = "Windows" },
  { id = "vk", at = [39, 9.25], size = [13.5, 3], label = "Vulkan 1.3", note = "Linux" },
  { id = "sw", at = [39, 13], size = [13.5, 3], label = "Software", note = "anywhere else", fill = "hatch" },
]
wires = [
  { from = "src.e", to = "build.w" },
  { from = "etch.e", to = "build.w" },
  { from = "build.e", to = "bin.w", label = "cross-compile", style = "signal" },
  { from = "bin.e", to = "metal.w", style = "signal" },
  { from = "bin.e", to = "d3d.w", style = "signal" },
  { from = "bin.e", to = "vk.w", style = "signal" },
  { from = "bin.e", to = "sw.w", style = "dashed" },
]
marks = [
  { kind = "orbit", at = [30, 8], r = 6.4, accent = true },
  { kind = "target", at = [17, 15], r = 0.7 },
  { kind = "cross", at = [10.5, 8] },
  { kind = "cross", at = [23, 1.5] },
]
dims = [
  { from = [25.5, 10.5], to = [34.5, 10.5], label = "nothing else to ship", offset = 2.4, accent = true },
]
+++
::

::::

::::chapter
+++
title = "Smooth without\nwaking your code"
lead = "Springs, transitions, scrolling, hover, press, focus and layout moves all step in the compositor at display rate. Your Go code runs only when state changes, and an idle window draws nothing at all."
+++

::blueprint
+++
label = "Three frames at 120 Hz. A click runs one scope of your code, then the compositor animates and the GPU draws only what changed. A scroll goes straight to the compositor while your code sleeps. Once everything settles, nothing runs and no frame is drawn, and after a few idle seconds the GPU frees its spare memory."
grid = [58, 16]
parts = [
  { kind = "label", at = [0.5, 3.2], size = [7.5, 2], label = "Input" },
  { kind = "label", at = [0.5, 6.2], size = [7.5, 2], label = "Your Go code" },
  { kind = "label", at = [0.5, 9.2], size = [7.5, 2], label = "Compositor" },
  { kind = "label", at = [0.5, 12.2], size = [7.5, 2], label = "GPU" },
  { id = "in1", kind = "bar", at = [9.5, 3.2], size = [3.2, 2], label = "click" },
  { id = "ui1", kind = "bar", at = [12.4, 6.2], size = [5.4, 2], label = "rebuild", note = "one scope" },
  { id = "c1", kind = "bar", at = [17.5, 9.2], size = [4.8, 2], label = "springs", note = "patch scene", accent = true },
  { id = "g1", kind = "bar", at = [21.8, 12.2], size = [3, 2], label = "draw", fill = "solid" },
  { id = "in2", kind = "bar", at = [25.5, 3.2], size = [3.8, 2], label = "scroll" },
  { id = "ui2", kind = "region", at = [29.6, 6.2], size = [10.8, 2], label = "asleep" },
  { id = "c2", kind = "bar", at = [29, 9.2], size = [6.4, 2], label = "scroll, hover", note = "hit-test, step", accent = true },
  { id = "g2", kind = "bar", at = [35, 12.2], size = [5.2, 2], label = "draw", note = "damage only", fill = "solid" },
  { id = "idle", kind = "region", at = [41.6, 2.6], size = [15, 12.2], label = "settled: nothing runs, nothing is drawn" },
  { id = "g3", kind = "bar", at = [46.5, 12.2], size = [9.6, 2], label = "frees spare memory", note = "after a few idle seconds" },
]
wires = [
  { from = "in1.s", to = "ui1.n", style = "signal" },
  { from = "ui1.s", to = "c1.n", style = "signal" },
  { from = "c1.s", to = "g1.n", style = "signal" },
  { from = "in2.s", to = "c2.n", style = "signal" },
  { from = "c2.s", to = "g2.n", style = "signal" },
]
marks = [
  { kind = "axis", at = [9, 2], to = [9, 15.2] },
  { kind = "axis", at = [25, 2], to = [25, 15.2] },
  { kind = "axis", at = [41, 2], to = [41, 15.2] },
  { kind = "axis", at = [57, 2], to = [57, 15.2] },
]
dims = [
  { from = [9, 1.2], to = [25, 1.2], label = "8.3 ms at 120 Hz", offset = 0, accent = true },
  { from = [25, 1.2], to = [41, 1.2], label = "the next frame", offset = 0 },
  { from = [41, 1.2], to = [57, 1.2], label = "and after", offset = 0 },
]
+++
::

::::

::::chapter
+++
title = "Rebuild only\nwhat changed"
lead = "Scopes are what Etch rebuilds. A change to state or to the environment, such as dark mode, re-runs only the scopes that read it. Everything else keeps its nodes, its layout and its GPU segments."
+++

::blueprint
+++
label = "A scope tree. Setting count re-runs only the Counter scope; turning on dark mode re-runs only the Toolbar, which reads the theme; hovering a row animates directly in L1 with no rebuild. The Sidebar, Editor, list rows and Status bar are left as they are."
grid = [56, 18]
parts = [
  { id = "root", at = [0.5, 7.4], size = [7.5, 2.6], label = "Window", note = "root scope" },
  { id = "side", at = [12, 0.6], size = [9.5, 2.6], label = "Sidebar", note = "memo, skipped" },
  { id = "tool", at = [12, 4.6], size = [9.5, 2.6], label = "Toolbar", note = "reads the theme", accent = true },
  { id = "edit", at = [12, 9.4], size = [9.5, 2.6], label = "Editor", note = "left as it is" },
  { id = "stat", at = [12, 14.6], size = [9.5, 2.6], label = "Status bar", note = "left as it is" },
  { id = "count", at = [26.5, 7.6], size = [10, 2.6], label = "Counter", note = "reads count", accent = true },
  { id = "rows", at = [26.5, 11.1], size = [10, 2.6], label = "10,000 rows", note = "keyed list, kept", fill = "hatch" },
  { id = "hover", at = [26.5, 14.6], size = [10, 2.6], label = "Action button", note = "L1 Interactive", fill = "dots" },
  { id = "set", at = [45, 7.6], size = [10.5, 2.6], label = "count.Set(3)", note = "a state change" },
  { id = "env", at = [45, 4.6], size = [10.5, 2.6], label = "Dark mode on", note = "an environment change" },
  { id = "leaf", at = [45, 14.6], size = [10.5, 2.6], label = "Pointer hover", note = "L1 GPU lease" },
]
wires = [
  { from = "root.e", to = "side.w", arrow = false },
  { from = "root.e", to = "tool.w", arrow = false },
  { from = "root.e", to = "edit.w", arrow = false },
  { from = "root.e", to = "stat.w", arrow = false },
  { from = "edit.e", to = "count.w", arrow = false },
  { from = "edit.e", to = "rows.w", arrow = false },
  { from = "stat.e", to = "hover.w", arrow = false },
  { from = "set.w", to = "count.e", label = "re-runs this scope", style = "signal" },
  { from = "env.w", to = "tool.e", label = "re-runs the scopes that read it", style = "signal" },
  { from = "leaf.w", to = "hover.e", label = "GPU spring, no rebuild", style = "dashed" },
]
+++
::

::::

::::chapter
+++
title = "Edit it\nwhile it runs"
lead = "In live mode a host process keeps the window, the GPU and DevTools, and your app runs beside it. Change a value and it is patched in place. Change the code and it builds first, then swaps in with its state, without a flicker."
+++

::blueprint
+++
label = "Live mode over time. The host keeps the window, GPU, DevTools and state for the whole session, and shows frames your app sends it. A changed value is patched into the running app. Changed code builds in the background while the old app keeps running, then the new build swaps in with the same window and state. Changed theme tokens apply with no rebuild."
grid = [56, 18.6]
parts = [
  { kind = "label", at = [0.5, 2.3], size = [7, 2], label = "Host" },
  { kind = "label", at = [0.5, 7.8], size = [7, 2], label = "Your app" },
  { kind = "label", at = [0.5, 11.8], size = [7, 2], label = "Build" },
  { kind = "label", at = [0.5, 15.6], size = [7, 2], label = "You edit" },
  { id = "host", kind = "bar", at = [8, 1.8], size = [47.5, 3], label = "Host process", note = "window, GPU, DevTools and saved state stay up all session", fill = "solid" },
  { id = "v1", kind = "bar", at = [8, 7.6], size = [22, 2.4], label = "Your app", note = "keeps running while it builds" },
  { id = "v2", kind = "bar", at = [33.5, 7.6], size = [22, 2.4], label = "New build", note = "same window, same state", accent = true },
  { id = "build", kind = "bar", at = [19.5, 11.6], size = [11, 2.4], label = "go build", note = "in the background", fill = "hatch" },
  { id = "e1", kind = "bar", at = [8.5, 15.4], size = [8.5, 2.4], label = "Change a value", note = "padding 8 to 12" },
  { id = "e2", kind = "bar", at = [19.5, 15.4], size = [8.5, 2.4], label = "Change the code", note = "add a widget" },
  { id = "e3", kind = "bar", at = [42, 15.4], size = [9.5, 2.4], label = "Change theme tokens", note = "colours, spacing" },
]
wires = [
  { from = "v1.n:0.5", to = "host.s:0.2316", label = "frames", style = "signal" },
  { from = "v2.n:0.5", to = "host.s:0.7684", label = "frames", style = "signal" },
  { from = "e1.n", to = "v1.s:0.2045", label = "patched in place", style = "signal" },
  { from = "e2.n", to = "build.s:0.3864", style = "signal" },
  { from = "build.e", to = "v2.s:0.1", label = "swap", style = "signal" },
  { from = "v1.e", to = "v2.w", label = "state", style = "dashed" },
  { from = "e3.n", to = "v2.s:0.6023", label = "no rebuild", style = "signal" },
]
+++
::

::::

::::chapter
+++
title = "Everything a desktop app needs"
+++

::directory
+++
items = [
  { icon = "app-window", title = "Windows & flyouts", text = "Several windows, popovers and portals, each keeping its size and place.", to = "/guides/core/app-and-windows" },
  { icon = "layout", title = "Layout", text = "Rows, columns, grids and stacks, with boundaries that keep a change local.", to = "/guides/core/layout" },
  { icon = "type", title = "Text & rich text", text = "Shaped text, mixed styles in one paragraph, and input methods for every script.", to = "/guides/core/text-and-rich-text" },
  { icon = "accessibility", title = "Accessibility", text = "Roles, states and actions, read by each platform's screen reader.", to = "/guides/core/input-focus-and-dnd" },
  { icon = "sparkles", title = "Motion", text = "Springs, transitions, tweens and layout moves, stepped by the compositor.", to = "/guides/motion-and-kit/motion" },
  { icon = "panels", title = "Headless kit", text = "Menus, lists, tables, trees, editors and panes that you style yourself.", to = "/guides/motion-and-kit/kit-overview" },
  { icon = "image", title = "Canvas & images", text = "A retained 2D canvas, SVG, PNG and JPEG, all drawn on the GPU.", to = "/guides/graphics-and-shaders/canvas-images-and-svg" },
  { icon = "cpu", title = "Custom shaders", text = "Write WGSL once; it compiles ahead of time for every GPU backend.", to = "/guides/graphics-and-shaders/shaders-wgsl-aot" },
  { icon = "menu", title = "Menus & dialogs", text = "Native menu bars, context menus, file dialogs and the clipboard.", to = "/guides/platform-and-system/menus-dialogs-and-clipboard" },
  { icon = "monitor", title = "Desktop integration", text = "Tray icons, notifications, global hotkeys, the keychain and deep links.", to = "/guides/platform-and-system/shell-and-desktop" },
  { icon = "languages", title = "Localization", text = "Compiled catalogs, plural rules and right-to-left layouts.", to = "/guides/platform-and-system/i18n-and-localization" },
  { icon = "bug", title = "DevTools", text = "Elements, frame timeline, jank and the scope tree, one key away.", to = "/guides/tooling-and-testing/live-mode-and-devtools" },
  { icon = "flask", title = "UI tests", text = "Headless tests that click, type and check the tree, with no window.", to = "/guides/tooling-and-testing/testing-with-uitest" },
  { icon = "terminal", title = "Automation", text = "Drive and probe a running app from the shell with etch ctl.", to = "/guides/tooling-and-testing/ctl-automation-and-probing" },
  { icon = "bot", title = "Agent guide", text = "The import map and hard rules, written for coding agents.", to = "/agent-guide" },
]
+++
::

::::
