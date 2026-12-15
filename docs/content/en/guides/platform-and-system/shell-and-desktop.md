+++
title = "Shell & Desktop Integration"
nav_title = "Shell & Desktop"
description = "Desktop shell services (sys/shell), standard OS paths (sys/paths), system theme and accessibility preferences (sys/theme), and native spell-checking (sys/spelling)."
+++

# Shell & Desktop Integration

This guide covers Etch's desktop integration, standard filesystem locations, system appearance/accessibility preferences, and native spell-checking :badge[sys/shell]{variant="info"} :badge[sys/paths]{variant="info"} :badge[sys/theme]{variant="info"} :badge[sys/spelling]{variant="info"}:

- **`github.com/ekesti/etch/sys/shell`** — Capability probing, system tray icons, native notifications, URL/file deep links, single-instance locking, recent documents, login items, power/session monitoring, network reachability, OS keychain secrets, global hotkeys, and desktop shell actions.
- **`github.com/ekesti/etch/sys/paths`** — Standard per-user OS config, data, cache, logs, resources, and media directories.
- **`github.com/ekesti/etch/sys/theme`** — Dark/light appearance tracking & overrides, desktop accent color, accessibility preferences, and titlebar window button layouts.
- **`github.com/ekesti/etch/sys/spelling`** — Native OS spell-checking, grammar checking, user dictionary, and inline predictive text.

### Imports Used on This Page

```go [imports.go]
import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/paths"
	"github.com/ekesti/etch/sys/shell"
	"github.com/ekesti/etch/sys/spelling"
	"github.com/ekesti/etch/sys/theme"
)
```

---

## 1. Desktop Shell Services (`sys/shell`)

### Capability Probing & Platform Support Matrix

Desktop capabilities vary across operating systems and session configurations—especially on Linux (**Wayland-only** via `wlx`/`xdg-shell`, requiring `WAYLAND_DISPLAY`, with optional D-Bus/XDG portals) and macOS unbundled `go run` sessions. Always probe support at runtime before exposing optional features in your UI. Note also that window icons (`(*etch.Window).SetIcon`) are Windows-only (`ErrUnsupported` on Linux/Wayland; no-op on macOS), whereas `shell.Tray` icons work across all supported platforms.

| Capability / Feature | Probe Function | macOS | Windows | Linux |
| :--- | :--- | :--- | :--- | :--- |
| System Tray (`NewTray`) | `shell.TraySupported()` | Yes | Yes | Conditional: requires active D-Bus session (StatusNotifierItem / AppIndicator) |
| Global Hotkeys (`GlobalShortcut`) | `shell.GlobalShortcutsSupported()` | Yes | Yes | Conditional: requires `org.freedesktop.portal.GlobalShortcuts` portal |
| OS Keychain / Secrets (`Secrets`) | `shell.SecretsSupported()` | Yes (Keychain) | Yes (Credential Manager) | Conditional: requires D-Bus session (Secret Service) |
| Launch at Login (`SetOpenAtLogin`) | `shell.LoginItemSupported()` | Conditional: requires `.app` bundle + `SMAppService` (macOS 13+) | Yes | Yes (XDG autostart `.desktop`) |
| File Quick Look (`PreviewItem`) | `shell.PreviewItemSupported()` | Yes (when `QLPreviewPanel` loads) | No | No |
| Move to Trash (`TrashItem`) | `shell.TrashSupported()` | Yes | Yes | Yes |
| OS Recent Documents (`AddRecentDocument`) | `shell.RecentDocumentsSupported()` | Yes (NSDocumentController + local JSON) | Yes (SHAddToRecentDocs + local JSON) | Local JSON + `RoleOpenRecent` menu (no OS recent-docs bit) |
| Desktop Notifications (`NewNotification`) | `shell.NotificationsSupported()` | Yes | Yes | Conditional: requires notification daemon |
| URL Schemes (`RegisterURLScheme`) | `shell.IsURLSchemeRegistered(scheme)` | Yes (bundle Info.plist + Launch Services) | Yes (`Register` & `Unregister`) | Yes (`Register` & `Unregister`) |
| Single Instance (`RequestSingleInstanceLock`) | *(always available)* | Yes (`flock` + Unix socket) | Yes (`LockFileEx` + Unix socket) | Yes (`flock` + Unix socket) |
| Power & KeepAwake (`Power`) | *(always available)* | Yes | Yes | Yes |
| Network Reachability (`Network`) | *(always available)* | Yes | Yes | Yes |
| Shell Open / Reveal / Icons / Beep | *(always available)* | Yes | Yes | Yes |

