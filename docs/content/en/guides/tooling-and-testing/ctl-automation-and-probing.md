+++
title = "Automation, Control Plane & Probing (etch ctl)"
nav_title = "Automation & Probing (ctl)"
description = "Complete etch ctl live control-plane reference: sessions, UI tree inspection, pixel X-Ray, synthetic input, audits, perf probing, screenshots, chain pipelines, rule triggers, and debugging recipes."
badge = "JSON IPC"
+++

# Automation, Control Plane & Probing (`etch ctl`)

`go tool etch ctl` is Etch's live control-plane CLI for inspecting, profiling, overriding, and automating any running Etch application that exposes a local DevTools/probe control server :badge[Local-Only IPC]{variant="accent"} :badge[JSON & Human Output]{variant="info"} :badge[Zero Inactive Overhead]{variant="tip"}. Both `go tool etch ctl` (CLI / scripts / AI agents) and the GUI DevTools Workbench speak the exact same line-delimited JSON protocol over local-only IPC.

## Connecting & Global Options

```text
go tool etch ctl [--addr <addr>] [--json] [--timeout <dur>] [--no-color] <command> [args...]
```

### Persistent Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--addr` | auto-discovered | Unix socket path (`/tmp/etch-dev-*.sock`, `unix://...`) or loopback TCP address (`127.0.0.1:PORT`, `localhost:PORT`). Non-loopback TCP hosts are refused for safety. |
| `--json` | `false` | Emit raw single-line JSON response envelopes (`{"ok":true,"data":...}`) suitable for `jq` and scripts. |
| `--timeout` | command default | Override dial/command timeout (e.g. `5s`, `30000ms`). |
| `--no-color` | `false` | Disable ANSI formatting in human-readable output. |

### Auto-Discovery & Enabling in Non-`etch dev` Runs

When `--addr` is omitted, `go tool etch ctl` resolves the target session automatically from:
1. `ETCH_DEV_CTL` or `ETCH_PROBE_ADDR` environment variables.
2. `.etch-dev.addr` in the current working directory.
3. Active sessions in the local session registry (`go tool etch ctl sessions`).

To expose the control plane in a standalone `go run` or custom binary without [`go tool etch dev`](./live-mode-and-devtools.md), set `ETCH_PROBE_ADDR` (and optionally `ETCH_PROBE`):

```bash [probe-standalone.sh]
ETCH_PROBE_ADDR=127.0.0.1:9229 ETCH_PROBE=default go run ./cmd/myapp
```

When neither `ETCH_DEV_CTL` nor `ETCH_PROBE_ADDR` is set, the control server does not start (`0` goroutines, `0` bytes).

### Agent / CI Verification Quick-Recipe

For automated scripts, CI smoke jobs, and AI coding agents, combine non-interactive flags (`--json`, `--no-color`, `--timeout`, `--addr`) with a single `chain` pipeline:

:::steps
::step{title="Launch a probe-enabled session"}
Either run `go tool etch dev --live ./cmd/myapp` (required for `screenshot` and `capture`) or start a standalone binary with an ephemeral loopback port:

```bash [launch-probe.sh]
ETCH_PROBE_ADDR=127.0.0.1:0 ETCH_PROBE=default go run ./cmd/myapp &
```

Discover the bound address programmatically via `go tool etch ctl --json --no-color sessions` (or pass an explicit `--addr 127.0.0.1:9229` / Unix socket path).
::

::step{title="Run a deterministic verification gate in one round-trip"}
`chain` exits with code `1` if any step fails:

```bash [verify-gate.sh]
go tool etch ctl --json --no-color --timeout 20s --addr "$ADDR" chain \
  'input click --test-id open-settings' \
  'wait_idle_ms 3000' \
  'audit layout' \
  'audit idle' \
  'warnings' \
  'screenshot --out ci-artifacts/settings.png'
```

- `audit layout` catches `invalid_bounds`, `zero_size`, `parent_overflow`, and `clipped_empty`.
- `audit idle` verifies no stuck springs, timers, dirty scopes, or leaked `ui.Task` goroutines remain.
- `warnings` surfaces any deduplicated runtime `DevWarning`s (`duplicate_key`, `layout_cycle`, `hook_type_mismatch`, etc.).
- `screenshot` renders a deterministic software-backend PNG by default (`--backend software`), suitable for visual inspection or diffing without disturbing the live swapchain.
::
:::

