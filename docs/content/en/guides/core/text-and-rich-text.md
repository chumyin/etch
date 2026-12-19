+++
title = "Text and Rich Text"
nav_title = "Text & Rich Text"
description = "Render native-shaped typography with ui.Text, zero-rebuild ui.TextState, incremental ui.TextSource, clickable ui.RichText, Handle.Selectable, and gfx/text (CoreText, DirectWrite, Pango)."
+++

# Text and Rich Text

Two layers: declarative `ui` primitives (`ui.Text`, `ui.TextState`, `ui.TextSource`, `ui.RichText`, `Handle.Selectable`) over pure-Go `gfx/text` bindings to **CoreText** (macOS), **DirectWrite** (Windows), and **Pango** (Linux) :badge[CGO_ENABLED=0]{variant="accent"}.

::blueprint
+++
label = "Typography pipeline: ui.Text, TextState, TextSource, or RichText feeds the native Platform Shaper (CoreText/DirectWrite/Pango), runs Line Break, BiDi, and Truncation, and rasterizes to the shared GPU Glyph Atlas or extracts Vector Outlines."
grid = [56, 13]
parts = [
  { id = "src", at = [0.5, 4.3], size = [11.5, 4.4], label = "ui.Text / Source", note = "TextState · RichText", fill = "solid" },
  { id = "shape", at = [15, 4.3], size = [12, 4.4], label = "Native Shaper", note = "CoreText · DW · Pango", accent = true },
  { id = "wrap", at = [30, 4.3], size = [11, 4.4], label = "Break & BiDi", note = "Balance · Ellipsis" },
  { id = "atlas", at = [44, 1.4], size = [11.5, 3.8], label = "Glyph Atlas", note = "GPU bitmap pages", fill = "dots" },
  { id = "vec", at = [44, 7.6], size = [11.5, 3.8], label = "Vector Outlines", note = "text.GlyphPath", fill = "hatch" },
]
links = [
  { from = "src.e", to = "shape.w", style = "signal" },
  { from = "shape.e", to = "wrap.w", style = "signal" },
  { from = "wrap.e:0.3", to = "atlas.w", label = "body", style = "signal" },
  { from = "wrap.e:0.7", to = "vec.w", label = "large / rot" },
]
+++
::

## `ui.Text`, `ui.TextState`, and `ui.TextSource`

### Choosing the Right Text Primitive

| Primitive | Signature | When to Use |
| :--- | :--- | :--- |
| **`ui.Text`** | `ui.Text(c, s, styles...)` | Everyday labels, headings, paragraphs, and static/scope-driven text. |
| **`ui.TextState`** | `ui.TextState(c, state, styles...)` | High-frequency reactive strings (`*ui.State[string]`)—updates leaf text directly **without rebuilding the enclosing Go scope**. |
| **`ui.TextSource`** | `ui.TextSource(c, src, styles...)` | Large, incrementally editable multi-paragraph documents backed by a `*text.Source` B-tree rope and lazy `text.DocLayout`. |
| **`ui.RichText`** | `ui.RichText(c, spans...)` | Inline mixed-style text (colors, weights, italics, backgrounds, underlines, strikethroughs, and clickable inline links). |

All four inherit ambient `ui.WithTextStyle` and `ui.WithFg` defaults from `env_cascade.go` and return a standard `ui.Handle`.

### Styling and Typography Modifiers on `Handle`

`ui.TextStyle` aliases `text.Style`:

```go [style.go]
type Style struct {
	Family        string  // Comma-separated fallback list; "" or "system-ui", "monospace"
	Size          float32 // DIPs (0 defaults to 14)
	Weight        int     // 100 (thin)..900 (black); 0 defaults to 400
	Italic        bool
	LineHeight    float32 // Multiplier of Size; 0 uses font's natural line spacing
	LetterSpacing float32 // Extra DIPs after every character (negative tightens)
	Features      string  // Comma-separated OpenType tags, e.g. "tnum, liga=0, salt=2"
	Lang          string  // BCP-47 language tag (e.g. "ja", "zh-Hant", "ko") for glyph selection & line breaking
	TabSize       float32 // Tab stop width in space advances (0 = platform default)
}
```