::callout
+++
type = "note"
title = "App lifecycle precondition"
+++
All `shell.*Supported()` functions require an initialized [`etch.App`](../core/app-and-windows.md) (`etch.App.WhenReady` or later).
::

### Opening URLs, Files, Apps & Shell Helpers (`shell.go`)

```go [shell_helpers.go]
// Open with default handler
_ = shell.OpenExternal("https://example.com/docs")
_ = shell.OpenPath("/Users/alex/report.pdf")

// Reveal in Finder / Explorer / file manager
_ = shell.ShowItemInFolder("/Users/alex/report.pdf")

// Move to Trash / Recycle Bin (resolves relative paths via filepath.Abs)
_ = shell.TrashItem(tempPath)
trashDest, err := shell.TrashItemResult(oldFile) // Returns path inside trash when supported

// macOS Quick Look preview
if shell.PreviewItemSupported() {
	_ = shell.PreviewItem("/Users/alex/diagram.png")
}

// Fetch OS file or extension icon as a size×size PNG
filePNG, err := shell.FileIcon("/Users/alex/report.pdf", 32)
typePNG, err := shell.TypeIcon(".md", 32) // Leading dot is trimmed automatically

// Query & launch installed applications
apps, err := shell.InstalledApps() // Sorted by lowercase Name, then Path
defaultBrowser, err := shell.DefaultApp("https://example.com")
_ = shell.LaunchApp(defaultBrowser)

// Play the system alert sound
shell.Beep()
```

### System Tray (`tray.go`)

Create a tray/menu-bar icon inside `etch.App.WhenReady` (calling `NewTray` on the main thread before `WhenReady` panics; from a background goroutine it blocks until ready).

```go [tray.go]
import (
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/shell"
)

func setupTray(trayIconPNG []byte, trayMenu *menu.Menu) error {
	if !shell.TraySupported() {
		return nil
	}
	tray, err := shell.NewTray(shell.TrayOptions{
		ID:              "com.example.notes.tray",
		Icon:            trayIconPNG,
		IconIsTemplate:  true, // Adapts to macOS light/dark menu bar
		Title:           "3",  // Shown next to icon on macOS
		MonospacedTitle: true, // Tabular numerals for counters/timers (macOS)
		ToolTip:         "Notes — 3 active reminders",
		Menu:            trayMenu, // Optional *menu.Menu
	})
	if err != nil {
		return err
	}
	defer tray.Destroy()

	// When Menu is nil, OnClick fires on left-click (and enables activation):
	offClick := tray.OnClick(func() { toggleQuickCaptureWindow() })
	defer offClick()

	// Anchor a flyout window (etch.NewFlyout) directly to the tray icon:
	_ = etch.FlyoutOptions{Tray: tray.Anchor()}

	// Inspect panel appearance and react to menu bar / taskbar theme flips:
	isDarkBar := tray.Dark()
	_ = isDarkBar
	_ = tray.OnAppearanceChange(func() { updateTrayIconForBar(tray.Dark()) })
	return nil
}
```

Available `*shell.Tray` methods: `Anchor() *etch.TrayAnchor`, `SetIcon(png []byte, template bool) error`, `SetTitle(title string)`, `SetToolTip(tip string)`, `SetMenu(m *menu.Menu)`, `Menu() *menu.Menu`, `PopUpMenu()`, `Bounds() etch.Rectangle`, `Dark() bool`, `OnClick(fn func()) func()`, `OnRightClick(fn func()) func()`, `OnAppearanceChange(fn func()) func()`, and `Destroy()`.

### Native Desktop Notifications (`notification.go`)