---

## Command Reference by Category

### 1. Session & Server

| Command | Usage & Subcommands | Description |
| :--- | :--- | :--- |
| `sessions` | `go tool etch ctl sessions` | List all discovered active Etch dev/probe sessions (PID, mode, app, CWD, socket address). |
| `ping` | `go tool etch ctl ping` | Verify control server connectivity. |
| `status` | `go tool etch ctl status` | Show probe telemetry mask, active overlay, epoch, total frames, wakeups, root rebuilds, jank count, trigger/capture state, runtime backend, and GPU/runtime telemetry. |
| `diag` | `go tool etch ctl diag` | One-shot diagnostic bundle aggregating `status`, `env`, `l1`, `audit`, and `jank bundle` into a single report (or JSON object with `--json`). |
| `windows` | `go tool etch ctl windows` · `go tool etch ctl windows resize <w> <h> [id]` | List all open Etch windows (ID, title, `state_key`, bounds, maximized/fullscreen/focused) or resize a window to `<w>x<h>` DIPs. |
| `capabilities` | `go tool etch ctl capabilities` | Report endpoint capabilities (`live_host`, `attached_panel`, `frame_capture`, `explain_pixel`, `state_vault`, `screenshot`, `chain`, `rules`) and supported command list. |
| `commands` | `go tool etch ctl commands` | List all registered protocol commands on the connected server. |
| `session` | `go tool etch ctl session reload-prepare [noquit]` · `reload-clear` · `quit [reloading]` | Snapshot dev reload state (`Windows` + registered reload hooks), clear preserved reload state, or gracefully exit the running session. |
| `raw` | `go tool etch ctl raw <command> [args...]` | Send a raw protocol command and arguments verbatim without CLI flag rewriting. |

---

### 2. UI Inspection

| Command | Usage & Flags | Description |
| :--- | :--- | :--- |
| `tree` | `go tool etch ctl tree [--filter <substr>] [--depth <N>] [--max-children <N>] [-i\|--interactive] [--flat]` | Inspect the live retained `ui.View` node tree (`ID`, `Kind`, `Bounds`, `TestID`, `Label`, `Role`, focus/hover/disabled flags). Pass `-i` in a TTY to launch the interactive tree navigator (highlights the selected node live in the app window). |
| `node` | `go tool etch ctl node get <id>` · `node focus <id>` · `node override [get [id]\|set <json>\|clear [id]]` · `node reset <id>` · `node clear` | Inspect a single node's full `DevNodeInfo`, move keyboard focus (pass `0` to blur), or apply/list/clear non-destructive transient visual/layout overrides (`bg`, `opacity`, `pad`, `gap`, `w`, `h`, `radius`, `hidden`). |
| `pick` | `go tool etch ctl pick <x> <y>` | Hit-test surface DIP coordinates `(x, y)` and return the topmost alive `ui.NodeID` and `DevNodeInfo`. |
| `highlight` | `go tool etch ctl highlight <node-id\|off>` | Highlight a node's bounds in the live overlay (or `off` to clear). |
| `focus` | `go tool etch ctl focus` | Inspect active keyboard focus (`focused_node_id`, `router_focused`, `test_id`, `label`, `role`, `text_editing`, `ime_active`, `modal_stack`, bounds). |
| `pixel` | `go tool etch ctl pixel <x> <y>` | **Explain Pixel:** Returns final RGBA/hex color at `(x, y)` DIPs, the ordered stack of covering `GPUScene` primitives (index, kind, layer, node ID, transform, bounds, opacity), and the L2 hit stack (`l2_hit_ids`, `l2_top_testid`, `l2_top_label`). |
| `l1` | `go tool etch ctl l1` | Inspect L1 `Surface` (viewport, scale, residency tier, dirty bits, wake reason, active timers, accessibility status), `Pacer`, live [`ChannelBank`](../motion-and-kit/motion.md) motion tracks, `Hit` router, `Probe` counters, and `SceneStore` stats. |
| `xray` | `go tool etch ctl xray` · `go tool etch ctl xray <now\|last\|list\|dump [id]\|clear\|arm>` | Inspect live GPU scene pools, `ChannelBank`, compiled `RDG` passes, and recent attribution — or under `--live`, capture and dump L0 frame snapshots. |
| `tasks` | `go tool etch ctl tasks [--limit <N>\|clear]` | Inspect active and historical scope-bound [`ui.Task`](../core/views-scopes-and-state.md) goroutines (status, age/duration, cancel reason, restarts, leak suspects, callsite) or clear completed history. |
| `warnings` | `go tool etch ctl warnings [--limit <N>\|clear]` | Inspect or clear deduplicated dev-mode `DevWarning` diagnostics (code, severity, message, hint, node/scope ID, callsite). |
| `callsites` | `go tool etch ctl callsites [on\|off\|status]` | Toggle Go `file:line` creation callsite attribution on UI nodes (enabling triggers a full rebuild to populate existing nodes; disabling clears stored maps). |