Convenient chainable modifiers on text handles:

| Method | Effect |
| :--- | :--- |
| `.TextStyle(ui.TextStyle{...})` | Replaces style (merging over ambient `EnvTextStyle`). |
| `.UpdateTextStyle(func(*ui.TextStyle))` | Mutates individual fields in place without clearing inherited fields. |
| `.FontSize(dp)` / `.Weight(w)` | Shorthands over `UpdateTextStyle`. |
| `.Fg(col)` | Text color (supports reactive `ui.StateColor` and `ui.Mix`). |
| `.NoWrap()` | Disables word wrapping (breaks only at explicit `\n`). |
| `.MaxLines(n)` | Caps displayed lines to `n` (`0` = unlimited). |
| `.Ellipsis()` | Shorthand for `.Truncate(ui.TruncateEnd)` and `.MaxLines(1)` (if `MaxLines` was `0`). |
| `.Truncate(mode)` | `TruncateNone`, `TruncateEnd`, `TruncateMiddle` (great for file paths), or `TruncateStart`. |
| `.TextAlign(a)` | `TextAlignStart` (default, BiDi-aware), `TextAlignCenter`, `TextAlignEnd`, `TextAlignLeft`, `TextAlignRight`. |
| `.TextOpts(ui.TextOpts{...})` | Full layout options: `MaxLines`, `Ellipsis` (custom string, default `"…"`), `Truncate`, `NoWrap`, `NoBreakWords`, `Align`, `Justify`, `Balance`, `Pretty`, `Indent`, and low-level `Spans []text.Span`. |

```go [typography.go]
ui.Col(c).W(ui.Px(360)).Gap(8).Body(func() {
	ui.Text(c, "Quarterly Architecture Review").
		FontSize(22).Weight(700).
		TextOpts(ui.TextOpts{Balance: true}) // Even line lengths like CSS text-wrap: balance

	ui.Text(c, "/Users/dev/projects/etch/internal/gfx/gpu/rdg.go").
		TextStyle(ui.TextStyle{Family: "monospace", Size: 12}).
		MaxLines(1).Truncate(ui.TruncateMiddle) // Keeps leading dirs + filename!
})
```

## Rich Text (`ui.RichText` and `ui.TextSpan`)

`ui.RichText(c, spans...)` concatenates one or more `ui.TextSpan` segments into a single shaped paragraph so line wrapping, kerning, BiDi reordering, and baseline alignment flow seamlessly across style boundaries:

```go [text_span.go]
type TextSpan struct {
	Text                             string
	Color, Bg                        Color
	Font                             string  // Font family override
	FontSize, LetterSpacing          float32
	Weight                           int
	Italic, Underline, Strikethrough bool
	OnClick                          func(*InputEvent) // Per-span hit-tested click handler!
}
```

### Clickable Inline Links

When any span provides `OnClick`, `ui.RichText` marks the node pressable and hit-tests the click coordinates against that span's exact shaped selection rectangles (`tx.layout.AppendSelection`), even when a link wraps across two lines:

```go [rich_text.go]
ui.RichText(c,
	ui.TextSpan{Text: "Read the "},
	ui.TextSpan{
		Text:      "Etch 1.0 Architecture Guide",
		Color:     ui.Hex(0x60A5FA),
		Underline: true,
		OnClick: func(*ui.InputEvent) {
			openDocs("architecture")
		},
	},
	ui.TextSpan{Text: " or press "},
	ui.TextSpan{
		Text:   "Cmd+K",
		Font:   "monospace",
		Weight: 600,
		Bg:     ui.RGBA(1, 1, 1, 0.08),
	},
	ui.TextSpan{Text: " to search."},
).FontSize(14)
```

