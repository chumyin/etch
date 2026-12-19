package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/clipboard"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"github.com/ekesti/etch/ui"
)

// Clipboard abstracts sys/clipboard so headless tests never clobber the OS clipboard.
type Clipboard interface {
	ReadText() string
	WriteText(text string) error
	Clear()
}

type systemClipboard struct{}

func (systemClipboard) ReadText() string         { return clipboard.ReadText() }
func (systemClipboard) WriteText(s string) error { return clipboard.WriteText(s) }
func (systemClipboard) Clear()                   { clipboard.Clear() }

type ColumnID string

const (
	ColTodo       ColumnID = "Todo"
	ColInProgress ColumnID = "In Progress"
	ColDone       ColumnID = "Done"
)

var allColumns = []ColumnID{ColTodo, ColInProgress, ColDone}

type Card struct {
	ID     string
	Title  string
	Column ColumnID
}

type dragCardToken struct {
	cardID string
}

type cursorSwatch struct {
	label  string
	cursor input.Cursor
}

var cursorSwatches = []cursorSwatch{
	{"Default", input.CursorDefault},
	{"Pointer", input.CursorPointer},
	{"Text", input.CursorText},
	{"Move", input.CursorMove},
	{"Crosshair", input.CursorCrosshair},
	{"Grab", input.CursorGrab},
	{"ResizeEW", input.CursorResizeEW},
	{"NotAllowed", input.CursorNotAllowed},
	{"ZoomIn", input.CursorZoomIn},
	{"Wait", input.CursorWait},
}

type dndPalette struct {
	bg, card, slot, border, text, muted, accent, success, warning, danger ui.Color
}

func paletteFor(dark bool) dndPalette {
	if dark {
		return dndPalette{
			bg:      ui.Hex(0x0B1120),
			card:    ui.Hex(0x1E293B),
			slot:    ui.Hex(0x111827),
			border:  ui.Hex(0x334155),
			text:    ui.Hex(0xF8FAFC),
			muted:   ui.Hex(0x94A3B8),
			accent:  ui.Hex(0x6366F1),
			success: ui.Hex(0x22C55E),
			warning: ui.Hex(0xF59E0B),
			danger:  ui.Hex(0xEF4444),
		}
	}
	return dndPalette{
		bg:      ui.Hex(0xF1F5F9),
		card:    ui.Hex(0xFFFFFF),
		slot:    ui.Hex(0xE2E8F0),
		border:  ui.Hex(0xCBD5E1),
		text:    ui.Hex(0x0F172A),
		muted:   ui.Hex(0x64748B),
		accent:  ui.Hex(0x4F46E5),
		success: ui.Hex(0x16A34A),
		warning: ui.Hex(0xD97706),
		danger:  ui.Hex(0xDC2626),
	}
}

// Model holds all DnD, gesture, clipboard, selection, and cursor demo state.
type Model struct {
	Clip Clipboard

	Cards         *ui.State[[]Card]
	HoverColumn   *ui.State[ColumnID]
	DroppedFiles  *ui.State[[]string]
	FileHovering  *ui.State[bool]
	PanX          *ui.State[float32]
	PanY          *ui.State[float32]
	PanPhaseLabel *ui.State[string]
	PanVelLabel   *ui.State[string]
	ClipDraft     *ui.State[string]
	ClipPreview   *ui.State[string]
	ClipStatus    *ui.State[string]
	LastCopiedSel *ui.State[string]
	HoveredCursor *ui.State[string]
	Scroll        *ui.ScrollState
}

// NewModel initializes deterministic state. Passing nil uses the real sys/clipboard.
func NewModel(clip Clipboard) *Model {
	if clip == nil {
		clip = systemClipboard{}
	}
	return &Model{
		Clip: clip,
		Cards: ui.NewState([]Card{
			{ID: "c1", Title: "Wire DragSource cards", Column: ColTodo},
			{ID: "c2", Title: "Handle external FileDrop", Column: ColTodo},
			{ID: "c3", Title: "Tune OnPan velocity", Column: ColInProgress},
			{ID: "c4", Title: "Test Selectable copy", Column: ColDone},
		}),
		HoverColumn:   ui.NewState(ColumnID("")),
		DroppedFiles:  ui.NewState([]string(nil)),
		FileHovering:  ui.NewState(false),
		PanX:          ui.NewState(float32(0)),
		PanY:          ui.NewState(float32(0)),
		PanPhaseLabel: ui.NewState("idle"),
		PanVelLabel:   ui.NewState("vx=0 vy=0"),
		ClipDraft:     ui.NewState("Hello from Etch clipboard!"),
		ClipPreview:   ui.NewState("(empty)"),
		ClipStatus:    ui.NewState("Use Copy, Paste, or Clear."),
		LastCopiedSel: ui.NewState(""),
		HoveredCursor: ui.NewState("Hover any cursor swatch"),
		Scroll:        ui.NewScrollState(),
	}
}

