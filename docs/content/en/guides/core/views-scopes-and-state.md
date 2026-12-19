+++
title = "Views, Scopes, and State"
nav_title = "Views, Scopes & State"
description = "Understand ui.View's retained arena, fine-grained ui.Scope and ui.Memo invalidation, reactive ui.State[T], ui.Use cleanup, keyed virtualized ui.For, top-down Context, ui.Ref, ui.Task, timers, and thread-safety rules."
badge = "L2"
+++

# Views, Scopes, and State

Package `ui` (`github.com/ekesti/etch/ui`) is Etch's declarative, retained-arena UI layer :badge[L2]{variant="info"}. You describe your interface as ordinary Go functions taking `*ui.Ctx`{.ts-type}, while under the hood `ui.View` maintains a persistent, cache-friendly arena of nodes, scopes, layout caches, and GPU scene segments—rebuilding only the minimal subtrees whose state actually changed, and bypassing Go rebuilds entirely for leaf text, color, and motion updates.

```go [imports.go]
// Imports used on this page
import (
	"context"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/ui"
)
```

## Mental Model: The Retained Arena Tree

Unlike an immediate-mode GUI that discards and recreates every widget each frame, `ui.View` stores the live UI tree in **256-slot paged parallel slabs** (struct-of-arrays) with generation-tagged `NodeID`s:

- **Dense slabs (every live node):** `headers` (parent/child/sibling links, key, flags, dirty bits, owned scope), `styles` (layout style), `boxes` (resolved geometry), `visuals` (background, radii, opacity, clip), and `caches` (measure cache slots).
- **Pooled tables:** `textPool` and `interactPool` (free-list recycled slots for text nodes and interactive handlers).
- **Sparse feature maps:** Optional facets (`borders`, `shadows`, `brushes`, `transforms`, `scrolls`, `portals`, `materials`, `accesses`, etc.) allocated only for nodes that opt in, tracked by a bitmask (`SparseMask`) so unmounting cleans up in O(facets) time.

```mermaid
flowchart TD
    State["State.Set"] --> Decision{"Subscriber"}
    Decision -- "Scope" --> Scope["Mark Scope Dirty"]
    Scope --> Reconcile["Reconcile Subtree"]
    Reconcile --> Layout["Incremental Layout"]
    Layout --> Emit["Emit Segment"]
    Decision -- "Leaf" --> Leaf["Patch Leaf"]
    Leaf --> Emit
    Decision -- "Channel" --> Chan["Update L1 ChannelBank"]
```

### Constructing a `ui.View`

```go [view.go]
view := ui.New(func(c *ui.Ctx) {
	AppRoot(c, model)
}, ui.ViewOptions{
	Context: appCtx, // Base context inherited by all ui.Task goroutines
})

win, err := etch.NewWindow(etch.WindowOptions{
	Title:   "Notes",
	Width:   1024,
	Height:  720,
	Content: view.Content(),
})
```

#### `ui.ViewOptions`

| Field | Type | Default / Behavior |
| :--- | :--- | :--- |
| `ReducedMotion` | `*bool` | Overrides the OS reduced-motion preference when non-nil. |
| `RespectTextScale` | `*bool` | Honors OS accessibility text scaling (defaults to `true` when `nil`). |
| `Context` | `context.Context` | Parent context for all `ui.Task` goroutines spawned in this view (defaults to `context.Background()`). |
| `DisableTasks` | `bool` | Prevents `ui.Task` from spawning goroutines (useful in deterministic snapshot tests). |
| `DisableDevControl` | `bool` | Disables dev inspector / control hooks for this view (set automatically on child flyouts). |

#### Key `*ui.View` and `*ui.Ctx` Lifecycle Methods

- **`v.Content() etch.Content`** — Returns the opaque content handle to attach to `etch.WindowOptions.Content` or `etch.FlyoutOptions.Content`.
- **`v.Post(fn func())`** — Thread-safe queue to run `fn` on the view's UI thread and wake the surface.
- **`v.Detach()`** — Unmounts the entire tree, invokes all `ui.Use` disposers, cancels all `ui.Task` contexts, stops all timers, and releases L1 channels and auto-registered shader assets. Called automatically when the owning [`etch.Window`](./app-and-windows.md) closes.
- **`c.Now() time.Duration`** / **`v.Now() time.Duration`** — Monotonic view clock (uses the virtual clock in headless `uitest` runs).
- **`c.RequestFrame()`** / **`v.RequestFrame()`** — Schedules the current scope (or root) to rebuild on the next frame.
- **`c.Env() ui.Env`** — Current reactive environment snapshot (dark mode, RTL, scale, active/focused state, titlebar insets, vibrancy material state, accessibility flags). Automatically subscribes the active scope (including `Memo` and `For` item scopes).

### Build-Pass Lifetimes Rule

