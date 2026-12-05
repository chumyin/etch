package devtools

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/ui"
)

// Graphite & Optical Ice visual system tokens ("Optical Instrument / Engraved Plate").
var (
	// Layered surfaces from deepest recessed well to floating chrome.
	ColWell     = ui.Hex(0x0D0E11)
	ColPlate    = ui.Hex(0x141519)
	ColChrome   = ui.Hex(0x1A1C22)
	ColHover    = ui.Hex(0x22252E)
	ColActive   = ui.Hex(0x2A2E3A)
	ColTrackBg  = ui.Hex(0x1E2028)
	ColPillBg   = ui.RGBA(22.0/255.0, 22.0/255.0, 26.0/255.0, 0.95)
	ColBackdrop = ui.RGBA(10.0/255.0, 12.0/255.0, 18.0/255.0, 0.72)

	// Etched hairlines and specular borders.
	ColHairline = ui.RGBA(1, 1, 1, 0.08)
	ColBorder   = ui.RGBA(1, 1, 1, 0.14)
	ColBorderHi = ui.RGBA(1, 1, 1, 0.26)

	// Ink hierarchy.
	ColText      = ui.Hex(0xF4F4F5)
	ColTextMuted = ui.Hex(0xA1A1AA)
	ColTextDim   = ui.Hex(0x6B7280)

	// Semantic & X-Ray spectrum colors.
	ColIce     = ui.Hex(0x38BDF8) // Selection, picker reticle, L2 Build
	ColEmerald = ui.Hex(0x34D399) // Live/healthy, padding box, L0 GPU
	ColAmber   = ui.Hex(0xFBBF24) // Building, warning, clip mask, L1 Compile
	ColCoral   = ui.Hex(0xF87171) // Error, jank, overflow/zero-size audit
	ColViolet  = ui.Hex(0xA78BFA) // Flex/Gap, L2 Layout
	ColBlue    = ui.Hex(0x60A5FA) // L2 Commit, batch boundary
	ColOrange  = ui.Hex(0xFB923C) // Layer promotion / portal

	// Translucent canvas inspection & selection masks.
	ColIceFill     = ui.HexA(0x38BDF82E)
	ColIceSoft     = ui.HexA(0x38BDF81C)
	ColEmeraldFill = ui.HexA(0x34D3992E)
	ColVioletFill  = ui.HexA(0xA78BFA33)
	ColAmberFill   = ui.HexA(0xFBBF2426)
	ColCoralFill   = ui.HexA(0xF8717126)
)

const fontMono = "monospace"
const fontUI = "system-ui"

// Typography styles using tabular figures for crisp, jitter-free numeric alignment.
func StyleSection() text.Style {
	return text.Style{Family: fontUI, Size: 10, Weight: 600, Features: "tnum"}
}

func StyleLabel() text.Style {
	return text.Style{Family: fontUI, Size: 11.5, Weight: 500, Features: "tnum"}
}

func StyleBody() text.Style {
	return text.Style{Family: fontUI, Size: 12, Weight: 400, Features: "tnum"}
}

func StyleMuted() text.Style {
	return text.Style{Family: fontUI, Size: 11, Weight: 400, Features: "tnum"}
}

func StyleMono() text.Style {
	return text.Style{Family: fontMono, Size: 11.5, Weight: 500, Features: "tnum"}
}

func StyleMonoSmall() text.Style {
	return text.Style{Family: fontMono, Size: 10.5, Weight: 500, Features: "tnum"}
}

// HairlineH draws a crisp 1px horizontal etched divider.
func HairlineH(c *ui.Ctx) ui.Handle {
	return ui.Box(c).W(ui.Fill).H(ui.Px(1)).Bg(ColHairline)
}

// HairlineV draws a crisp 1px vertical etched divider.
func HairlineV(c *ui.Ctx) ui.Handle {
	return ui.Box(c).W(ui.Px(1)).H(ui.Fill).Bg(ColHairline)
}

// SectionHeader renders an uppercase tracked instrument section title with optional right slot.
func SectionHeader(c *ui.Ctx, title string, right func()) {
	ui.Row(c).W(ui.Fill).H(ui.Px(26)).Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Pad(ui.PadTRBL(0, 10, 0, 10)).
		Bg(ColChrome).
		Body(func() {
			ui.Text(c, title, StyleSection()).Fg(ColTextMuted).NoWrap(true)
			if right != nil {
				right()
			}
		})
}

// Chip renders a compact pill tag used for node kinds, IDs, layer badges, and metrics.
func Chip(c *ui.Ctx, label string, fg, bg ui.Color) ui.Handle {
	return ui.Box(c).
		H(ui.Px(18)).
		Radius(4).
		Pad(ui.PadTRBL(0, 6, 0, 6)).
		Bg(bg).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Align(ui.AlignCenter, ui.AlignCenter).
		Body(func() {
			ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap(true)
		})
}

// KindColor maps an L2 node kind name to a subtle semantic badge color.
func KindColor(kind string) ui.Color {
	switch kind {
	case "Row", "Col", "Wrap", "Grid":
		return ColViolet
	case "ZStack":
		return ColBlue
	case "Scope":
		return ColAmber
	case "Text":
		return ColEmerald
	case "Scroll":
		return ColOrange
	default:
		return ColIce
	}
}

// RenderEtchMark draws the pure-geometry 3-tier Etch instrument emblem
// (beveled frame + three engraved L2/L1/L0 plates reading as a crisp 'E').
func RenderEtchMark(c *ui.Ctx, size float32, accent ui.Color) ui.Handle {
	if size <= 0 {
		size = 16
	}
	r := max(size*0.24, 3)
	barW := size * 0.56
	barH := max(size*0.13, 1.5)
	midW := barW * 0.78
	left := (size - barW) * 0.5
	gap := max((size-3*barH-size*0.36)*0.5, 1.5)
	top := (size - (3*barH + 2*gap)) * 0.5

	return ui.Box(c).
		Size(ui.Px(size), ui.Px(size)).
		Radius(r).
		Bg(ColActive).
		Border(ui.Border{Width: 1, Color: ColBorder}).
		Body(func() {
			c.Key("mark-l2")
			ui.Box(c).Float().Pos(left, top).Size(ui.Px(barW), ui.Px(barH)).Radius(barH * 0.5).Bg(accent)
			c.Key("mark-l1")
			ui.Box(c).Float().Pos(left, top+barH+gap).Size(ui.Px(midW), ui.Px(barH)).Radius(barH * 0.5).Bg(ColText)
			c.Key("mark-l0")
			ui.Box(c).Float().Pos(left, top+2*(barH+gap)).Size(ui.Px(barW), ui.Px(barH)).Radius(barH * 0.5).Bg(ColTextMuted)
		})
}
