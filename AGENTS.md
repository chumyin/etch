# Etch 1.0 — AI Coding Agent Instructions

Start here before editing or generating Go code for `github.com/ekesti/etch`:
- **Read first:** [`llms.txt`](llms.txt) (task-to-file router + token-budgeted doc map) and [`docs/agent-guide.md`](docs/agent-guide.md) (canonical import map, anti-hallucination lookup, invariants, and `ui/uitest` + `etch ctl` verification loop).

## Top 5 Non-Negotiable Etch Rules
1. **Use exact public APIs only:** Never import `internal/*`. Verify symbols against `docs/agent-guide.md` and `docs/reference/*.md` — children mount inside `.Body(func() { ... })`, padding is `.PadAll`/`.PadXY`/`.Pad`, colors use `ui.Hex`/`ui.RGBA` (0..1 floats)/`ui.Transparent()`, and window state key is `etch.WindowOptions.StateKey`.
2. **Respect layout & style invariants:** `ui.Pct(0.5)` is `[0, 1]` (not `0..100`), flex `Shrink` defaults to `0`, `GridPlacement` is 1-based, `ui.Style` is an immutable value type (always assign returns), `.Radius` does not clip without `.Clip(ui.ClipRounded)`, and avoid `Fill`/`Pct`/`Spacer` along a `.Scroll()` axis (`scrollUnbounded = 1e6` DIP).
3. **Preserve scope, threading & lock safety:** Use `st.Get(c)` in narrow `ui.Scope`s (or `ui.Memo(c, deps, fn)` for memoized subtrees) and `st.Peek()` in handlers; `c.Env()`/`c.TextScale()`/`c.HighContrast()` auto-subscribe active scopes (use `ui.Provide` for shared theme tokens); never re-enter `State.Update` on the same `State`; only `Ref.RequestDraw()` is goroutine-safe (marshal other `Ref` methods via `view.Post`).
4. **Run codegen before raw `go` commands:** `etch dev`/`etch build` compile shaders and locales automatically, but raw `go build`/`go test` do **not** — run `etch shaders` after editing `*.etch.wgsl` and `etch i18n gen` after editing `locales/*.json`. Never pass inline closures to `WithSoftware`.
5. **Pure Go & Wayland-only Linux:** Default to `CGO_ENABLED=0` (`-race` requires `CGO_ENABLED=1`). Linux desktop windows require Wayland (`WAYLAND_DISPLAY`); always use headless `ui/uitest` (never `Xvfb`) for tests and CI.

## Verification Commands
```sh
etch shaders && etch i18n gen          # whenever *.etch.wgsl or locales/*.json changed
CGO_ENABLED=0 go build ./...           # zero-CGO compile gate
CGO_ENABLED=0 go test ./...            # standard headless uitest suite
CGO_ENABLED=1 go test -race ./...      # race detector suite
```
For live UI verification, run `etch dev --live` (or `ETCH_PROBE_ADDR=127.0.0.1:0`) and gate with `etch ctl --json chain 'audit layout' 'audit idle' 'warnings' 'screenshot --out /tmp/check.png'`.