::callout
+++
type = "caution"
title = "Build-pass scratch arena lifetimes"
+++
`*ui.Ctx`, `ui.Handle`, `ui.Float`, and reactive [`ui.Color`](./styling-and-chrome.md) values are backed by **per-frame scratch arenas** valid only during the synchronous build pass. Never store them in structs or capture them inside goroutines or async callbacks. Persistent, cross-frame handles are `*ui.State[T]`, `*ui.Ref`, `*ui.ScrollState`, and `*ui.SpringState`.
::

## Fine-Grained Invalidation: `Scope` and `Memo`

Every `ui.View` starts with a root scope. If you read `state.Get(c)` directly inside the root function, mutating that state rebuilds the entire root. Placing **scope boundaries** lets Etch isolate reactive updates and skip clean subtrees during rebuilds, preserving their retained nodes, layout cache, and emitted GPU segments.

| Function | When Parent Rebuilds | When Inner `State.Get` / `Env` / `ContextKey` Changes | Use Case |
| :--- | :--- | :--- | :--- |
| **`ui.Scope(c, fn)`** | **Re-runs `fn`** with fresh Go props from the parent. | Rebuilds **only `fn`** (parent stays untouched). | Safe default reactive isolation boundary—components that accept plain Go arguments from a parent *and* also read local/reactive `ui.State`. Never silently stale on parent props. |
| **`ui.Memo(c, deps, fn)`** | **Skips `fn` completely** whenever `deps == prevDeps` and no inner `State`, read `ContextKey`, or subscribed `Env` changed. | Rebuilds **only `fn`** (parent stays untouched). | Explicit subtree memoization with comparable `deps` (e.g., `ui.Memo(c, struct{}{}, fn)` for pure-`State` sidebars/panels, or `ui.Memo(c, propsStruct, fn)` for prop-keyed memoization—zero heap allocations in steady state). |

A multi-child `ui.Scope` inside a `ui.Row` or `ui.Col` inherits the enclosing container's direction and matching gap (when unset on the scope) instead of stacking children at `(0, 0)`, while preserving its relayout boundary and retained segment. Inside a `ui.Box` or `ui.ZStack`, children continue to stack; `Scope` does not flatten into `Wrap`, `Grid`, or cross-boundary `SpaceBetween`.

```go [dashboard.go]
func Dashboard(c *ui.Ctx, m *Model) {
	ui.Row(c).Size(ui.Fill, ui.Fill).Body(func() {
		// Memo skips Sidebar completely when Dashboard rebuilds—rebuilds only when m.SelectedNav changes.
		ui.Memo(c, struct{}{}, func(c *ui.Ctx) {
			selected := m.SelectedNav.Get(c)
			Sidebar(c, selected, m.SelectedNav.Set)
		})

		// Scope accepts fresh plain Go props from Dashboard, yet isolates m.LiveMetric ticks.
		ui.Scope(c, func(c *ui.Ctx) {
			metric := m.LiveMetric.Get(c)
			MetricCard(c, "Throughput", metric)
		})
	})
}
```

::callout
+++
type = "warning"
title = "Unlisted Go values inside ui.Memo"
+++
Because `ui.Memo(c, deps, fn)` skips executing `fn` when `deps == prevDeps` and its own subscriptions are clean, any plain Go local variable from a parent that `fn` depends on **must** be included in `deps` (e.g., a small comparable struct) or passed via reactive `*ui.State[T]` / `ui.Provide` context. If you want parent rebuilds to always pass fresh Go props without listing `deps`, use `ui.Scope(c, fn)`.
::