Example `node override set` JSON payload:

```bash [node-override.sh]
go tool etch ctl node override set '{"node_id":42,"bg":"#1E293B","pad":[12,16,12,16],"radius":10}'
go tool etch ctl node override clear 42
```

---

### 3. Interactive Input & Trace

#### `etch ctl input`

Synthesizes realistic OS-ordered pointer, scroll, drag, keyboard, and text input events — or inspects the recent input dispatch log. Works identically in standalone and `--live` modes.

| Subcommand | Syntax | Description |
| :--- | :--- | :--- |
| `click` | `input click <x> <y>` or `input click <--node ID\|--test-id ID\|--text SUBSTR>` | Move pointer, primary press, and release at coordinates or resolved node center. |
| `rclick` | `input rclick <x y \| selector>` | Secondary (right) click. |
| `dblclick` | `input dblclick <x y \| selector>` | Rapid double-click (`Clicks: 1` then `Clicks: 2`). |
| `hover` | `input hover <x y \| selector>` | Move pointer to coordinates or node center. |
| `type` | `input type <text>` | Synthesize OS-order keyboard + text input events (`KeyPressed → TextInput → KeyReleased` for ASCII, `KeyEnter` for `\n`, `KeyTab` for `\t`, batched `TextInput` for Unicode/CJK/emoji). |
| `key` | `input key <spec>` | Send key press/chord (e.g. `Enter`, `Escape`, `Tab`, `primary+s`, `cmd+shift+k`, `CmdOrCtrl+N`, `ctrl++`). Matches native app menu shortcuts when appropriate. |
| `scroll` | `input scroll <x> <y> <dx> <dy>` · `input scroll <dx> <dy> [--at x,y\|--node ID\|--test-id ID\|--text SUBSTR]` | Dispatch pointer move + scroll wheel delta (note: negative deltas like `0 -30` are passed verbatim without requiring `--`). |
| `drag` | `input drag <x1> <y1> <x2> <y2> [--steps N]` | Press at `(x1, y1)`, interpolate pointer moves, and release at `(x2, y2)`. |
| `log` | `input [log [--limit N\|clear]]` | Show or clear recent input events with hit-test stack, target node, capture, and event outcome (`handled`, `text_input`, `deferred`, `ignored`). |

::callout
+++
type = "tip"
title = "Muscle-memory shortcuts"
+++
`go tool etch ctl` also accepts `click`, `rclick`, `dblclick`, `hover`, `type`, `key`, `scroll`, and `drag` directly as top-level subcommands (e.g., `go tool etch ctl click --test-id save-btn` is shorthand for `go tool etch ctl input click --test-id save-btn`).
::

#### `etch ctl trace`

Records and replays deterministic input traces:

| Subcommand | Syntax | Description |
| :--- | :--- | :--- |
| `start` | `go tool etch ctl trace start` | Begin recording surface input events (and frames). |
| `stop` | `go tool etch ctl trace stop [-o <file.json>]` | Stop recording and print or write trace JSON (`{"events":[...],"frames":[...]}`). |
| `status` | `go tool etch ctl trace status` | Inspect whether recording is active and event count. |
| `replay` | `go tool etch ctl trace replay <file.json\|json>` | Replay a recorded trace file or inline JSON payload into the running app. |
| `clear` | `go tool etch ctl trace clear` | Clear the in-memory trace buffer. |