```go [notifications.go]
if shell.NotificationsSupported() {
	n := shell.NewNotification(shell.NotificationOptions{
		ID:       "sync-complete", // Omit to auto-generate "etch-<random>"
		Title:    "Workspace Synced",
		Subtitle: "3 notes updated",
		Body:     "All changes were merged cleanly.",
		Silent:   false,
		Group:    "sync",
		Image:    previewPNG, // Optional attachment image bytes
		Sender: &shell.NotificationSender{ // Optional direct-message sender
			ID:     "user-42",
			Name:   "Sam",
			Avatar: avatarPNG,
		},
	})
	n.OnClick(func() {
		focusMainWindow()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := n.ShowContext(ctx); errors.Is(err, shell.ErrNotificationsDenied) {
		// User denied notification permission in OS settings
	}
}
```

- `n.Show()` calls `n.ShowContext(context.Background())`. If `ctx` cancels while waiting on an OS authorization prompt and delivery later succeeds, Etch removes the notification automatically.
- `n.ID()` returns the assigned ID; `n.Close()` dismisses one notification; `shell.ClearNotifications()` dismisses all of the app's notifications.
- To handle notification clicks even if the original `*Notification` object is no longer held (or after restart), subscribe globally with `etch.App.OnNotificationClick(func(id string) { ... })`.

### URL Schemes & Deep Links (`deeplink.go`)

```go [deeplink.go]
// Register custom URL scheme handler (e.g., "myapp://note/123")
if err := shell.RegisterURLScheme("myapp"); err != nil {
	log.Printf("scheme registration failed: %v", err)
}
registered := shell.IsURLSchemeRegistered("myapp")

// Receive incoming URLs on the main thread (via etch.App):
etch.App.OnOpenURL(func(rawURL string) {
	openNoteFromDeepLink(rawURL)
})

// Unregister on Linux / Windows:
_ = shell.UnregisterURLScheme("myapp")
```

::callout
+++
type = "note"
title = "macOS bundle declaration vs. dynamic registration"
+++
On macOS, URL schemes must also be declared in your bundle's `Info.plist` (`CFBundleURLTypes`, configured via [`etch.json`](../tooling-and-testing/cli-reference.md) and `go tool etch build --bundle`). On Windows and Linux, `RegisterURLScheme` / `UnregisterURLScheme` update OS handler registrations dynamically.
::

### Single-Instance Locking (`single_instance*.go`)

Prevent duplicate app processes and forward CLI arguments, working directory, and Wayland / XDG activation tokens (`XDG_ACTIVATION_TOKEN` / `DESKTOP_STARTUP_ID`) to the running instance:

```go [single_instance.go]
func main() {
	etch.App.SetName("MyNotes")

	primary, err := shell.RequestSingleInstanceLock()
	if err != nil {
		log.Fatalf("single-instance lock error: %v", err)
	}
	if !primary {
		// Arguments were forwarded to the first instance; exit quietly.
		return
	}

	shell.OnSecondInstance(func(args []string, workingDir string) {
		// Runs on the main thread inside the activation token context
		// so raising the main window succeeds on Wayland & Windows.
		mainWin.Focus()
		handleArgs(args, workingDir)
	})

	etch.App.Run()
}
```

**How it works under the hood:**

- Uses an exclusive non-blocking OS file lock (`syscall.Flock` on Unix/macOS/Linux; `kernel32.dll` `LockFileEx` on Windows) paired with a per-user/per-app Unix domain socket (under `$XDG_RUNTIME_DIR` or temp dir, hashed from bundle identifier + app name).
- Retries briefly with exponential backoff (up to 30 seconds) if an existing instance is in the middle of exiting, and automatically cleans up its socket on `etch.App.Quit()`.

### Recent Documents (`recent_docs.go`)

```go [recent_docs.go]
_ = shell.AddRecentDocument("/Users/alex/notes/roadmap.md")

recent := shell.RecentDocuments() // Up to 10 existing paths, newest first
_ = shell.ClearRecentDocuments()  // Clears local list, OS shell entries, and menus
```