::callout
+++
type = "tip"
title = "Automatic Env subscriptions"
+++
Calling **`c.Env()`**, **`c.TextScale()`**, **`c.HighContrast()`**, **`c.Viewport()`**, or **`c.Scale()`** automatically subscribes the active scope—including clean child `ui.Memo` and `ui.For` item scopes! When OS theme (`Dark`), locale/`RightToLeft`, `Active`/`Focused`, `ShowsMaterial`, `TextScale`, or `HighContrast` changes, subscribed child scopes automatically invalidate without needing extra plumbing. For high-fanout custom design tokens derived at the root, `ui.Provide` / `ui.ProvideState` remains ideal for sharing typed theme structs cleanly down the tree. See [Light/Dark Theme Switching and Custom Design Tokens](./styling-and-chrome.md#lightdark-theme-switching-and-custom-design-tokens).
::

## Reactive State (`ui.State[T]` and `ui.UseState`)

`ui.State[T]`{.ts-type} is a typed, goroutine-safe reactive cell that connects application models and background goroutines directly to UI scopes and GPU leaves.

### Creating State

- **`ui.NewState[T](initial T) *ui.State[T]`** — External/model-owned state (created in your app struct, shareable across multiple windows or flyouts).
- **`ui.UseState[T](c *ui.Ctx, initial T) *ui.State[T]`** — Component-local state pinned to the active build position inside the enclosing scope. Steady-state rebuilds incur zero heap allocations.

### Reading and Mutating State

| Method | Thread Safety | Subscribes Scope? | Notes |
| :--- | :--- | :--- | :--- |
| `st.Get(c *Ctx) T` | Main-thread build only | **Yes** (subscribes `c`'s active scope) | Unsubscribes automatically if the scope stops reading `st` or unmounts. |
| `st.Peek() T` | **Any goroutine** | **No** | Use in click handlers, timers, `ui.Task` goroutines, and unmount disposers. |
| `st.Set(v T)` | **Any goroutine** | — | Compares `v` with the current value (fast paths for primitives, `string`, `Color`, `NodeKey`, `NodeID`, plus safe comparable check). **No-op if equal**; otherwise increments generation and coalesces wakeups. |
| `st.Update(fn func(*T))` | **Any goroutine** | — | Mutates `*T` in place under `st`'s write lock (`s.mu.Lock()`) and always notifies subscribers. Useful for slices, maps, or structs. **Never call `st.Peek`/`Set`/`Update`/`Touch` on the same `st` inside `fn` (immediate self-deadlock).** |
| `st.Touch()` | **Any goroutine** | — | Bumps generation and notifies subscribers after external in-place mutations to a pointer-held domain model without wrapping the model in UI locks. |

```go [state_mutation.go]
// In-place slice append from any goroutine:
items.Update(func(list *[]string) {
	*list = append(*list, "New entry")
})

// Safe read inside an event handler without creating a spurious subscription:
ui.Box(c).OnClick(func(*ui.InputEvent) {
	count.Set(count.Peek() + 1)
})
```

::callout
+++
type = "warning"
title = "Deadlock warning: State[T].Update"
+++
`Update(fn)` holds `s.mu.Lock()` across the entire execution of `fn(&s.val)`. Calling `s.Peek()`, `s.Set()`, `s.Update()`, or `s.Touch()` on the **same** `*ui.State` inside `fn` deadlocks immediately on Go's non-reentrant `sync.Mutex`. Acquiring a *second* `State` inside `fn` while another goroutine acquires them in the opposite order causes lock-order inversion—compute derived values first, then update each `State` separately.
::

## Retaining Values and Unmount Cleanup (`ui.Use` and `Dispose`/`Close`)

`ui.Use[T](c *ui.Ctx, init func() T) T`{.ts-type} pins any value created by `init` to the active build position across rebuilds of the enclosing scope (just like `UseState`, `UseRef`, `UseScrollState`, and `UseSpringState`, all of which build on the same positional/keyed slot table).

### Deterministic Unmount Cleanup

Etch does **not** have a separate `OnUnmount` hook function; instead, **unmount cleanup is built directly into `ui.Use`** (and `NodeAnchor.OnUnmount` for individual node anchors):

- If the type `T` returned by `ui.Use(c, init)` implements either **`Dispose()`** or **`Close() error`**, Etch automatically extracts and stores that disposer.
- When the slot disappears from a conditional branch, when the enclosing scope unmounts, or when `view.Detach()` runs, Etch invokes all registered disposers in **LIFO (reverse creation) order**, detaches all reactive scope and leaf subscriptions, releases motion/scroll channels, and cancels timers and tasks.

```go [live_feed.go]
type subscriptionGuard struct {
	unsub func()
}

func (g subscriptionGuard) Dispose() {
	if g.unsub != nil {
		g.unsub()
	}
}

func LiveFeed(c *ui.Ctx, bus *EventBus) {
	latest := ui.UseState(c, "")

	// Subscribes once on mount; calls Dispose() automatically on unmount or View.Detach().
	ui.Use(c, func() subscriptionGuard {
		return subscriptionGuard{
			unsub: bus.Subscribe(func(msg string) {
				latest.Set(msg)
			}),
		}
	})

	ui.TextState(c, latest)
}
```

::callout
+++
type = "important"
title = "Slot-stability rule"
+++
Like hooks in other declarative frameworks, positional `ui.Use` / `ui.UseState` / `ui.UseRef` / `ui.Task` / `ui.Every` slots are keyed by `(enclosing ui.Key path, ordinal)`. If you call `ui.UseState` inside a conditional `if` branch without wrapping the branch in `ui.Key(c, ...)`, shifting ordinals can collide or swap slot types (in dev builds, Etch emits a `hook_type_mismatch` or `duplicate_use_key` warning). Wrap dynamic branches in `ui.Key(c, "branch-name", func() { ... })`.
::

## Lexical Identity and Keyed Lists (`ui.Key` and `ui.For`)

### `ui.Key`

`ui.Key[K comparable](c *ui.Ctx, k K, fn func())`{.ts-type} mixes `k` into the active build frame's 64-bit FNV path hash and resets child, `Use`, and motion ordinals inside `fn`. Use `ui.Key` whenever:

- Siblings can appear, disappear, or reorder conditionally.
- Two branches render similar widgets that must **not** share retained focus, scroll position, local `UseState`, or animations.

```go [keyed_branch.go]
if editing.Get(c) {
	ui.Key(c, "editor", func() {
		EditorPane(c, doc)
	})
} else {
	ui.Key(c, "preview", func() {
		PreviewPane(c, doc)
	})
}
```

### `ui.For` and `ui.ForOpts`

`ui.For` renders a slice of items where **each item gets its own keyed retained memoized scope**:

```go [for_list.go]
ui.For(c, notes, func(n Note) string { return n.ID }, func(c *ui.Ctx, n Note) {
	NoteRow(c, n)
})
```

- **Keyed reconciliation & memoization:** When items reorder, insert, or filter, surviving items keep their retained arena subtrees, focus, `UseState`, and animations intact—clean item scopes are **not** re-executed unless their own `State`, read `ContextKey`, or subscribed `Env` changed.
- **Automatic O(log N) lazy virtualization:** When `ui.For` runs inside a scrollable `Col` or `Row` (with `MainAlign: AlignStart`, non-RTL horizontal, non-floating, and non-hugging cross-axis for `Stretch`/`Center`/`End`), Etch automatically backs the list with a **Fenwick prefix tree (`forList`)**! Off-screen items beyond a `2× viewport` (minimum `1024 DIP`) overscan window are **deferred**—neither their Go closures nor their child nodes are built until scrolled into view, and variable item heights are measured incrementally on demand.

#### Controlling Virtualization

| Call Form | Behavior |
| :--- | :--- |
| `ui.For(c, items, keyFn, render)` | Uses `ForVirtualizeAuto`: probes up to 4 initial items to estimate extent and activates virtualization automatically when estimated total extent exceeds `1.5 × (viewport + overscan)`. |
| `ui.For(c, items, keyFn, render, ui.ForOpts{UniformExtent: itemHeight})` | Skips initial extent probing for instant exact scrollbars on fixed-height lists (e.g., 100,000-row log viewers). |
| `ui.For(c, items, keyFn, render, ui.ForOpts{EstimatedExtent, UniformExtent, Virtualize})` | Full control where `Virtualize` is `ForVirtualizeAuto`, `ForVirtualizeAlways`, or `ForVirtualizeNever`. |

::callout
+++
type = "important"
title = "Mutable rows inside ui.For"
+++
Because `ui.For` preserves clean item scopes across parent rebuilds, mutating a field inside `items[i]` while keeping the same key will **not** re-run `render` for an already-built item if `render` only reads plain struct fields! For mutable rows, either pass `*ui.State[RowData]` per item, include a revision in the key only when full remount is acceptable, or subscribe to a `ui.State` / `ui.ProvideState` context inside `render`.
::

## Top-Down Context (`ui.Provide`, `ui.ProvideState`, `ContextKey.Get`)

Context passes typed values down the tree without threading parameters through every intermediate function, while participating cleanly in `ui.Scope` and `ui.Memo` invalidation.

```go [context_theme.go]
type Theme struct {
	Surface ui.Color
	Accent  ui.Color
	Text    ui.Color
}

var ThemeCtx = ui.NewContext(Theme{
	Surface: ui.Hex(0xFFFFFF),
	Accent:  ui.Hex(0x4F46E5),
	Text:    ui.Hex(0x0F172A),
})
```

### Static vs. Reactive Context

- **`ui.Provide(c, key, val, body)`** — Pushes a plain value `val` for `key`. When a parent rebuilds with a changed `val` (compared using `key`'s comparable equality), Etch automatically invalidates any clean descendant `Memo`/`For` scope that read `key` (tracked via `ctxReads` and `ctxSubtreeReads`).
- **`ui.ProvideState(c, key, st, body)`** — Pushes a reactive `*ui.State[T]`{.ts-type} pointer. Descendants calling `key.Get(c)` subscribe directly to `st`. Updating `st.Set(...)` **wakes only the leaf scopes that read `key`**, leaving all intermediate clean `Memo` scopes completely untouched!
- **`key.Get(c)`** — Returns the nearest ancestor binding (or `key`'s fallback value if none was provided).

```go [provide_state.go]
// Top of app — reactive theme that skips intermediate clean Memo scopes on toggle:
ui.ProvideState(c, ThemeCtx, model.Theme, func() {
	MainLayout(c)
})

// Deep inside any component:
theme := ThemeCtx.Get(c)
ui.Text(c, "Hello").Fg(theme.Text)
```

### When to Use `NewState` vs. `UseState` vs. `Provide` vs. `ProvideState`

| API | Ownership & Lifetime | Scope Invalidation | Best For |
| :--- | :--- | :--- | :--- |
| **`ui.NewState(initial)`** | App model / outside builder; lives until GC'd; shareable across windows & flyouts. | Only scopes calling `.Get(c)` (or zero-rebuild leaves). | Application state, document models, multi-window shared state, background service bridges. **Never call inside a builder function.** |
| **`ui.UseState(c, initial)`** | Component-local slot tied to `(ui.Key path, ordinal)`; disposed on unmount. | Only scopes calling `.Get(c)` (or zero-rebuild leaves). | Local UI state (expanded toggle, search draft, hover/open flag, request counter) that resets cleanly when the component unmounts. |
| **`ui.Provide(c, key, val, body)`** | Value pushed from an ancestor during build (compared by equality). | Invalidates any clean descendant `Memo`/`For` scope that read `key` when `val` changes. | Deriving subtree tokens from `c.Env()` at root (e.g., `tokensFor(c.Env().Dark)`), overriding section themes or feature flags for a branch. |
| **`ui.ProvideState(c, key, st, body)`** | Reactive `*ui.State[T]` pushed down the tree. | Wakes **only leaf scopes** calling `key.Get(c)`—intermediate clean `Memo` scopes never run. | High-fanout app-wide reactive state (theme store, active user, selection store) where intermediate layout panes should stay untouched on change. |

## Direct Node Handles (`ui.Ref` and `ui.UseRef`)

A `*ui.Ref`{.ts-type} is a lightweight, allocation-free, generation-checked reference to a single retained node (`h.Ref(ref)`). Unlike global string keys, `Ref`s cannot collide across sibling components and become invalid deterministically when the target node unmounts.

```go [ref.go]
inputRef := ui.UseRef(c) // Retained across rebuilds; or ui.NewRef() for external storage
```

| Method on `*ui.Ref` | Thread Safety | Behavior |
| :--- | :--- | :--- |
| `h.Ref(r)` | UI thread (build) | Binds node `h` to `r`. Binding the same `Ref` to two live nodes in the same frame triggers a `duplicate_ref` dev warning. |
| `r.Focus(opts ...FocusOpts)` | **UI thread only** | Moves keyboard focus to the node. Safe to call during build (queues a same-frame post-layout focus transition even if `h.Ref(r)` runs later in the pass). |
| `r.Blur()` | **UI thread only** | Clears focus if `r`'s node is currently focused. |
| `r.IsFocused() bool` | **UI thread only** | Reports whether `r`'s node currently holds keyboard focus. |
| `r.IsFocusVisible() bool` | **UI thread only** | Reports whether keyboard focus rings should be drawn on `r`'s node. |
| `r.FocusWithin() bool` | **UI thread only** | Reports whether `r`'s node or any descendant holds keyboard focus. |
| `r.ScrollIntoView(opts ...ScrollIntoOpts)` | **UI thread only** | Scrolls ancestor `Scroll` containers to reveal `r`'s node (also queues cleanly if called during build). |
| `r.RequestDraw()` | **Goroutine-safe** | Schedules a zero-rebuild commit of the node's `Draw`/`DrawOver` hook without touching the UI tree. |
| `r.Bounds() (geom.RectF, bool)` | **UI thread only** | Returns resolved bounds in surface DIPs and whether the node is currently mounted (realizing deferred virtualized ancestors if needed). |
| `r.Key() ui.NodeKey` | **UI thread only** | Returns the bound node's hierarchical `NodeKey` (`0` if unmounted). |

::callout
+++
type = "warning"
title = "Important *ui.Ref thread-safety rule"
+++
**Only `r.RequestDraw()` is goroutine-safe.** Calling `Focus`, `Blur`, `IsFocused`, `IsFocusVisible`, `FocusWithin`, `ScrollIntoView`, `Bounds`, or `Key` from a background goroutine is a data race on unprotected `View` arena fields—always marshal them onto the UI thread with `view.Post(func() { ref.Focus() })`.
::

## Scope-Bound Background Work (`ui.Task`)

`ui.Task[K comparable](c *ui.Ctx, key K, fn func(ctx context.Context))`{.ts-type} ties a background goroutine's lifecycle directly to a UI scope and a comparable `key`:

- **Unchanged key:** Rebuilding the scope with the same `key` is a no-op (no duplicate goroutines).
- **Changed key:** Cancels the previous task's `ctx` (non-blocking) and immediately launches `fn` with a fresh `context.Context`.
- **Unmount or `View.Detach()`:** Cancels `ctx` deterministically without blocking the UI thread.
- **Returning data to UI:** Mutate goroutine-safe `*ui.State[T]`{.ts-type} cells (`Set`, `Update`, `Touch`). **Never** capture `*ui.Ctx` inside `fn`.

```go [user_profile.go]
func UserProfile(c *ui.Ctx, userID string) {
	loading := ui.UseState(c, true)
	profile := ui.UseState[*Profile](c, nil)
	errState := ui.UseState[error](c, nil)

	ui.Task(c, userID, func(ctx context.Context) {
		loading.Set(true)
		p, err := api.FetchProfile(ctx, userID)
		if ctx.Err() != nil {
			return // Stale request canceled because userID changed or scope unmounted
		}
		profile.Set(p)
		errState.Set(err)
		loading.Set(false)
	})

	if loading.Get(c) {
		ui.Text(c, "Loading...")
		return
	}
	if err := errState.Get(c); err != nil {
		ui.Text(c, err.Error()).Fg(ui.Hex(0xEF4444))
		return
	}
	if p := profile.Get(c); p != nil {
		ui.Text(c, p.Name).FontSize(18)
	}
}
```

For testing and graceful shutdown, `*ui.View` exposes:
- `v.ActiveTasks() int` — Count of currently running `ui.Task` goroutines.
- `v.WaitTasks(ctx context.Context) error` — Blocks until all running tasks exit or `ctx` expires.

### Action-Triggered Async Work (Save / Refresh)

The `UserProfile` example above starts automatically on mount whenever `userID` changes. For **user-triggered** HTTP/DB actions (clicking "Save" or "Refresh") that still need automatic cancellation on re-click or unmount, gate `ui.Task` behind an incrementing `reqID` state (or derive a context from `ViewOptions.Context` when the work should outlive a single component):

```go [save_bar.go]
func SaveDocumentBar(c *ui.Ctx, doc *ui.State[string]) {
	reqID := ui.UseState[uint64](c, 0)
	saving := ui.UseState(c, false)
	saveErr := ui.UseState[error](c, nil)

	// Re-runs only when reqID increments (> 0); automatically cancels an
	// in-flight save if the user clicks Save again or this scope unmounts.
	if id := reqID.Get(c); id > 0 {
		payload := doc.Peek()
		ui.Task(c, id, func(ctx context.Context) {
			saving.Set(true)
			saveErr.Set(nil)
			err := api.SaveDocument(ctx, payload)
			if ctx.Err() != nil {
				return // Superseded by a newer save or canceled on unmount
			}
			saveErr.Set(err)
			saving.Set(false)
		})
	}

	ui.Row(c).Gap(10).Cross(ui.AlignCenter).Body(func() {
		busy := saving.Get(c)
		label := "Save"
		if busy {
			label = "Saving..."
		}
		ui.Box(c).PadXY(14, 8).Radius(6).Bg(ui.Hex(0x4F46E5)).Disabled(busy).
			OnClick(func(*ui.InputEvent) {
				reqID.Set(reqID.Peek() + 1)
			}).
			Body(func() { ui.Text(c, label).Fg(ui.Hex(0xFFFFFF)) })

		if err := saveErr.Get(c); err != nil {
			ui.Text(c, err.Error()).Fg(ui.Hex(0xEF4444))
		}
	})
}
```

::callout
+++
type = "tip"
title = "Background work that must outlive a view or tab"
+++
If clicking "Save" should finish even if the user immediately switches tabs (unmounting the component), launch the goroutine against your app-wide `context.Context` (also passed to `ui.ViewOptions.Context`) and write status back to an app-owned `*ui.State[T]` (or marshal UI-thread calls via `view.Post`).
::

## Scope-Bound Timers (`ui.Every`, `ui.After`)

Instead of spawning one `time.Ticker` goroutine per widget, Etch runs a **single min-heap timer scheduler** per `ui.View` (`timer.go`). Callbacks execute on the UI thread, disarm automatically on unmount or `View.Detach()`, and integrate seamlessly with `uitest`'s deterministic virtual clock.

::param-field
+++
name = "ui.Every"
type = 'func(c *Ctx, active bool, interval time.Duration, onTick func())'
+++
Fires `onTick` repeatedly every `interval` while `active` is `true` (catch-up capped to 1 tick per wakeup to prevent tick storms after sleep).
::

::param-field
+++
name = "ui.After"
type = 'func(c *Ctx, active bool, delay time.Duration, onDone func(), key ...uint64)'
+++
Fires `onDone` once after `delay` while `active` is `true` and disarms when `active` becomes `false`. When an optional trailing `key` is provided, **re-arms** whenever `key` or `delay` changes—ideal for debouncing search input or resetting toast auto-dismiss timeouts.
::

```go [debounce.go]
// Debounce a search query by 200ms using keyed ui.After.
// Increment rev on every edit (or pass a uint64 hash of query such as fnv64a(query))
// so the trailing key changes and ui.After re-arms the 200ms deadline on each keystroke:
rev := ui.UseState[uint64](c, 0)

edit.TextInput(c, queryState, edit.TextInputOpts{
	Placeholder: "Search...",
	OnChange: func(string) {
		rev.Set(rev.Peek() + 1)
	},
})

query := queryState.Get(c)
ui.After(c, query != "", 200*time.Millisecond, func() {
	debouncedQuery.Set(queryState.Peek())
}, rev.Get(c))
```

## Thread-Safety, Reentrancy, and Panic Boundaries

Etch has **no `ui.Dispatch` function**—background goroutines push state directly through thread-safe primitives (`*ui.State[T]`) or marshal UI-thread work through `view.Post(fn)` / `win.Update(fn)` / `etch.RunOnMain(fn)` (see [Main-Thread Dispatch Rules](./app-and-windows.md#main-thread-dispatch-rules-runonmain-update-invalidate)).

### Goroutine-Safe vs. UI-Thread-Only Matrix

| Surface | Thread Safety | Safe Operations / Notes |
| :--- | :--- | :--- |
| `*ui.State[T]` (`Peek`, `Set`, `Update`, `Touch`) | :badge[Goroutine-safe]{variant="tip"} | Mutex-protected; wakes subscribed scopes/leaves automatically. |
| `*ui.ScrollState` (`Offset`, `ScrollTo`, `AnimateTo`, `ScrollBy`, `ApplyScroll`, `ContentSize`, `ViewportSize`) | :badge[Goroutine-safe]{variant="tip"} | Mutex-protected. (`OffsetX/Y(c)` and `ProgressX/Y(c)` are build-pass only.) |
| `*ui.SpringState` (`Value`, `Target`, `Set`, `AnimateTo`) | :badge[Goroutine-safe]{variant="tip"} | Mutex-protected. (`Float(c)` is build-pass only.) |
| `*ui.View` resource, post & task methods | :badge[Goroutine-safe]{variant="tip"} | `Post`, `RequestFrame`, `UploadImage`, `UploadImageBytes`, `DeleteImage`, `Register/Update/DeleteTexture`, `Register/Update/DeleteMaterial`, `UseShader`, `ActiveTasks`, `WaitTasks`. |
| `(*ui.Ref).RequestDraw()` | :badge[Goroutine-safe]{variant="tip"} | Atomic ref lookup + thread-safe draw wake. |
| `*text.System` (`gfx/text`) | :badge[Goroutine-safe]{variant="tip"} | Internally synchronized for shaping and font lookup. |
| `etch.App` / `*etch.Window` / `etch.Screen` | :badge[Goroutine-safe]{variant="tip"} | Transparently marshaled to the OS main thread (except `etch.App.Run()`, which must run on `main()`). |
| `*ui.Ctx`, `ui.Handle`, `ui.Float`, reactive `ui.Color`, `*ui.Canvas` | :badge[UI thread only]{variant="warning"} | Per-frame scratch arenas (build/draw pass); never store across frames or pass to goroutines. |
| `(*ui.State[T]).Get(c)` | :badge[UI thread only]{variant="warning"} | Build pass only; subscribes `c`'s active scope. Use `Peek()` outside build passes. |
| `*ui.Ref` (`Focus`, `Blur`, `IsFocused`, `IsFocusVisible`, `FocusWithin`, `ScrollIntoView`, `Bounds`, `Key`) | :badge[UI thread only]{variant="warning"} | Mutates/reads unprotected `View` fields; marshal via `view.Post(...)` from background goroutines. |
| `*ui.View` (`Focus`, `Blur`, `FocusedKey`, `IsFocused`, `IsFocusVisible`, `FocusWithin`, `FocusTakesText`, `SyncTextInput`) | :badge[UI thread only]{variant="warning"} | Marshal via `view.Post(...)` from background goroutines. |

### Lock Reentrancy and Panic Boundaries

- **No reentrant `State.Update`:** `s.Update(fn)` holds `s.mu.Lock()` while running `fn`. Never call `s.Peek()`, `s.Set()`, `s.Update()`, or `s.Touch()` on `s` inside `fn` (immediate self-deadlock), and avoid nesting updates across multiple `State` cells (lock-order inversion).
- **No implicit panic recovery:** Etch does **not** recover panics inside UI builders, event handlers, timers (`ui.Every`/`ui.After`), `ui.Task` goroutines, `View.Post`, `Window.Update`, or `OnRelease` hooks—an unrecovered panic terminates the process. Only `sys/transfer.Lazy` providers (returned as `transfer.ErrProviderPanic`) and `Handle.Selectable`'s default clipboard write recover panics.

## L2 Scope Rebuilds vs. L1 Direct Leaf/Channel Updates

Understanding what triggers an L2 Go rebuild versus a zero-rebuild L1 update is the key to keeping 120 Hz dashboards, animations, and editors effortless:

| Mechanism | Re-runs Go Scope Closure? | Runs Layout? | Best For |
| :--- | :--- | :--- | :--- |
| **`st.Get(c)` inside `Scope` / `Memo`** | Yes (only subscribed scopes) | Only if layout facets changed | Structural changes, conditional branches, list length changes. |
| **`ui.TextState(c, st, styles...)`** | **No** | Only if text dimensions changed | High-frequency counters, clocks, live telemetry readouts, FPS meters. |
| **`ui.StateColor(c, st)` on `.Bg()` / `.Fg()`** | **No** | **No** | Live status indicator colors, animated theme accents. |
| **`ui.StateFloat(c, st)` / `ui.Spring` / `ui.Transition` on `.BindOpacity()` / `.BindTranslate*()` / `.BindScale*()` / `.BindRotate()`** | **No** | **No** | 60–120 Hz transforms, fades, hover lifts, spring physics, and drag offsets driven directly in L1 [`ChannelBank`](../motion-and-kit/motion.md). |
| **`ref.RequestDraw()`** | **No** | **No** | Re-recording a custom [`Handle.Draw`](../graphics-and-shaders/canvas-images-and-svg.md) / `DrawOver` canvas (charts, waveforms, CAD viewports). |
| **`win.Invalidate()` / `win.Update(fn)`** | Yes (marks root scope dirty) | Yes | Coarse fallback when mutating non-`ui.State` Go structs. |

```go [zero_rebuild_kpi.go]
// Zero-rebuild KPI readout: mutating rpmText or statusColor never re-runs Dashboard!
ui.Row(c).Gap(8).Cross(ui.AlignCenter).Body(func() {
	ui.Box(c).Size(ui.Px(10), ui.Px(10)).Radius(5).Bg(ui.StateColor(c, statusColor))
	ui.TextState(c, rpmText, ui.TextStyle{Size: 20, Weight: 700}).NoWrap()
})
```

## Common Anti-Patterns

1. **Reading high-frequency `State.Get(c)` at the root:** Calling `mouseX.Get(c)` or `elapsed.Get(c)` in your root view rebuilds the whole application every frame. Push reads down into leaf `ui.Scope`s, or switch to `ui.TextState` / `ui.StateColor` / `ui.StateFloat` + `.Bind*`.
2. **Storing `ui.Handle`, `ui.Float`, or reactive `ui.Color` in structs:** They point into per-frame scratch storage and become invalid after the build pass ends. Store `*ui.State[T]`, `*ui.Ref`, `*ui.ScrollState`, or `*ui.SpringState`.
3. **Calling `st.Get(c)` inside an event handler:** Event handlers run outside build passes—use `st.Peek()` inside `OnClick`, `OnKeyDown`, timers, and `ui.Task` callbacks.
4. **Conditional `ui.UseState` / `ui.Use` without `ui.Key`:** Skipping a hook call conditionally shifts the positional ordinal of subsequent hooks in the same scope. Wrap conditional hook-bearing branches in `ui.Key(c, id, func() { ... })`.
5. **Closing over unlisted plain Go values inside `ui.Memo`:** `ui.Memo(c, deps, fn)` skips re-running when `deps == prevDeps` and its reactive inputs are clean. Include changing parent props in `deps` or use `ui.Scope(c, fn)`.
6. **Spawning raw `go func()` inside a builder function:** A raw `go` statement runs on every rebuild and leaks when the component unmounts. Use `ui.Task(c, key, func(ctx context.Context) { ... })`.
7. **Calling `ui.NewState(...)` inside a builder function:** `ui.NewState` allocates a brand-new cell on every rebuild, silently wiping component state, focus, and scroll positions whenever the parent rebuilds. Use `ui.UseState(c, initial)` for component-local state, or construct `ui.NewState` once outside the builder (e.g., on your app model).

## See Also

- [Application Lifecycle and Windows](./app-and-windows.md) — `etch.App`, `etch.NewWindow`, and main-thread rules.
- [Layout](./layout.md) — Box model, flex/grid/wrap, and how retained layout caching works.
- [Motion](../motion-and-kit/motion.md) — `ui.Spring`, `ui.Transition`, `ui.StateFloat`, and zero-rebuild `.Bind*` channels.
- [Presence and FLIP](../motion-and-kit/presence-and-flip.md) — Enter/exit lifecycles with `ui.Presence` and `LayoutTransition`.
- [Architecture](../getting-started/architecture.md) — Deep dive into L2 -> L1 -> L0 slabs, segments, and `ChannelBank`.
- [Testing with uitest](../tooling-and-testing/testing-with-uitest.md) — Virtual-clock testing for `ui.Every`/`ui.After`, `ui.Task`, and scopes.
- [API Reference: `ui` Views, Scopes & State](../../reference/etch-and-ui-api.md) — Exact signatures for `View`, `Ctx`, `Scope`, `State[T]`, `Use`, `For`, and `Task`.
- [Notes App Tutorial (Step 2)](../getting-started/tutorial-notes-app.md#step-2-reactive-state-model-notesmodelgo) — Real-world reactive state and scoped rebuilds.