func (m *Model) moveCard(cardID string, dest ColumnID) {
	cur := slices.Clone(m.Cards.Peek())
	idx := -1
	for i := range cur {
		if cur[i].ID == cardID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	card := cur[idx]
	card.Column = dest
	cur = slices.Delete(cur, idx, idx+1)
	cur = append(cur, card)
	m.Cards.Set(cur)
}

func (m *Model) copyDraft() {
	txt := m.ClipDraft.Peek()
	if err := m.Clip.WriteText(txt); err != nil {
		m.ClipStatus.Set("Write failed: " + err.Error())
		return
	}
	m.ClipPreview.Set(txt)
	m.ClipStatus.Set(fmt.Sprintf("Copied %d chars to clipboard.", len(txt)))
}

func (m *Model) pasteDraft() {
	txt := m.Clip.ReadText()
	m.ClipPreview.Set(displayClip(txt))
	m.ClipDraft.Set(txt)
	m.ClipStatus.Set(fmt.Sprintf("Pasted %d chars from clipboard.", len(txt)))
}

func (m *Model) clearClipboard() {
	m.Clip.Clear()
	m.ClipPreview.Set("(empty)")
	m.ClipStatus.Set("Clipboard cleared.")
}

func displayClip(s string) string {
	if s == "" {
		return "(empty)"
	}
	return s
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Root builds the DnD, Gestures & Clipboard showcase UI.
func Root(c *ui.Ctx, m *Model) {
	if m == nil {
		m = ui.Use(c, func() *Model { return NewModel(nil) })
	}
	pal := paletteFor(c.Env().Dark)
	cards := m.Cards.Get(c)
	hoverCol := m.HoverColumn.Get(c)
	droppedFiles := m.DroppedFiles.Get(c)
	fileHover := m.FileHovering.Get(c)
	activeDrag, dragging := c.ActiveDrag()

	ui.Col(c).Size(ui.Fill, ui.Fill).Bg(pal.bg).PadAll(14).Gap(10).Scroll(ui.ScrollOpts{State: m.Scroll}).Body(func() {
		// Header.
		ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Col(c).Gap(2).Body(func() {
				ui.Text(c, "Drag & Drop, Gestures & Clipboard").FontSize(20).Weight(700).Fg(pal.text)
				ui.Text(c, "Etch DnD board, external file drop, ui.OnPan, sys/clipboard, Selectable text & sys/input cursors").FontSize(12).Fg(pal.muted)
			})
			if dragging {
				ui.Row(c).Bg(pal.accent).Radius(999).PadXY(10, 4).Body(func() {
					ui.Text(c, fmt.Sprintf("Dragging (%.0f, %.0f)", activeDrag.WindowX, activeDrag.WindowY)).FontSize(11).Weight(600).Fg(ui.Hex(0xFFFFFF))
				})
			}
		})

		// 1. Kanban Board (internal DnD).
		ui.Row(c).W(ui.Fill).Gap(12).Body(func() {
			for _, colID := range allColumns {
				col := colID
				isHover := hoverCol == col
				borderCol := pal.border
				if isHover {
					borderCol = pal.accent
				}
				ui.Col(c).W(ui.Flex(1)).MinH(ui.Px(150)).Bg(pal.slot).Radius(10).Border(ui.Stroke(1.5, borderCol)).PadAll(8).Gap(6).
					TestID("col-" + string(col)).
					DropTarget(ui.DropTarget{
						AcceptFormats: []transfer.Format{transfer.Text},
						OnDragEnter: func(*ui.DragEvent) {
							m.HoverColumn.Set(col)
						},
						OnDragOver: func(*ui.DragEvent) transfer.Operation {
							if m.HoverColumn.Peek() != col {
								m.HoverColumn.Set(col)
							}
							return transfer.Move
						},
						OnDragLeave: func() {
							if m.HoverColumn.Peek() == col {
								m.HoverColumn.Set("")
							}
						},
						OnDrop: func(ev *ui.DragEvent) bool {
							m.HoverColumn.Set("")
							if tok, ok := ev.Local.(dragCardToken); ok {
								m.moveCard(tok.cardID, col)
								return true
							}
							if b, err := ev.Data.Read(transfer.Text); err == nil && len(b) > 0 {
								txt := strings.TrimSpace(string(b))
								if txt != "" {
									cur := slices.Clone(m.Cards.Peek())
									cur = append(cur, Card{
										ID:     fmt.Sprintf("ext-%d", len(cur)+1),
										Title:  txt,
										Column: col,
									})
									m.Cards.Set(cur)
									return true
								}
							}
							return false
						},
					}).Body(func() {
					colCount := 0
					for _, card := range cards {
						if card.Column == col {
							colCount++
						}
					}
					ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						ui.Text(c, string(col)).FontSize(13).Weight(700).Fg(pal.text)
						ui.Text(c, fmt.Sprintf("%d", colCount)).FontSize(11).Weight(600).Fg(pal.muted)
					})
					for _, card := range cards {
						if card.Column != col {
							continue
						}
						item := card
						ui.Key(c, item.ID, func() {
							ui.Row(c).W(ui.Fill).Bg(pal.card).Radius(8).Border(ui.Stroke(1, pal.border)).PadXY(10, 8).Gap(8).
								Cross(ui.AlignCenter).Cursor(input.CursorGrab).TestID("card-" + item.ID).
								DragSource(ui.DragSource{
									Threshold: 4,
									OnDragStart: func(*ui.InputEvent) (ui.DragPayload, bool) {
										return ui.DragPayload{
											Data:       transfer.TextData(item.Title),
											Local:      dragCardToken{cardID: item.ID},
											Operations: transfer.Move | transfer.Copy,
										}, true
									},
									Preview: func(pc *ui.Ctx) {
										ui.Row(pc).Bg(pal.accent).Radius(8).PadXY(12, 7).
											Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 10, OffsetY: 4}).Body(func() {
											ui.Text(pc, item.Title).FontSize(12).Weight(600).Fg(ui.Hex(0xFFFFFF))
										})
									},
								}).Body(func() {
								ui.Text(c, "⋮⋮").FontSize(12).Fg(pal.muted)
								ui.Text(c, item.Title).FontSize(12).Fg(pal.text).W(ui.Flex(1))
							})
						})
					}
				})
			}
		})

		// 2. External File Drop Zone.
		dropBorder := pal.border
		dropBg := pal.slot
		if fileHover {
			dropBorder = pal.success
			dropBg = pal.card
		}
		ui.Row(c).W(ui.Fill).MinH(ui.Px(54)).Bg(dropBg).Radius(10).Border(ui.Stroke(1.5, dropBorder)).PadAll(10).Gap(10).
			Cross(ui.AlignCenter).TestID("file-drop-zone").
			DropTarget(ui.DropTarget{
				AcceptFormats: []transfer.Format{transfer.FileList},
				OnDragEnter:   func(*ui.DragEvent) { m.FileHovering.Set(true) },
				OnDragOver: func(*ui.DragEvent) transfer.Operation {
					return transfer.Copy
				},
				OnDragLeave: func() { m.FileHovering.Set(false) },
				OnDrop: func(ev *ui.DragEvent) bool {
					m.FileHovering.Set(false)
					if len(ev.Files) == 0 {
						return false
					}
					m.DroppedFiles.Set(slices.Clone(ev.Files))
					return true
				},
			}).Body(func() {
			ui.Col(c).W(ui.Flex(1)).Gap(3).Body(func() {
				ui.Text(c, "External File Drop Zone").FontSize(13).Weight(700).Fg(pal.text)
				if len(droppedFiles) == 0 {
					ui.Text(c, "Drop files from Finder / Explorer / file manager here.").FontSize(12).Fg(pal.muted)
				} else {
					ui.Text(c, "Dropped: "+strings.Join(droppedFiles, ", ")).FontSize(12).Fg(pal.success).TestID("dropped-files-text")
				}
			})
			if len(droppedFiles) > 0 {
				control.Button(c, func() { m.DroppedFiles.Set(nil) }, control.ButtonOpts{Label: "Clear files"}).
					Bg(pal.card).Border(ui.Stroke(1, pal.border)).Radius(6).PadXY(10, 5).Body(func() {
					ui.Text(c, "Clear").FontSize(11).Fg(pal.text)
				})
			}
		})

		// 3. Middle Row: ui.OnPan Gesture Box | sys/clipboard Panel.
		ui.Row(c).W(ui.Fill).Gap(12).Body(func() {
			// OnPan Gesture Box.
			px := m.PanX.Get(c)
			py := m.PanY.Get(c)
			ui.Col(c).W(ui.Flex(1)).Bg(pal.card).Radius(10).Border(ui.Stroke(1, pal.border)).PadAll(12).Gap(8).Body(func() {
				ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
					ui.Text(c, "ui.OnPan Gesture Box").FontSize(13).Weight(700).Fg(pal.text)
					control.Button(c, func() {
						m.PanX.Set(0)
						m.PanY.Set(0)
						m.PanPhaseLabel.Set("reset")
						m.PanVelLabel.Set("vx=0 vy=0")
					}, control.ButtonOpts{Label: "Center puck", TestID: "btn-pan-reset"}).
						Bg(pal.slot).Border(ui.Stroke(1, pal.border)).Radius(5).PadXY(8, 3).Body(func() {
						ui.Text(c, "Reset").FontSize(11).Fg(pal.text)
					})
				})
				ui.ZStack(c).W(ui.Fill).H(ui.Px(110)).Bg(pal.slot).Radius(8).Border(ui.Stroke(1, pal.border)).Center().Clip(ui.ClipRounded).Body(func() {
					ui.Box(c).Size(ui.Px(54), ui.Px(54)).Bg(pal.accent).Radius(999).TestID("pan-puck").
						BindTranslate(ui.ConstFloat(px), ui.ConstFloat(py)).
						Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.3), Blur: 10, OffsetY: 3}).
						Center().
						OnPan(ui.PanOpts{
							Cursor:     input.CursorGrab,
							DragCursor: input.CursorGrabbing,
							OnPan: func(pe *ui.PanEvent) {
								switch pe.Phase {
								case ui.PanStart:
									m.PanPhaseLabel.Set("start")
								case ui.PanMove:
									m.PanPhaseLabel.Set("move")
									m.PanX.Set(clampF32(m.PanX.Peek()+pe.StepX, -150, 150))
									m.PanY.Set(clampF32(m.PanY.Peek()+pe.StepY, -40, 40))
								case ui.PanEnd:
									m.PanPhaseLabel.Set("end")
								case ui.PanCancel:
									m.PanPhaseLabel.Set("cancel")
								}
								m.PanVelLabel.Set(fmt.Sprintf("vx=%.0f vy=%.0f", pe.VelX, pe.VelY))
							},
						}).Body(func() {
						ui.Text(c, "DRAG").FontSize(10).Weight(700).Fg(ui.Hex(0xFFFFFF))
					})
				})
				ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
					ui.Text(c, fmt.Sprintf("Offset: (%.0f, %.0f)  •  Phase: %s", px, py, m.PanPhaseLabel.Get(c))).FontSize(11).Fg(pal.muted).TestID("pan-readout")
					ui.Text(c, m.PanVelLabel.Get(c)).FontSize(11).Fg(pal.muted)
				})
			})

			// sys/clipboard Panel.
			ui.Col(c).W(ui.Flex(1)).Bg(pal.card).Radius(10).Border(ui.Stroke(1, pal.border)).PadAll(12).Gap(8).Body(func() {
				ui.Text(c, "sys/clipboard Read / Write / Clear").FontSize(13).Weight(700).Fg(pal.text)
				edit.TextInput(c, m.ClipDraft, edit.TextInputOpts{
					Label:            "Clipboard text",
					Placeholder:      "Type text to copy...",
					TestID:           "clip-input",
					TextColor:        pal.text,
					PlaceholderColor: pal.muted,
					CaretColor:       pal.accent,
					ReadClipboard:    m.Clip.ReadText,
					WriteClipboard:   func(s string) { _ = m.Clip.WriteText(s) },
				}).W(ui.Fill).H(ui.Px(34)).Bg(pal.slot).Radius(6).Border(ui.Stroke(1, pal.border)).PadXY(10, 0)

				ui.Row(c).Gap(8).Body(func() {
					control.Button(c, m.copyDraft, control.ButtonOpts{Label: "Copy", TestID: "btn-clip-copy"}).
						Bg(pal.accent).Radius(6).PadXY(12, 6).Body(func() {
						ui.Text(c, "Copy").FontSize(12).Weight(600).Fg(ui.Hex(0xFFFFFF))
					})
					control.Button(c, m.pasteDraft, control.ButtonOpts{Label: "Paste", TestID: "btn-clip-paste"}).
						Bg(pal.slot).Border(ui.Stroke(1, pal.border)).Radius(6).PadXY(12, 6).Body(func() {
						ui.Text(c, "Paste").FontSize(12).Fg(pal.text)
					})
					control.Button(c, m.clearClipboard, control.ButtonOpts{Label: "Clear", TestID: "btn-clip-clear"}).
						Bg(pal.danger).Radius(6).PadXY(12, 6).Body(func() {
						ui.Text(c, "Clear").FontSize(12).Weight(600).Fg(ui.Hex(0xFFFFFF))
					})
				})

				ui.Col(c).W(ui.Fill).Bg(pal.slot).Radius(6).Border(ui.Stroke(1, pal.border)).PadAll(8).Gap(2).Body(func() {
					ui.Text(c, "Clipboard contents:").FontSize(10).Weight(700).Fg(pal.muted)
					ui.Text(c, m.ClipPreview.Get(c)).FontSize(12).Fg(pal.text).TestID("clip-preview")
				})
				ui.Text(c, m.ClipStatus.Get(c)).FontSize(11).Fg(pal.muted)
			})
		})

		// 4. Selectable Text Block (ui.Handle.Selectable).
		ui.Col(c).W(ui.Fill).Bg(pal.card).Radius(10).Border(ui.Stroke(1, pal.border)).PadAll(12).Gap(6).Body(func() {
			ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				ui.Text(c, "Selectable Text Block (Drag, Double-Click Word, Triple-Click Line, Mod+A / Mod+C)").FontSize(13).Weight(700).Fg(pal.text)
				if copied := m.LastCopiedSel.Get(c); copied != "" {
					ui.Text(c, fmt.Sprintf("Copied: %q", copied)).FontSize(11).Fg(pal.success).TestID("sel-copied-status")
				}
			})
			ui.Box(c).W(ui.Fill).Bg(pal.slot).Radius(6).PadAll(10).Border(ui.Stroke(1, pal.border)).TestID("selectable-block").
				Selectable(ui.SelectableOpts{
					SelectionColor: ui.RGBA(0.39, 0.40, 0.95, 0.42),
					WriteClipboard: func(s string) { _ = m.Clip.WriteText(s) },
					OnCopy: func(s string) {
						m.LastCopiedSel.Set(s)
						m.ClipPreview.Set(s)
						m.ClipStatus.Set(fmt.Sprintf("Copied selection (%d chars).", len(s)))
					},
				}).Body(func() {
				ui.Text(c, "Etch renders native desktop interfaces directly on the GPU with zero cgo. Click and drag across this sentence, or focus and press Mod+A then Mod+C to copy it cleanly through the clipboard adapter.").FontSize(13).Fg(pal.text)
			})
		})

		// 5. Cursor Gallery (sys/input).
		ui.Col(c).W(ui.Fill).Bg(pal.card).Radius(10).Border(ui.Stroke(1, pal.border)).PadAll(12).Gap(8).Body(func() {
			ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				ui.Text(c, "Cursor Styles (sys/input)").FontSize(13).Weight(700).Fg(pal.text)
				ui.Text(c, m.HoveredCursor.Get(c)).FontSize(12).Fg(pal.accent).TestID("cursor-readout")
			})
			ui.Row(c).W(ui.Fill).Gap(6).Body(func() {
				for _, sw := range cursorSwatches {
					s := sw
					ui.Row(c).W(ui.Flex(1)).H(ui.Px(34)).Bg(pal.slot).Radius(6).Border(ui.Stroke(1, pal.border)).Center().
						Cursor(s.cursor).TestID("cursor-" + s.label).
						OnHover(func(entered bool) {
							if entered {
								m.HoveredCursor.Set("Cursor" + s.label)
							}
						}).Body(func() {
						ui.Text(c, s.label).FontSize(11).Fg(pal.text)
					})
				}
			})
		})
	})
}