### Low-Level `text.Span` Capabilities

For advanced typography via `TextOpts{Spans: ...}` or direct `gfx/text` calls, `text.Span` additionally supports:
- **`FontStyle`** (`StyleInherit`, `StyleNormal`, `StyleItalic`) to explicitly reset an italic parent span back to upright.
- **`SpacingSet: true`** to reset inherited `LetterSpacing` back to `0`.
- **`BaselineShift`** (DIPs above/below baseline for superscripts and subscripts, automatically expanding line metrics).
- **Inline Objects (`ObjectWidth`, `ObjectHeight`, `ObjectDescent`)** on `U+FFFC` (Object Replacement Character) to reserve exact inline boxes for icons, pills, or math widgets that wrap with surrounding prose.
- **Inline Box Padding (`PaddingX`, `PaddingStart`)** to reserve space inside a span for pill backgrounds or leading link icons (RTL-aware).

## Selectable Text (`Handle.Selectable`)

Call `.Selectable(opts ...ui.SelectableOpts)` on a `ui.Text`, `ui.TextState`, `ui.TextSource`, `ui.RichText`, or an enclosing container box (it locates the first descendant text node automatically) to add full read-only text selection and copy support:

```go [selectable_opts.go]
type SelectableOpts struct {
	SelectionColor Color         // Default: RGBA(0.24, 0.52, 0.96, 0.35)
	OnCopy         func(selected string)
	WriteClipboard func(string)  // Optional override (defaults to sys/clipboard.WriteText)
}
```

### Built-In Interactions

Calling `.Selectable()` automatically sets `CursorText`, `.Focusable()`, `.Opaque()`, and wires:

- **Click & drag:** Sets anchor via `layout.PositionAt(x, y)` and drags selection with pointer capture (`SetCapture`/`ReleaseCapture`).
- **Double-click:** Selects the entire word (or whitespace run) under the cursor.
- **Triple-click:** Selects the entire text node.
- **Select all** — :kbd[⌘] / :kbd[Ctrl] + :kbd[A]: Selects all text in the node.
- **Copy** — :kbd[⌘] / :kbd[Ctrl] + :kbd[C]: Copies selected text to the OS clipboard (via `sys/clipboard.WriteText` or `WriteClipboard`) and invokes `OnCopy`.

```go [selectable.go]
ui.Text(c, "Error 0x4F2A: connection reset by peer").
	TextStyle(ui.TextStyle{Family: "monospace", Size: 13}).
	Selectable(ui.SelectableOpts{
		OnCopy: func(s string) { showToast("Copied: " + s) },
	})
```

::callout
+++
type = "note"
title = "Read-only selection vs. editable inputs"
+++
`Handle.Selectable` is for **read-only** selectable prose and logs. For editable text fields with carets, undo/redo, and IME composition, use `kit/edit.TextInput` or `kit/edit.TextArea` (see [Kit Controls and Edit](../motion-and-kit/kit-controls-and-edit.md)).
::

## Inside `gfx/text`: Platform Shaping, Wrapping, Documents, and Outlines

Every `ui.View` owns a `*text.System`{.ts-type} (accessible via `c.TextSystem()`), and child flyouts share their parent view's `*text.System` and GPU glyph/color atlas pages automatically.

### Platform Text Engines (Zero-CGO)

| OS | Native Engine | Capabilities |
| :--- | :--- | :--- |
| **macOS** | **CoreText** (`coretext_*_darwin.go`) | Native SF Pro / system UI font, OpenType features, optical sizing, Apple Color Emoji, ink-skipping underlines, vector glyph outlines (`CTFontCreatePathForGlyph`). |
| **Windows** | **DirectWrite** (`dwrite_*_windows.go`) | ClearType / grayscale rasterization, DirectWrite font fallback & private app font collection, COLR/CPAL color emoji, `IDWriteGeometrySink` outlines. |
| **Linux** | **Pango + HarfBuzz + Cairo/FreeType** (`pango_*_linux.go`) | Fontconfig fallback, desktop antialias/hinting/subpixel preferences (`SetFontRendering`), color emoji, FreeType/Cairo glyph outlines. |