- Etch persists up to **10** most-recent paths in `recent-documents.json` inside `paths.UserData`, filters out paths that no longer exist on disk when `RecentDocuments()` is read, notifies the OS shell (`NSDocumentController` / Windows Recent Docs), and automatically refreshes any `menu.RoleOpenRecent` submenus.
- Clicking an item in a `menu.RoleOpenRecent` submenu fires `etch.App.OnOpenFile(func(path string) { ... })`.

### Launch at Login (`login.go`)

```go [login_item.go]
if shell.LoginItemSupported() {
	if err := shell.SetOpenAtLogin(true); err != nil {
		log.Printf("could not enable login item: %v", err)
	}
	enabled := shell.OpenAtLogin()
}

// Check whether the current launch was started automatically at login:
if shell.WasOpenedAtLogin() {
	startMinimizedToTray()
}
```

Etch strips its internal `--etch-opened-at-login` flag from `os.Args` at package initialization time so your CLI flag parser never sees it.

### Power Events, Idle Time & KeepAwake (`power.go`)

Use the package-level `shell.Power` singleton:

```go [power.go]
offSuspend := shell.Power.OnSuspend(func() { flushOpenFiles() })
offResume := shell.Power.OnResume(func() { reconnectSync() })
offLock := shell.Power.OnLockScreen(func() { lockVault() })
offUnlock := shell.Power.OnUnlockScreen(func() { promptUnlock() })
defer func() { offSuspend(); offResume(); offLock(); offUnlock() }()

// Prevent system sleep (display=true also prevents display sleep):
releaseAwake := shell.Power.KeepAwake("Exporting video", true)
defer releaseAwake() // Idempotent; safe to call multiple times

// Prevent OS background throttling (e.g., macOS App Nap) while windows are hidden:
releaseRun := shell.Power.KeepRunning("Background indexing")
defer releaseRun()

onBattery := shell.Power.IsOnBattery()
idleFor := shell.Power.IdleTime()
```

### Network Reachability (`network.go`)

Use the package-level `shell.Network` singleton:

```go [network.go]
status := shell.Network.Status() // NetworkStatus{Online bool, Metered bool}
if status.Online && !status.Metered {
	startLargeBackup()
}

off := shell.Network.OnChanged(func(s shell.NetworkStatus) {
	// Fires on the main thread only when Online or Metered actually changes.
	setOfflineBanner(!s.Online)
})
defer off()
```

### OS Keychain & Credential Secrets (`secrets.go`)

Use `shell.Secrets` to store small credentials (API tokens, refresh tokens, encryption keys) in macOS Keychain, Windows Credential Manager, or Linux Secret Service:

```go [secrets.go]
if shell.SecretsSupported() {
	// Defaults to app bundle identifier / app name as the service namespace:
	if err := shell.Secrets.Set("refresh-token", []byte(tok)); err != nil {
		return err
	}
	raw, err := shell.Secrets.Get("refresh-token")
	if errors.Is(err, shell.ErrSecretNotFound) {
		// No stored secret yet
	}
	_ = shell.Secrets.Delete("refresh-token")

	// Scope to a custom service name if sharing across helpers:
	syncSecrets := shell.Secrets.Service("com.example.notes.sync")
	_ = syncSecrets.Set("api-key", []byte(key))
}
```

::callout
+++
type = "important"
title = "Secret size limits & main-thread deadlock prevention"
+++
- **Limits**: Values must be at most **`shell.MaxSecretSize` (`2560` bytes)**; service and key names must be non-empty, `<= 256` bytes, and contain no NUL (`\x00`) bytes.
- **Main-thread safety**: If called on the main thread while the app is running, `Secrets.Get/Set/Delete` automatically offload the blocking OS keyring call to a background goroutine while pumping main-loop events so keychain unlock prompts never deadlock your UI.
::

### Global Hotkeys (`shortcut.go`)

