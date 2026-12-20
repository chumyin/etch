package devtools

import (
	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

// Cosmofi Starfield visual system tokens: warm cosmic obsidian plates,
// muted parchment inks, and calm botanical/mineral semantic accents.
var (
	// Layered surfaces from deepest ground to floating chrome.
	ColWell     = ui.Hex(0x171716) // --ground
	ColRuleBg   = ui.Hex(0x1b1b19) // --sheet
	ColPlate    = ui.Hex(0x1b1b19) // --sheet
	ColChrome   = ui.Hex(0x21201f) // --inset
	ColTrackBg  = ui.Hex(0x252423) // --raised
	ColSubtle   = ui.Hex(0x282826) // --subtle
	ColHover    = ui.Hex(0x282826) // --subtle
	ColActive   = ui.Hex(0x2e2d29) // --moonveil-surface
	ColPillBg   = ui.RGBA(27.0/255.0, 27.0/255.0, 25.0/255.0, 0.96)
	ColBackdrop = ui.RGBA(23.0/255.0, 23.0/255.0, 22.0/255.0, 0.78)

	// Crisp hairlines, guides, and track borders.
	ColHairline = ui.Hex(0x2c2c2a) // --hairline
	ColBorder   = ui.Hex(0x3e3d3a) // --guide
	ColBorderHi = ui.Hex(0x565552) // --track
	ColTrack    = ui.Hex(0x565552) // --track

	// Ink hierarchy (warm parchment tones).
	ColTextStrong = ui.Hex(0xd9d7cd) // --ink-strong
	ColText       = ui.Hex(0xc1bfb3) // --ink
	ColTextMuted  = ui.Hex(0x92918b) // --ink-soft
	ColTextDim    = ui.Hex(0x77766d) // --ink-faint

	// Cosmofi Starfield semantic accent families.
	ColHalo        = ui.Hex(0xa19ec2) // --halo
	ColHaloStrong  = ui.Hex(0x8a83b0) // --halo-strong
	ColHaloMuted   = ui.Hex(0x58566f) // --halo-muted
	ColHaloSurface = ui.Hex(0x2d2c3b) // --halo-surface

	ColLife        = ui.Hex(0x7dad96) // --life
	ColLifeStrong  = ui.Hex(0x539579) // --life-strong
	ColLifeMuted   = ui.Hex(0x4b6a5a) // --life-muted
	ColLifeSurface = ui.Hex(0x21322a) // --life-surface

	ColRegolith        = ui.Hex(0xbd9976) // --regolith
	ColRegolithMuted   = ui.Hex(0x735940) // --regolith-muted
	ColRegolithSurface = ui.Hex(0x382b1f) // --regolith-surface

	ColAfterglow        = ui.Hex(0xdc8789) // --afterglow
	ColAfterglowMuted   = ui.Hex(0x955b5d) // --afterglow-muted
	ColAfterglowSurface = ui.Hex(0x3b2828) // --afterglow-surface

	ColRemnant        = ui.Hex(0xc88da5) // --remnant
	ColRemnantMuted   = ui.Hex(0x855b70) // --remnant-muted
	ColRemnantSurface = ui.Hex(0x39282f) // --remnant-surface

	ColUnripe        = ui.Hex(0xa0a77b) // --unripe
	ColUnripeMuted   = ui.Hex(0x5b6148) // --unripe-muted
	ColUnripeSurface = ui.Hex(0x2d301f) // --unripe-surface

	ColMoonveilSurface = ui.Hex(0x2e2d29) // --moonveil-surface

	// Semantic & X-Ray spectrum aliases mapped cleanly onto Cosmofi Starfield.
	ColIce     = ColHalo       // Selection, picker reticle, L2 Build
	ColEmerald = ColLife       // Live/healthy, padding box, L0 GPU
	ColAmber   = ColRegolith   // Building, warning, clip mask, L1 Compile
	ColCoral   = ColAfterglow  // Error, jank, overflow/zero-size audit
	ColViolet  = ColRemnant    // Flex/Gap, L2 Layout
	ColBlue    = ColHaloStrong // L2 Commit, batch boundary
	ColOrange  = ColUnripe     // Layer promotion / scroll / portal

	// Syntax-token colors for Markup & Styles panes.
	ColTag     = ColTextStrong
	ColAttr    = ColHalo
	ColStr     = ColRegolith
	ColNum     = ColLife
	ColKeyword = ColRemnant

	// Translucent canvas inspection & selection fills.
	ColIceFill     = ColHaloSurface
	ColIceSoft     = ColHaloSurface.WithAlpha(0.70)
	ColEmeraldFill = ColLifeSurface
	ColVioletFill  = ColRemnantSurface
	ColAmberFill   = ColRegolithSurface
	ColCoralFill   = ColAfterglowSurface
)

const fontMono = "monospace"
const fontUI = "system-ui"

// Typography styles using tabular figures for crisp, jitter-free numeric alignment.
func StyleSection() ui.TextStyle {
	return ui.TextStyle{Family: fontUI, Size: 10, Weight: 600, Features: "tnum"}
}

func StyleTitle() ui.TextStyle {
	return ui.TextStyle{Family: fontUI, Size: 12.5, Weight: 600, Features: "tnum"}
}

func StyleMetricValue() ui.TextStyle {
	return ui.TextStyle{Family: fontMono, Size: 14, Weight: 700, Features: "tnum"}
}

func StyleLabel() ui.TextStyle {
	return ui.TextStyle{Family: fontUI, Size: 11.5, Weight: 500, Features: "tnum"}
}

func StyleBody() ui.TextStyle {
	return ui.TextStyle{Family: fontUI, Size: 12, Weight: 400, Features: "tnum"}
}

func StyleMuted() ui.TextStyle {
	return ui.TextStyle{Family: fontUI, Size: 11, Weight: 400, Features: "tnum"}
}

func StyleMono() ui.TextStyle {
	return ui.TextStyle{Family: fontMono, Size: 11.5, Weight: 500, Features: "tnum"}
}

func StyleMonoSmall() ui.TextStyle {
	return ui.TextStyle{Family: fontMono, Size: 10.5, Weight: 500, Features: "tnum"}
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
func SectionHeader(c *ui.Ctx, title string, right func()) ui.Handle {
	return ui.Row(c).W(ui.Fill).H(ui.Px(28)).Align(ui.AlignSpaceBetween, ui.AlignCenter).
		PadXY(10, 0).
		Bg(ColChrome).
		Body(func() {
			ui.Text(c, title, StyleSection()).Fg(ColTextMuted).NoWrap()
			if right != nil {
				right()
			}
		})
}

// Chip renders a compact pill tag used for node kinds, IDs, layer badges, and metrics.
func Chip(c *ui.Ctx, label string, fg, bg ui.Color) ui.Handle {
	return ui.Box(c).
		H(ui.Px(16)).
		Radius(3).
		PadXY(5, 0).
		Bg(bg).
		Border(ui.Stroke(1, ColHairline)).
		Center().
		Body(func() {
			ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap()
		})
}

// StyleUnderlineTabHandle applies standard Chrome-DevTools underline tab chrome
// (padding, icon/label hierarchy, badge pill, hover leasing, and animated 2px
// bottom accent bar) onto an existing row handle without overwriting ARIA metadata
// owned by kit/nav.Tabs.
func StyleUnderlineTabHandle(
	c *ui.Ctx,
	h ui.Handle,
	label string,
	ico icon.Def,
	hasIcon bool,
	active bool,
	accent ui.Color,
	countBadge string,
	compact bool,
) ui.Handle {
	if accent.Premul()[3] <= 0 {
		accent = ColIce
	}
	fg := ColTextMuted
	if active {
		fg = ColTextStrong
	}

	padX := float32(10)
	icoSize := float32(13)
	lblStyle := StyleLabel()
	if compact {
		padX = 6
		icoSize = 11.5
		lblStyle = StyleMonoSmall()
	}

	h = h.
		H(ui.Fill).
		PadXY(padX, 0).
		Gap(5).
		Center()
	if !active {
		h = h.Interactive(ui.Interactive{Hover: ui.Style{}.Bg(ColHover), Spring: ui.SpringSnappy()})
	}
	indTarget := float32(0)
	if active {
		indTarget = 1
	}

	return h.Body(func() {
		indProg := ui.Spring(c, indTarget, ui.SpringSnappy())
		if hasIcon {
			icoCol := ColTextMuted
			if active {
				icoCol = accent
			}
			icon.Icon(c, ico, icon.IconOpts{
				Size:  icoSize,
				Color: icoCol,
			})
		}
		ui.Text(c, label, lblStyle).Fg(fg).NoWrap()
		if countBadge != "" {
			ui.Key(c, "badge", func() {
				ui.Box(c).
					H(ui.Px(14)).
					PadXY(4, 0).
					Radius(7).
					Bg(ColCoralFill).
					Center().
					Body(func() {
						ui.Text(c, countBadge, StyleMonoSmall()).Fg(ColCoral).NoWrap()
					})
			})
		}
		ui.Box(c).
			Float().
			InsetLeft(4).
			InsetRight(4).
			InsetBottom(0).
			H(ui.Px(2)).
			Radius(1).
			Bg(accent).
			TransformOrigin(0.5, 1.0).
			Bind().
			ScaleX(indProg).
			Opacity(indProg)
	})
}

// RenderUnderlineTab renders a standalone flat underline tab with optional count badge.
func RenderUnderlineTab(
	c *ui.Ctx,
	label string,
	active bool,
	accent ui.Color,
	countBadge string,
	compact bool,
	onClick func(),
) ui.Handle {
	return RenderUnderlineTabWithIcon(c, label, icon.Def{}, false, active, accent, countBadge, compact, onClick)
}

// RenderUnderlineTabWithIcon renders a standalone flat underline tab with optional icon and count badge.
func RenderUnderlineTabWithIcon(
	c *ui.Ctx,
	label string,
	ico icon.Def,
	hasIcon bool,
	active bool,
	accent ui.Color,
	countBadge string,
	compact bool,
	onClick func(),
) ui.Handle {
	states := input.AccessFocusable | input.AccessSelectable
	if active {
		states |= input.AccessSelected
	}

	h := ui.Row(c).
		Focusable().
		Cursor(input.CursorPointer).
		OnClick(func(*ui.InputEvent) {
			if onClick != nil {
				onClick()
			}
		}).
		OnKeyDown(func(ev *ui.InputEvent) {
			if onClick != nil && (ev.Key == input.KeyEnter || ev.Key == input.KeySpace) {
				onClick()
				ev.StopPropagation()
			}
		}).
		Access(ui.Access{
			Role:    input.RoleTab,
			Label:   label,
			States:  states,
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.AccessActionEvent) bool {
				if kind == input.AccessPress && onClick != nil {
					onClick()
					return true
				}
				return false
			},
		})
	return StyleUnderlineTabHandle(c, h, label, ico, hasIcon, active, accent, countBadge, compact)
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
		Border(ui.Stroke(1, ColBorder)).
		Body(func() {
			ui.Box(c).Float().Pos(left, top).Size(ui.Px(barW), ui.Px(barH)).Radius(barH * 0.5).Bg(accent)
			ui.Box(c).Float().Pos(left, top+barH+gap).Size(ui.Px(midW), ui.Px(barH)).Radius(barH * 0.5).Bg(ColText)
			ui.Box(c).Float().Pos(left, top+2*(barH+gap)).Size(ui.Px(barW), ui.Px(barH)).Radius(barH * 0.5).Bg(ColTextMuted)
		})
}