Recorded JSON files feed directly into `go tool etch trace export` (Perfetto) and `go tool etch trace gen-test` ([`ui/uitest`](./testing-with-uitest.md)), or `go tool etch dev --replay <file.json>`.

---

### 4. Audits

| Command | Description |
| :--- | :--- |
| `go tool etch ctl audit` / `go tool etch ctl audit all` | Run combined `layout` and `idle` audits (and `parity` when supported). |
| `go tool etch ctl audit layout` | Walk every live visible node and flag: `invalid_bounds` (NaN/negative), `zero_size` (collapsed interactive box), `parent_overflow` (child exceeds unclipped non-scroll parent by > 1.5 DIP), and `clipped_empty` (non-scroll interactive node completely clipped out of viewport). |
| `go tool etch ctl audit idle` | Report whether the surface is genuinely idle (`idle: true`) or list exact blockers: `channels` (active motion/scroll tracks), `hover_leases`, `dirty_scopes`, `tasks` (running `ui.Task`s), and `timers`. |
| `go tool etch ctl audit parity` | Compare incremental rendering against a fresh offscreen software reference rebuild (tolerance `maxDelta=2`) and report pixel/frame-plan integrity counters. |

---

### 5. Performance & Probing

| Command | Syntax & Flags | Description |
| :--- | :--- | :--- |
| `summary` | `go tool etch ctl summary [reset]` | Show P50/P95/max totals and per-phase breakdown across frames (pass `reset` to clear accumulators after reading). |
| `frames` | `go tool etch ctl frames [sinceSeq] [--limit N]` | Dump recent `FrameRecord` entries (default ring capacity: 256 frames). |
| `jank` | `go tool etch ctl jank [sinceSeq] [--limit N]` · `go tool etch ctl jank bundle [limit]` | Dump raw sticky jank outliers (capacity: 32) or a correlated `JankBundleResult` combining per-phase timings, wake reason, dirty scopes, blur passes, GC pauses, and Process A host timings. |
| `buckets` | `go tool etch ctl buckets [sinceSec] [--limit N]` | Dump per-second aggregated telemetry buckets. |
| `scopes` | `go tool etch ctl scopes [sinceSeq] [--limit N]` | Dump scope rebuild attributions enriched with scope label, trigger (`state`, `env`, etc.), and source callsite. |
| `spans` | `go tool etch ctl spans [sinceSeq] [--limit N]` | Dump custom probe span tag statistics and recent span records. |
| `memory` | `go tool etch ctl memory [--gc\|gc]` | Snapshot atlas, image, hit-region, residency tier, UI arena (`ArenaNodeCap`, `ArenaNodeLive`, `ArenaTextCap`, `ArenaBytes`), and Go heap stats (pass `--gc` to run `runtime.GC()` first). |
| `probe` | `probe status` · `probe mask [get\|set\|add\|clear <spec>]` · `probe overlay [get\|set <mode>]` · `probe trigger <status\|arm [mask] [postFrames] [budgetMs] [repeat]\|disarm\|now\|dump\|clear>` · `probe capture <status\|start [maxFrames] [wrap\|nowrap]\|stop\|release\|dump [sinceSeq]>` · `probe inputs [sinceSeq] [--limit N]` · `probe reset` / `release` | Runtime control over telemetry bitmask (`off`, `default`, `all`, `frame`, `phases`, `jank`, `attribution`, `gpu`, `memory`, `input`, `spans`), visual overlays (`off`, `damage`, `clips`, `rebuilds`, `layout`, `hits`, `all`), incident triggers, manual frame capture rings, and ring buffer resets/releases. |
| `stream` | `go tool etch ctl stream [interval-ms] [since-seq]` | Stream live NDJSON telemetry ticks (default `250ms`, clamped to `[50ms, 5000ms]`) with frame counts, wakeups, P50/P95/max, and jank counts. |

Shortcuts: `go tool etch ctl mask ...` maps to `probe mask ...` and `go tool etch ctl overlay ...` maps to `probe overlay ...`.

---

### 6. Capture & Automation

#### `etch ctl screenshot` (alias `shot`)

Renders and saves a PNG screenshot of the live app or a specific UI node (available under `go tool etch dev --live`).

```text
go tool etch ctl screenshot [out.png] [-o|--out <path>] [--inline] [--backend <auto|metal|vulkan|software>]
                            [--crop <x,y,w,h>] [--crop-px <x,y,w,h>] [--node <id>] [--pad <dip>] [--scale <f>]
```

