[Etch Docs](../README.md) › [Getting Started](./README.md)

# Quickstart

In this guide you will go from an empty folder to a running, GPU-rendered desktop application in pure Go—starting with a **25-line minimal counter** using just `etch` and `ui`, then upgrading it with production polish (dark mode, accessible buttons, smooth hover animations, native menus, and shortcuts), live hot-reload with [`etch dev`](../tooling-and-testing/live-mode-and-devtools.md), and a release build with [`etch build`](../tooling-and-testing/cli-reference.md#etch-build).

Before starting, make sure you have Go 1.27.3+ and the `etch` CLI installed ([Installation & Setup](installation.md)).

---

## 1. Create the Module

Create a new directory and add `github.com/ekesti/etch`:

```sh
mkdir counter-app && cd counter-app
go mod init example.com/counter-app
go get github.com/ekesti/etch
```

---

## 2a. Minimal 25-Line Counter (`etch` + `ui`)

Every Etch app follows the same three-part structure:

1. **Application lifecycle ([`etch.App`](../core/app-and-windows.md))**: Create your windows inside `etch.App.WhenReady`, then call `etch.App.Run()` as the final statement of `main()`.
2. **Retained view (`ui.New`)**: Pass a root builder function `func(c *ui.Ctx)` to `ui.New`, then attach `view.Content()` to `etch.WindowOptions.Content`.
3. **Reactive state (`ui.State[T]`)**: Read state inside builders with `st.Get(c)` to subscribe; mutate state from any event handler or goroutine with `st.Set(v)` or `st.Update(fn)`.

Create `main.go`:

```go
package main

import (
	"fmt"
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	count := ui.NewState(0)

	view := ui.New(func(c *ui.Ctx) {
		ui.Col(c).Fill().Center().Gap(16).Bg(ui.Hex(0xF8FAFC)).Body(func() {
			ui.Text(c, fmt.Sprintf("Count: %d", count.Get(c))).FontSize(36).Weight(700).Fg(ui.Hex(0x0F172A))
			ui.Box(c).PadXY(18, 10).Bg(ui.Hex(0x4F46E5)).Radius(10).
				OnClick(func(*ui.InputEvent) { count.Set(count.Peek() + 1) }).
				Body(func() { ui.Text(c, "Increment +1").FontSize(14).Weight(600).Fg(ui.Hex(0xFFFFFF)) })
		})
	})

	etch.App.WhenReady(func() {
		if _, err := etch.NewWindow(etch.WindowOptions{Title: "Counter", Width: 360, Height: 240, Content: view.Content()}); err != nil {
			log.Fatal(err)
		}
	})
	log.Fatal(etch.App.Run())
}
```

Run it right away with:

```sh
etch dev
```

You now have a native, GPU-rendered desktop window that responds to clicks and automatically hot-reloads whenever you save `main.go`.

---

## 2b. Production Polish

Now let's upgrade `main.go` to a polished desktop app with:

- **Automatic Light/Dark theming** (`c.Env().Dark` + `BackgroundColor: "light-dark(...)"` to eliminate startup flash)
- **Fine-grained rebuild isolation** (`ui.Scope` so clicking `+` updates only the number, never the outer card)
- **Accessible headless buttons** (`kit/control.Button` for keyboard `Enter`/`Space`, focus, cursor, and ARIA `RoleButton`)
- **Smooth hover animations** (`.Interactive(..., ui.SpringSnappy())` running on the GPU without rebuilding Go UI)
- **Native application menus and window shortcuts** (`sys/menu` + `ui.OnWindowShortcut`)

Replace `main.go` with:

```go
package main

import (
	"fmt"
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/ui"
)

func main() {
	etch.App.SetName("Counter")

	count := ui.NewState(0)
	increment := func() { count.Set(count.Peek() + 1) }
	decrement := func() { count.Set(count.Peek() - 1) }
	reset := func() { count.Set(0) }

	// Install a native application menu bar (macOS screen-top bar, Windows menu bar).
	// On Linux, SetAppMenu is a no-op and shortcuts run in-window via ui.OnWindowShortcut.
	menu.SetAppMenu(menu.NewMenu([]*menu.MenuItem{
		{Role: menu.RoleAppMenu},
		{
			Label: "Counter",
			Submenu: []*menu.MenuItem{
				{Label: "Increment", Accelerator: "CmdOrCtrl+=", Click: func(*menu.MenuItem, *etch.Window) { increment() }},
				{Label: "Decrement", Accelerator: "CmdOrCtrl+-", Click: func(*menu.MenuItem, *etch.Window) { decrement() }},
				menu.Separator(),
				{Label: "Reset", Accelerator: "CmdOrCtrl+R", Click: func(*menu.MenuItem, *etch.Window) { reset() }},
				menu.Separator(),
				{Role: menu.RoleClose},
			},
		},
		{Role: menu.RoleEditMenu},
	}))

	view := ui.New(func(c *ui.Ctx) {
		dark := c.Env().Dark
		bg, cardBg, fg, muted, border, accent, accentHover := palette(dark)

		// Modal- and text-input-aware window shortcuts (Cmd on macOS, Ctrl on Windows/Linux).
		ui.OnWindowShortcut(c, input.KeyEqual, input.ModPrimary, increment)
		ui.OnWindowShortcut(c, input.KeyMinus, input.ModPrimary, decrement)
		ui.OnWindowShortcut(c, input.KeyR, input.ModPrimary, reset)

		ui.WithFg(c, fg, func() {
			ui.Col(c).Fill().Bg(bg).Center().PadAll(24).Body(func() {
				// Styled card with continuous squircle corners, subtle border, and analytic shadow.
				ui.Col(c).
					W(ui.Px(340)).
					Bg(cardBg).
					Radius(16).
					CornerStyle(ui.CornerContinuous).
					Border(ui.Stroke(1, border)).
					Shadow(ui.Shadow{
						Color:   ui.RGBA(0, 0, 0, 0.16),
						Blur:    24,
						OffsetY: 8,
					}).
					PadAll(24).
					Gap(18).
					Cross(ui.AlignCenter).
					Body(func() {
						ui.Text(c, "Etch 1.0 Counter").FontSize(13).Weight(600).Fg(muted)

						// Scope isolates counter reads so clicking buttons never rebuilds the outer card.
						// Text inherits fg reactively from ui.WithFg above on light/dark theme switches.
						ui.Scope(c, func(c *ui.Ctx) {
							n := count.Get(c)
							ui.Text(c, fmt.Sprintf("%d", n)).
								FontSize(56).
								Weight(700).
								TestID("counter-value")
						})

						ui.Row(c).Gap(10).Body(func() {
							actionButton(c, "−", "Decrement", "btn-dec", border, cardBg, fg, decrement)
							actionButton(c, "Reset", "Reset", "btn-reset", border, cardBg, fg, reset)
							primaryButton(c, "+", "Increment", "btn-inc", accent, accentHover, increment)
						})

						ui.Text(c, "Shortcuts: Cmd/Ctrl +, −, R").FontSize(11).Fg(muted)
					})
			})
		})
	})

	etch.App.WhenReady(func() {
		_, err := etch.NewWindow(etch.WindowOptions{
			Title:           "Counter",
			Width:           480,
			Height:          340,
			MinWidth:        380,
			MinHeight:       280,
			TitleBarStyle:   etch.TitleBarHiddenInset,
			BackgroundColor: "light-dark(#f8fafc, #0f172a)",
			Content:         view.Content(),
		})
		if err != nil {
			log.Fatalf("create window: %v", err)
		}
	})

	if err := etch.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func primaryButton(c *ui.Ctx, text, label, testID string, bg, hoverBg ui.Color, onClick func()) {
	control.Button(c, onClick, control.ButtonOpts{
		Label:  label,
		TestID: testID,
	}).
		MinSize(ui.Px(72), ui.Px(36)).
		PadXY(16, 0).
		Center().
		Bg(bg).
		Radius(10).
		CornerStyle(ui.CornerContinuous).
		// Smooth GPU hover animation without rebuilding the Go UI tree.
		Interactive(ui.Style{}.Bg(hoverBg), ui.SpringSnappy()).
		Body(func() {
			ui.Text(c, text).FontSize(15).Weight(600).Fg(ui.Hex(0xFFFFFF))
		})
}

func actionButton(c *ui.Ctx, text, label, testID string, border, bg, fg ui.Color, onClick func()) {
	control.Button(c, onClick, control.ButtonOpts{
		Label:  label,
		TestID: testID,
	}).
		MinSize(ui.Px(72), ui.Px(36)).
		PadXY(14, 0).
		Center().
		Bg(bg).
		Border(ui.Stroke(1, border)).
		Radius(10).
		CornerStyle(ui.CornerContinuous).
		Interactive(ui.Style{}.Bg(fg.WithAlpha(0.08)), ui.SpringSnappy()).
		Body(func() {
			ui.Text(c, text).FontSize(14).Weight(600).Fg(fg)
		})
}

func palette(dark bool) (bg, cardBg, fg, muted, border, accent, accentHover ui.Color) {
	if dark {
		return ui.Hex(0x0F172A), ui.Hex(0x1E293B), ui.Hex(0xF8FAFC),
			ui.Hex(0x94A3B8), ui.Hex(0x334155), ui.Hex(0x6366F1), ui.Hex(0x818CF8)
	}
	return ui.Hex(0xF8FAFC), ui.Hex(0xFFFFFF), ui.Hex(0x0F172A),
		ui.Hex(0x64748B), ui.Hex(0xE2E8F0), ui.Hex(0x4F46E5), ui.Hex(0x4338CA)
}
```

### What Just Happened?

- **`c.Env().Dark`**: Automatically reacts to OS Light/Dark mode changes and rebuilds the root theme palette without extra listeners.
- **`BackgroundColor: "light-dark(#f8fafc, #0f172a)"`**: Paints the native window background immediately at launch before the first GPU frame so there is zero white/black startup flash.
- **`ui.Scope(c, ...)`**: Subscribes only the inner counter display to `count.Get(c)`. When you click `+`, the outer card and button row do not rebuild.
- **`control.Button`**: A headless primitive that wires focusability, pointer clicks, `Enter`/`Space` keyboard activation, pointer cursor, and WAI-ARIA `RoleButton` accessibility while letting you style the returned `ui.Handle` directly.
- **`.Interactive(ui.Style{}.Bg(...), ui.SpringSnappy())`**: Animates the hover background color smoothly at display refresh rate without rebuilding the Go UI tree or allocating memory while idle (see [Motion](../motion-and-kit/motion.md) and [Architecture Overview](architecture.md) for how Etch's compositor runtime executes hover animations).

---

## 3. Run with Live Reload (`etch dev`)

Run the app in Standard Dev Mode:

```sh
etch dev
```

Edit any color, padding, or text in `main.go` and save. Etch compiles your changes in the background (**Build-Before-Swap**):

- If there is a compile error, the running window stays open and interactive while errors print in your terminal.
- When the build succeeds, Etch swaps in the new binary and preserves window geometry, scroll positions, and focus automatically.

For zero-flicker hot reload where the OS window and GPU context stay alive in a persistent host process while the app worker reloads over shared memory, pass `--live`:

```sh
etch dev --live
```

While `etch dev` is running, open a second terminal to inspect the live app with [`etch ctl`](../tooling-and-testing/ctl-automation-and-probing.md):

```sh
# Dump the live retained UI tree
etch ctl tree

# Toggle dark mode or RTL dynamically without changing OS settings
etch ctl env set dark
etch ctl env set rtl
etch ctl env reset

# Inspect frame timings and GPU backend diagnostics
etch ctl status
```

---

## 4. Build a Release Binary or OS Bundle (`etch build`)

Build a stripped standalone executable for your current OS:

```sh
etch build
```

Package a native OS application bundle (`.app` on macOS, `-H=windowsgui` `.exe` with embedded icon/version resources on Windows, `.AppDir` on Linux):

```sh
etch build --bundle --name Counter --id com.example.counter --version 1.0.0
```

Or target another platform directly from the same machine (`CGO_ENABLED=0`):

```sh
etch build --bundle --platform darwin/universal -o dist/Counter.app
etch build --bundle --platform windows/amd64 -o dist/Counter.exe
etch build --bundle --platform linux/amd64 -o dist/Counter.AppDir
```

---

## See Also

- [Tutorial: Build a Multi-Pane Notes App](tutorial-notes-app.md) — build a realistic multi-pane application with lists, editors, animations, menus, tests, and optional localization/shaders.
- [Troubleshooting & FAQ](troubleshooting.md) — quick fixes for scrolling, zero-size boxes, stale state, blank windows, and runtime dev warnings.
- [Architecture Overview](architecture.md) — understand how Etch's retained UI, motion runtime, and GPU renderers work together.
- [App & Windows](../core/app-and-windows.md) — window lifecycle, vibrancy, title bars, and state persistence.
- [Views, Scopes & State](../core/views-scopes-and-state.md) — `State[T]`, `Scope`, `Boundary`, `Key`, and `Context[T]`.
- [Motion](../motion-and-kit/motion.md) — springs, tweens, and `.Interactive(...)` hover animations.
- [Live Mode & DevTools](../tooling-and-testing/live-mode-and-devtools.md) — deep dive into `etch dev --live`, DevTools Workbench, and `StateVault`.
- [API Reference: `etch`](../reference/etch-and-ui-api.md#package-etch) & [`ui`](../reference/etch-and-ui-api.md#package-ui) — Complete signatures for `App`, `Window`, `View`, `Ctx`, and `State`.
- [CLI Reference (`etch`)](../tooling-and-testing/cli-reference.md) — Full flag reference for `etch dev` and `etch build --bundle`.