### Word Wrap, Typographic Polishing, and Ellipsis

`text.Params` controls line breaking and truncation cleanly across all three backends:

- **Wrapping:** Wraps to `Width` DIPs (`0` or `NoWrap: true` breaks only on `\n`). Set `NoBreakWords: true` to forbid mid-word breaks on overflowing words.
- **Typographic balancing:**
  - `Balance: true` (CSS `text-wrap: balance`) minimizes line-length variance across lines of a heading without adding extra lines.
  - `Pretty: true` (CSS `text-wrap: pretty`) prevents orphan single-word last lines by pulling a word down from the penultimate line.
  - `Justify: true` stretches wrapped lines across `Width` by widening inter-word spaces and CJK/kana inter-character room.
- **Grapheme-safe ellipsis:** `MaxLines` combined with `TruncateEnd` (default), `TruncateMiddle`, or `TruncateStart` measures cluster advances and slices cleanly at Unicode grapheme boundaries so ligatures, combining marks, and ZWJ emoji are never torn in half.

### Font Registration and Fallback

- **Fallback chain:** `Style.Family` accepts a comma-separated list (e.g., `"Inter, JetBrains Mono, system-ui"`). Missing glyphs automatically fall back through the list and then to OS script-aware fallback fonts (guided by `Style.Lang`, so `"ja"` vs. `"zh-Hant"` select the proper Han glyph variants and `"ko"` enables Korean word-level line breaking).
- **Bundling custom fonts (TTF/OTF):**
  - `text.RegisterAppFont(fontBytes, "Inter")` — Registers an embedded font globally for all `text.System` instances (process-wide).
  - `sys.RegisterFont(fontBytes, "Inter")` — Registers a font privately on a single `*text.System`.
  - `sys.FontFamilies() []text.FontFamily` — Enumerates installed + registered font families.

```go [fonts.go]
//go:embed fonts/Inter-Variable.ttf
var interTTF []byte

func init() {
	if err := text.RegisterAppFont(interTTF, "Inter"); err != nil {
		panic(err)
	}
}
```

### Caret, Selection, and Grapheme Geometry (`*text.Layout`)

Custom editors and canvas text widgets can query any `*text.Layout`{.ts-type} directly:

- `l.PositionAt(x, y) text.CaretPosition` / `l.IndexAt(x, y) int` — Hit-tests a DIP coordinate to its nearest grapheme cluster and line affinity.
- `l.CaretAt(pos) (x, y, h float32)` / `l.Caret(index)` — Returns caret rectangle in DIPs (properly respecting BiDi visual order and wrapped line boundaries).
- `l.MoveCaret(pos, direction)` & `l.NextGrapheme(i)` — Visually/grapheme-aware caret stepping.
- `l.AppendSelection(dst, start, end, on)` / `l.SelectionVisual(start, end, on)` — Zero-alloc selection highlight rectangles across BiDi runs and multiline wraps.
- `sys.IntrinsicWidths(p) (minW, maxW float32)` & `sys.Metrics(style) (ascent, descent, lineHeight float32)` — Fast intrinsic sizing and baseline metrics.

### Incremental Document Layout (`text.Source` + `text.DocLayout`)

For multi-megabyte documents, code editors, and long markdown panes where shaping the entire buffer on every keystroke or resize would be prohibitive, `gfx/text` provides a two-part incremental document engine:

1. **`*text.Source`** (`source.go`): A B-tree rope of paragraphs tracking per-subtree summaries of `paras`, `bytes`, `utf16`, and `runes`, plus dirty edit ranges and monotonic `Version()`.
2. **`*text.DocLayout`** (`doc_layout.go` / `doc_layout_edit.go`): Pairs a `*text.Source` with a **Fenwick tree (Binary Indexed Tree)** over per-paragraph heights and an optional lazy `text.ParagraphStyler`:
   - Unshaped off-screen paragraphs use O(1) deterministic height estimates (`ParagraphCount()`, `TotalHeight()`, `ParagraphY(i)`, `ParagraphAtY(y)`).
   - Calling `d.EnsureWindow(y0, y1)` or `d.ForEachVisibleLine(y0, y1, fn)` shapes **only the paragraphs intersecting `[y0, y1]`**, updating the Fenwick tree in O(log P) time.
   - Edits to `src` or `d.InvalidateParagraphs(start, end)` re-shape only the touched paragraphs while keeping all unaffected paragraphs cached.

Pass a `*text.Source` straight to `ui.TextSource(c, src, style)` to use this incremental document pipeline directly inside `ui` layouts!

### Decorations and Vector Glyph Outlines

- **Decorations (`decoration.go`):** Supports `Underline` (with native ink-skipping around descenders on CoreText), `SolidUnderline`, and `Strikethrough` with `DecoSolid`, `DecoDotted`, `DecoDashed`, `DecoWavy` (ideal for spellcheck/diagnostics), and `DecoDouble` patterns, plus pixel-snapped thickness and offset (`text.LineStyle`).
- **Vector Outlines (`text.GlyphPath`):** `text.GlyphPath(font, glyphID) []text.PathSeg` extracts exact vector curves (`PathMove`, `PathLine`, `PathQuad`, `PathCubic`, `PathClose`) in DIPs (y-up from glyph origin) from CoreText, DirectWrite, or FreeType/Pango—used automatically by Etch for ultra-large display typography, crisp rotated/scaled text, and custom GPU path effects without giant bitmap atlas pages.

## Common Pitfalls

1. **Expecting `ui.Text` to truncate without setting width or `Shrink`:** `.Ellipsis()` automatically enables horizontal shrink (`Shrink(1)`) inside a `Row`, but if the parent `Row` itself is `W(ui.Auto)` (unconstrained), there is no outer bound to truncate against. Give the enclosing `Row` or container a constrained width (`W(ui.Fill)` or `MaxW`).
2. **Updating a 60 Hz counter with `ui.Text(c, fmt.Sprintf(...))` inside a large scope:** Rebuilds the entire enclosing scope on every tick. Use `ui.TextState(c, counterStr)` or isolate the text inside a tight [`ui.Scope`](./views-scopes-and-state.md).
3. **Registering embedded fonts after creating windows:** Call `text.RegisterAppFont(...)` during startup (e.g., `init()` or before `App.Run()`) so the initial frame shapes with your custom font immediately rather than falling back and flashing.
4. **Assuming byte offsets equal rune or UTF-16 offsets:** `ui.RichText` / `text.Span.End` / `text.Layout` carets use **rune offsets**; `sys/input.TextInputClient` (OS IME) uses **UTF-16 code units**. Never mix them when writing custom editors.
5. **Shaping a 50,000-line file inside a single `ui.Text(c, hugeString)`:** A single `ui.Text` lays out as one block. Use `ui.TextSource(c, src)` (backed by `text.DocLayout`) or [`ui.Viewport`](./layout.md) for huge multi-paragraph documents.

## See Also

- [Styling & Chrome](./styling-and-chrome.md) · [Input, Focus & DnD](./input-focus-and-dnd.md) · [Kit Controls & Edit](../motion-and-kit/kit-controls-and-edit.md)
- [Canvas, Images & SVG](../graphics-and-shaders/canvas-images-and-svg.md) · [i18n](../platform-and-system/i18n-and-localization.md) · [`etch` & `ui` API](../../reference/etch-and-ui-api.md) · [`gfx/text` API](../../reference/gfx-sys-native-api.md)