::callout
+++
type = "note"
title = "Software Backend by Default"
+++
When `--backend` is omitted, `go tool etch ctl screenshot` clones the latest `ETCHFRM2` scene snapshot off the main thread and renders via Etch's deterministic **software backend** (`rt.NewOffscreenRenderer("software", ...)`), guaranteeing reliable headless/CI readback without disturbing the live GPU swapchain. If you pass `--backend auto` (or `metal`/`vulkan`/`d3d12`), Etch attempts offscreen GPU readback first and falls back automatically to the software backend if readback is unavailable.
::

Returns path, pixel dimensions, scale, active backend, byte size, SHA-256 hash, `frame_seq`, and encode duration (plus `png_base64` when `--inline` is set). If neither `-o` nor `--inline` is specified, writes to a temporary file `/tmp/etch-shot-<ms>.png`.

#### `etch ctl capture` (Live Host Frame Capture & Scrubber)

Under `--live`, captures L0 `GPUScene` + `RDGPlan` snapshots in Process A:
- `go tool etch ctl capture list` — List recorded captures.
- `go tool etch ctl capture snap` — Capture the current frame immediately.
- `go tool etch ctl capture scrub <id> [maxItems [maxSpans]]` — Freeze the viewport on capture `<id>` drawn up to `maxItems` / `maxSpans`.
- `go tool etch ctl capture scrub exit` (or `off`) — Exit frozen scrubber mode and resume live rendering.

#### `etch ctl chain`

Executes a sequential or conditional pipeline of `ctl` commands server-side in a single round-trip, supporting waits, predicates, variables, and `{{...}}` template expansion.

```bash
go tool etch ctl chain [--file spec.json] [--spec '<json>'] [--continue-on-error] [--var k=v] [--timeout 30s] <step>...
```

Each `ChainStep` JSON object supports:
- **Action kinds:** `cmd` (any `ctl` command), `wait_ms`, `wait_frames`, `wait_idle_ms` (polls `audit idle` until `idle == true`), or `wait_until` (`{"cmd":"...","predicate":"...","timeout_ms":5000,"interval_ms":50}`).
- **Conditionals & Error Handling:** `if` / `unless` JSON predicates evaluated against `prev`, `steps.<id>`, `vars`, `trigger`, `frame`, `seq`; `on_error: "stop" | "continue"`.
- **Nesting & Limits:** Default timeout `15s` (max `120s`), max nesting depth `4`. Exits with code `1` if `ChainResult.OK == false`.

```bash [chain-example.sh]
go tool etch ctl chain \
  'input click --test-id open-settings' \
  'wait_frames 2' \
  'audit layout' \
  'screenshot --out settings.png'
```

#### `etch ctl rule` (and `etch ctl when` shortcut)

Installs zero-allocation, compiled server-side trigger rules that watch live `frame`, `input`, `scope`, or `poll` telemetry and automatically fire a `ChainStep` pipeline when a predicate matches.

```text
go tool etch ctl rule <add|list|get|enable|disable|remove|clear|history|test|wait> [args...]
```

| Subcommand | Description |
| :--- | :--- |
| `rule add` | Add a rule via `--file spec.json`, inline JSON, or flags: `--on`/`--when <expr>`, `--event <frame\|input\|scope\|poll\|manual>`, `--poll-cmd`, `--poll <dur>`, `--id`, `--name`, `--post-frames <N>`, `--debounce <N>`, `--cooldown <dur>`, `--cooldown-frames <N>`, `--once`, `--max <N>`, `--include-cold`, `--disabled`, `--do <step>` (repeatable), `--wait [timeout]`. |
| `when <expr> --do ...` | Top-level shorthand for `rule add --on <expr> --do ...`. |
| `rule list` / `get <id>` | Inspect registered rules, enabled state, fire counts, and dropped counts. |
| `rule enable <id>` / `disable <id>` | Toggle a rule without removing it. |
| `rule remove <id>` (aliases `rm`, `del`) / `clear` | Delete one or all rules. |
| `rule history [id] [limit]` | Inspect recent rule fire records (up to 64 kept in ring). |
| `rule test <id>` (alias `fire`) | Manually trigger a rule's action chain immediately. |
| `rule wait <id> [timeout]` | Block until rule `<id>` fires (default `10s`, max `120s`) and return the `RuleFireRecord`. |