Use `shell.GlobalShortcut` to bind system-wide keyboard shortcuts (using the same [accelerator syntax](./menus-dialogs-and-clipboard.md#accelerator-syntax) as `sys/menu`):

```go [global_shortcut.go]
if shell.GlobalShortcutsSupported() {
	// Simple registration:
	err := shell.GlobalShortcut.Register("CmdOrCtrl+Shift+Space", func() {
		toggleQuickLauncher()
	})

	// Registration with XDG portal description and rebound-key feedback:
	err = shell.GlobalShortcut.RegisterWith("CmdOrCtrl+Alt+N", shell.GlobalShortcutOptions{
		Description: "Capture a quick note",
		OnKeys: func(bound string) {
			// On Wayland portals, the user may assign a different key combo;
			// OnKeys reports the actual active binding.
			updateShortcutHint(bound)
		},
	}, func() {
		openQuickNote()
	})
	_ = err
}
```

Management methods: `GlobalShortcut.IsRegistered(acc string) bool`, `GlobalShortcut.Unregister(acc string)`, and `GlobalShortcut.UnregisterAll()`. Call `Register`/`RegisterWith` after `etch.App.Run` has initialized.

---

## 2. Standard OS Paths (`sys/paths`)

`sys/paths` resolves well-known application and user directories consistently across macOS, Windows, and Linux—safe to call before `etch.App.Run`.

```go [paths.go]
userDataDir, err := paths.Get(paths.UserData) // Created automatically (0o755)
cacheDir, err := paths.Get(paths.Cache)       // Created automatically
logsDir, err := paths.Get(paths.Logs)         // Created automatically
resDir, err := paths.Get(paths.Resources)     // Bundled resources

// Override a path (great for portable mode or isolated tests):
paths.Set(paths.UserData, tempTestDir)
paths.Set(paths.UserData, "") // Empty string clears override
```

### Directory Resolution Table

| Constant (`paths.Name`) | Auto-Created | macOS | Windows | Linux |
| :--- | :--- | :--- | :--- | :--- |
| `paths.Home` | No | `os.UserHomeDir()` | `os.UserHomeDir()` | `os.UserHomeDir()` |
| `paths.AppData` | No | `~/Library/Application Support` | `%AppData%` | `$XDG_CONFIG_HOME` (`~/.config`) |
| `paths.UserData` | **Yes** | `~/Library/Application Support/<App>` | `%AppData%\<App>` | `$XDG_CONFIG_HOME/<App>` |
| `paths.Cache` | **Yes** | `~/Library/Caches/<App>` | `%LocalAppData%\<App>` | `$XDG_CACHE_HOME/<App>` |
| `paths.Logs` | **Yes** | `~/Library/Logs/<App>` | `%AppData%\<App>\logs` | `$XDG_CONFIG_HOME/<App>/logs` |
| `paths.Resources` | No | `<Bundle>.app/Contents/Resources` (or `./resources` under `go run`/`go test`) | Executable dir (or `./resources` under `go run`/`go test`) | Executable dir (or `./resources` under `go run`/`go test`) |
| `paths.Temp` | No | `os.TempDir()` | `os.TempDir()` | `os.TempDir()` |
| `paths.Exe` | No | `os.Executable()` | `os.Executable()` | `os.Executable()` |
| `paths.Desktop`, `Documents`, `Downloads`, `Music`, `Pictures`, `Videos` | No | `~/Desktop`, `~/Documents`, ..., `~/Movies` | Windows Known Folders (respects OneDrive / redirected folders) | `$XDG_*_DIR` env or `$XDG_CONFIG_HOME/user-dirs.dirs`, else `~/<Folder>` |

---

## 3. System Theme & Accessibility Preferences (`sys/theme`)

`sys/theme` reads and overrides the application's light/dark appearance, exposes OS accessibility preferences, and queries the desktop's titlebar window-button layout.

```go [theme.go]
// Read effective appearance & desktop preferences (cached atomically, thread-safe):
isDark := theme.IsDark()
prefs := theme.Preferences()
// prefs.Accent             color.NRGBA  (desktop accent color)
// prefs.ReduceMotion       bool         (prefers reduced animations)
// prefs.ReduceTransparency bool         (prefers opaque surfaces over glass/blur)
// prefs.HighContrast       bool         (high-contrast / increased contrast mode)
// prefs.TextScale          float64      (system font scale multiplier, defaults to 1.0)

// Override app appearance (theme.System, theme.Light, or theme.Dark):
theme.SetSource(theme.Dark)
currentSource := theme.Source()

// Observe live changes to OS dark mode, accent color, or accessibility toggles:
off := theme.OnUpdated(func() {
	log.Printf("theme updated: dark=%v reduceMotion=%v", theme.IsDark(), theme.Preferences().ReduceMotion)
})
defer off()

// Query desktop titlebar button placement (for custom frameless titlebars):
layout := theme.WindowButtons()
// macOS default: Start=[Close, Minimize, Maximize], End=[]
// Windows/Linux default: Start=[], End=[Minimize, Maximize, Close]
// Tiling Linux WMs: Start=[], End=[] (layout.Empty() == true)
if layout.Has(theme.WindowButtonMaximize) {
	// Render maximize control
}
```

::callout
+++
type = "tip"
title = "Automatic propagation inside ui.View"
+++
Inside a `ui.View`, you rarely need to poll `sys/theme` manually: Etch automatically propagates `Dark`, `Preferences` (`ReduceMotion`, `ReduceTransparency`, `HighContrast`, `TextScale`), and theme changes into `c.Env()` and rebuilds your view whenever they change. Use `sys/theme` directly when configuring `theme.SetSource(...)`, reading `theme.Preferences().Accent`, rendering custom titlebars with `theme.WindowButtons()`, or reacting outside a `ui.View`.
::

---

## 4. Native Spell-Checking (`sys/spelling`)

`sys/spelling` exposes the operating system's spellchecker, grammar checker, shared user dictionary, and inline predictive text engine.

::callout
+++
type = "important"
title = "Platform support: macOS only"
+++
Native spelling is currently implemented on **macOS only** (`NSSpellChecker`). On Windows and Linux, `spelling.Available()` returns `false` and all functions are safe no-ops returning zero/empty values (`Check` and `Guesses` return `nil`, `Correction` returns `""`, boolean queries return `false`, `LearnWord`/`UnlearnWord` do nothing, and `Predict` invokes `cb("")`).
::

```go [spelling.go]
if spelling.Available() {
	text := "Ths is a simple exampel."
	issues := spelling.Check(text, true) // grammar=true checks grammar too
	for _, iss := range issues {
		// iss.From and iss.To are UTF-8 byte offsets into text.
		word := text[iss.From:iss.To]
		suggestions := spelling.Guesses(text, iss.From, iss.To)
		autoFix := spelling.Correction(text, iss.From, iss.To)
		log.Printf("%q (grammar=%v): %s -> %v (auto=%q)", word, iss.Grammar, iss.Description, suggestions, autoFix)
	}

	// Shared OS user dictionary:
	if !spelling.HasLearnedWord("Etch") {
		spelling.LearnWord("Etch")
	}
	// Remove later if needed:
	// spelling.UnlearnWord("Etch")

	// Query system keyboard preferences & inline predictions:
	if spelling.PredictsInline() {
		spelling.Predict("Thank you for your ", len("Thank you for your "), func(suffix string) {
			// Invoked on the main thread with predicted completion or "".
			showGhostSuggestion(suffix)
		})
	}
	_ = spelling.CorrectsAutomatically()
}
```

`spelling.Available()` is safe to call before `etch.App.Run` and from any goroutine; all other `sys/spelling` calls require an initialized app and marshal onto the main thread automatically.

## See Also

- [Menus, Dialogs & Clipboard](./menus-dialogs-and-clipboard.md) — Tray menus, `RoleOpenRecent`, and accelerator syntax
- [Native Platform Escape Hatches & Input Types](./native-platform.md) — macOS Dock/ActivationPolicy (`Accessory` for tray-only apps) and Windows JumpList/ThumbBar
- [Core: Styling & Chrome](../core/styling-and-chrome.md) — Reactive `ui.Env` cascade (`Dark`, `Preferences`, `ShowsMaterial`)
- [Core: Flyouts & Portals](../core/flyouts-and-portals.md) — Attaching OS-backed `etch.NewFlyout` popovers to `tray.Anchor()`
- [API Reference: `sys/shell`, `sys/paths`, `sys/theme` & `sys/spelling`](../../reference/gfx-sys-native-api.md) — Complete symbol tables