**Compiled predicate expressions** support `&&`/`and`, `||`/`or`, `!`/`not`, `==`, `!=`, `>`, `>=`, `<`, `<=`, `~=` (substring), `%` (modulo), `every N`, and duration suffixes (`ns`, `us`, `ms`, `s`):

::param-field
+++
name = "Frame predicate fields"
type = 'frame event'
+++
`total_ms`, `budget_ms`, `jank`, `root_rebuild`, `full_damage`, `draws`, `instances`, `rebuilt_scopes`, `upload_bytes`, `damage_rects`, `blur_passes`, `wake` (`input`/`motion`/`dirty`/`env`/`resize`/`explicit`), `item_count`, `active_channels`, `scratch_rt_bytes`, `phase.input_ms`, `phase.animate_ms`, `phase.build_ms`, `phase.layout_ms`, `phase.compile_ms`, `phase.gpu_encode_ms`, `phase.gpu_present_ms`, `phase.render_ms`, `phase.access_ms`.
::

::param-field
+++
name = "Input predicate fields"
type = 'input event'
+++
`input.duration_ms`, `input.kind`, `input.outcome`, `input.x`, `input.y`, `input.hit_node`, `input.has_hit`, `input.needs_l2`, `input.hover_changed`, `input.press_changed`, `input.focus_changed`.
::

::param-field
+++
name = "Scope predicate fields"
type = 'scope event'
+++
`scope.id`, `scope.frame`, `scope.reason` (`dirty_scope`, `env_change`, `state_mutation`, `structural_watch`, `root_fallback`).
::

---

### 7. Environment & Overrides

| Command | Usage & Subcommands | Description |
| :--- | :--- | :--- |
| `env` | `go tool etch ctl env [get]` · `env set <k=v ...>` · `env <key> <val\|reset>` · `env reset` | Inspect or override live surface environment keys: `dark` (`on`/`off`/`reset`), `rtl`, `scale` (e.g. `1.0`, `1.5`, `2.0`), `text-scale`, `reduce-motion`, `high-contrast`, `locale`, `access` (`on`/`off`). |
| `motion` | `go tool etch ctl motion [status]` · `pause` / `resume` · `scale <float>` · `step [duration]` · `reduced <on\|off>` · `reset` | Inspect active `ChannelBank` motion tracks or control the live motion clock. `step` defaults to `16.67ms` (`16666667ns`) if no duration is passed (e.g. `go tool etch ctl motion step 16ms`). |
| [`i18n`](../platform-and-system/i18n-and-localization.md) | `go tool etch ctl i18n [status]` · `go tool etch ctl i18n locale <tag\|reset>` | Inspect active locale, preferred/supported languages, RTL flag, and catalog stats — or switch the transient dev locale live (`zh-Hans`, `ja`, `en-XA`, `ar-XB`, `reset`). |
| `token` | `go tool etch ctl token [list]` · `token set <name> <hex\|float>` · `token apply '<json>'` | List registered live color/float design tokens or apply zero-rebuild overrides. |
| `devparam` | `go tool etch ctl devparam patch '<json>'` · `devparam reset` | Apply or clear Tier 0 live-patched scalar literal slots. |
| `mount` | `go tool etch ctl mount [get]` · `mount set '<MountConfig json>'` | Inspect or configure DevTools Workbench placement (`mode`: `in_window`, `attached_panel`, `detached_window`; `edge`: `left`/`right`/`bottom`; `open`, `width`, `height`). |
| `vault` | `go tool etch ctl vault [list\|clear]` | List persisted Process A `StateVault` keys and byte totals, or clear all stored entries. |

---

## Practical Debugging Recipes

### Recipe 1: Diagnose a Jank Spike & Scope Rebuild Storm

When animations stutter or scrolling drops frames, correlate the slow frame with which `ui.Scope` rebuilt and why:

```bash [recipe-jank.sh]
# 1. Enable callsite attribution and full attribution telemetry
go tool etch ctl callsites on
go tool etch ctl probe mask add phases,jank,attribution,gpu

# 2. Reproduce the stutter in the app, then pull the correlated jank bundle
go tool etch ctl jank bundle --limit 5

# 3. Inspect which scopes rebuilt most recently and what triggered them
go tool etch ctl scopes --limit 20

# 4. Or install a one-shot trigger rule to auto-capture the next jank frame > 20ms
go tool etch ctl when 'total_ms > 20ms' --once \
  --do 'capture snap' \
  --do 'jank bundle 1' \
  --do 'screenshot -o jank-frame.png' \
  --wait 30s
```

Look for `root_rebuild: true`, unexpectedly high `rebuilt_scopes`, large `blur_passes`, or `gc_pause_ns` spikes in the output.

### Recipe 2: Pause & Single-Step Motion Clocks Mid-Transition

Debug spring overshoots, [`ui.Presence`](../motion-and-kit/presence-and-flip.md) enter/exit choreography, or FLIP layout transitions frame-by-frame:

```bash [recipe-motion.sh]
# Freeze the motion clock before triggering an interaction
go tool etch ctl motion pause

# Trigger the UI transition (e.g., open a drawer or switch tab)
go tool etch ctl click --test-id toggle-drawer

# Advance deterministically one 60Hz frame at a time and capture each frame
go tool etch ctl motion step 16ms && go tool etch ctl screenshot -o frame-01.png
go tool etch ctl motion step 16ms && go tool etch ctl screenshot -o frame-02.png
go tool etch ctl motion step 16ms && go tool etch ctl screenshot -o frame-03.png

# Inspect live spring/tween values & velocities at the current tick
go tool etch ctl motion status

# Resume normal 1.0x playback
go tool etch ctl motion reset
```

### Recipe 3: Inspect Pixel Primitive Stacks & Compositing Overlaps

When a pixel has an unexpected color, shadow halo, or broken hit target at DIP coordinate `(340, 128)`:

```bash [recipe-pixel.sh]
# 1. Explain the exact pixel RGBA, every covering GPUScene item, and L2 hit stack
go tool etch ctl pixel 340 128

# 2. Inspect the topmost L2 node's box model, clip mode, opacity, and callsite
go tool etch ctl pick 340 128

# 3. Inspect active RDG passes and GPU cull/RDG mode
go tool etch ctl xray

# 4. Crop a zoomed screenshot of just that node (with 8 DIP padding)
go tool etch ctl screenshot --node 42 --pad 8 -o node-42.png
```

### Recipe 4: Automated CI Smoke Test & Layout/Idle Audit Pipeline

Drive an entire user journey against a live app and fail automatically on layout overflow, zero-size interactive elements, or stuck animations:

```bash [recipe-ci-smoke.sh]
go tool etch ctl --json chain --timeout 20s \
  'input click --test-id new-note-btn' \
  'input type "Release Checklist"' \
  'input key Enter' \
  'wait_idle_ms 3000' \
  'audit layout' \
  'audit idle' \
  'screenshot --out ci-artifacts/new-note.png' \
  | jq '{ok: .data.ok, executed: .data.executed, layout_issues: .data.steps[4].data.issues | length, idle: .data.steps[5].data.idle}'
```

### Recipe 5: Record a User Flow & Export to Perfetto or `ui/uitest`

```bash [recipe-trace.sh]
# Start recording while interacting with the app
go tool etch ctl trace start
# ... click, type, scroll in the app ...
go tool etch ctl trace stop -o flows/edit-note.json

# View input + frame timings in ui.perfetto.dev
go tool etch trace export flows/edit-note.json -o flows/edit-note.perfetto.json

# Generate a deterministic Go uitest helper function
go tool etch trace gen-test flows/edit-note.json -o edit_note_replay_test.go --pkg notes_test --name replayEditNote
```

---

## See Also

- [CLI Reference (`etch`)](./cli-reference.md)
- [Live Mode & DevTools Workbench](./live-mode-and-devtools.md)
- [Testing with `ui/uitest`](./testing-with-uitest.md)
- [Motion & Springs](../motion-and-kit/motion.md)
- [Backends & Performance](../graphics-and-shaders/backends-and-performance.md)
- [API Reference: `ui.View.Dev()` (`DevView`)](../../reference/etch-and-ui-api.md#dev--diagnostics-devview) — Programmatic inspection alongside `go tool etch ctl`.
