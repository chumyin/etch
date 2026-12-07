package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type memSlice struct {
	key   string
	label string
	bytes uint64
	color ui.Color
}

// renderAtlasPanel renders Process A GPU atlas & image cache residency telemetry
// in a high-density Graphite & Optical Ice layout safe down to 300px widths.
func renderAtlasPanel(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}

	st.mu.RLock()
	atlas := st.Atlas
	st.mu.RUnlock()
	var spotlight bool
	if st.JumpFocus != nil {
		jf := st.JumpFocus.Get(c)
		spotlight = jf.Tab == TabPerf && jf.SubView == "atlas" && jf.TargetKey == "atlas-panel"
	}

	var maskBytes, shapeBytes, colorBytes, otherBytes uint64
	var totalPages, totalActive, totalPinned int
	for _, k := range atlas.Kinds {
		if k.BackingBytes > 0 {
			switch normalizeAtlasTierKey(k.Kind) {
			case "mask":
				maskBytes += uint64(k.BackingBytes)
			case "shape":
				shapeBytes += uint64(k.BackingBytes)
			case "color":
				colorBytes += uint64(k.BackingBytes)
			default:
				otherBytes += uint64(k.BackingBytes)
			}
		}
		totalPages += k.Pages
		totalActive += k.ActivePages
		totalPinned += k.PinnedPages
	}

	kindSum := maskBytes + shapeBytes + colorBytes + otherBytes
	reportedTotal := atlas.TotalBytes
	if kindSum+atlas.ImageBytes > reportedTotal {
		reportedTotal = kindSum + atlas.ImageBytes
	}

	slices := []memSlice{
		{key: "mask", label: "Glyph Alpha", bytes: maskBytes, color: ColIce},
		{key: "shape", label: "Shape", bytes: shapeBytes, color: ColViolet},
		{key: "color", label: "Glyph Color", bytes: colorBytes, color: ColEmerald},
		{key: "images", label: "Image", bytes: atlas.ImageBytes, color: ColOrange},
	}
	if otherBytes > 0 {
		slices = append(slices, memSlice{key: "other", label: "Shadow/Other", bytes: otherBytes, color: ColBlue})
	}

	panel := ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColPlate).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "GPU Atlas Panel",
			TestID: "perf-atlas-panel",
		})
	if spotlight {
		panel = panel.Border(ui.Border{Sides: [4]float32{2, 0, 0, 0}, Color: ColIce})
	}
	panel.Body(func() {
		// Fixed equal-width 3-column KPI grid (zero live reflow across 300..960px).
		ui.Row(c).
			W(ui.Fill).
			H(ui.Hug).
			Bg(ColChrome).
			Pad(ui.PadXY(8, 6)).
			Gap(6).
			Body(func() {
				DevMetricCell(c, "GPU BACKING", fmtBytes(reportedTotal), ColTextStrong)
				DevMetricCell(c, "ATLAS PAGES", fmt.Sprintf("%d (%d/%d)", totalPages, totalActive, totalPinned), ColIce)
				DevMetricCell(c, "IMAGES", fmt.Sprintf("%d (%s)", atlas.ImageCount, fmtBytes(atlas.ImageBytes)), ColOrange)
			})
		HairlineH(c)

		// Memory breakdown legend (fixed 2-column rows) & proportional bar.
		ui.Col(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(8, 6)).Gap(5).Body(func() {
			ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(3).Body(func() {
				for i := 0; i < len(slices); i += 2 {
					rowIdx := i / 2
					ui.Key(c, rowIdx, func() {
						ui.Row(c).W(ui.Fill).H(ui.Px(16)).Gap(8).Body(func() {
							for j := 0; j < 2; j++ {
								idx := i + j
								ui.Key(c, j, func() {
									if idx >= len(slices) {
										ui.Spacer(c).W(ui.Flex(1)).MinW(ui.Px(0))
										return
									}
									s := slices[idx]
									ui.Key(c, s.key, func() {
										ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).H(ui.Fill).Align(ui.AlignStart, ui.AlignCenter).Gap(4).Body(func() {
											ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(2).Bg(s.color).Shrink(0)
											ui.Text(c, s.label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true).Shrink(0)
											ui.Text(c, fmtBytes(s.bytes), StyleMonoSmall()).Fg(ColTextStrong).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
										})
									})
								})
							}
						})
					})
				}
			})

			ui.Row(c).W(ui.Fill).H(ui.Px(8)).
				Radius(3).
				Bg(ColWell).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Clip(ui.ClipRounded).
				Access(ui.Access{
					Role:   input.RoleGroup,
					Label:  "Atlas Memory Distribution",
					TestID: "atlas-memory-bar",
				}).
				Body(func() {
					hasAny := false
					for _, s := range slices {
						if s.bytes == 0 {
							continue
						}
						hasAny = true
						ui.Key(c, s.key, func() {
							ui.Box(c).
								W(ui.Flex(float32(s.bytes))).
								H(ui.Fill).
								Bg(s.color)
						})
					}
					if !hasAny {
						ui.Key(c, "empty", func() {
							ui.Box(c).W(ui.Fill).H(ui.Fill).Bg(ColTrackBg)
						})
					}
				})
		})
		HairlineH(c)

		SectionHeader(c, "ATLAS TIERS", func() {
			ui.Text(c, fmt.Sprintf("%d tiers · %d pages", len(atlas.Kinds), totalPages), StyleMonoSmall()).
				Fg(ColTextDim).NoWrap(true).Shrink(0)
		})
		HairlineH(c)

		if len(atlas.Kinds) == 0 {
			ui.Row(c).W(ui.Fill).H(ui.Hug).
				Pad(ui.PadXY(8, 10)).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					ui.Text(c, "Zero allocation / Idle — no GPU atlas pages allocated.", StyleMonoSmall()).
						Fg(ColTextDim).Shrink(1).MinW(ui.Px(0))
				})
			return
		}

		for i, k := range atlas.Kinds {
			ui.Key(c, i, func() {
				renderAtlasTierRow(c, k)
				if i+1 < len(atlas.Kinds) {
					HairlineH(c)
				}
			})
		}
	})
}

func renderAtlasTierRow(c *ui.Ctx, k AtlasKindStats) {
	tierCol := atlasTierColor(k.Kind)
	fillRatio := float32(0)
	if k.TotalArea > 0 && k.UsedArea > 0 {
		fillRatio = min(float32(k.UsedArea)/float32(k.TotalArea), 1)
	}
	fillPct := fillRatio * 100
	slug := strings.ToLower(strings.TrimSpace(k.Kind))
	slug = strings.ReplaceAll(slug, " ", "-")
	slug = strings.ReplaceAll(slug, "/", "-")

	ui.Col(c).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		HoverBg(ColHover).
		LookTransition().
		Pad(ui.PadXY(8, 6)).
		Gap(4).
		Body(func() {
			// Fixed single-line tier header (truncates details safely down to 300px without wrap reflow).
			ui.Row(c).W(ui.Fill).H(ui.Px(20)).Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.Row(c).H(ui.Fill).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
						Chip(c, atlasTierDisplayName(k.Kind), tierCol, tierCol.WithAlpha(0.16)).Shrink(0)
						metaTxt := fmt.Sprintf("%d/%d act · %d pin", k.ActivePages, k.Pages, k.PinnedPages)
						metaCol := ColTextMuted
						if k.Pages == 0 {
							metaTxt = "Idle (0 pages)"
							metaCol = ColTextDim
						}
						ui.Text(c, metaTxt, StyleMonoSmall()).Fg(metaCol).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
					})

					ui.Row(c).H(ui.Fill).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(func() {
						if k.TotalArea > 0 {
							ui.Key(c, "area", func() {
								ui.RichText(c,
									ui.TextSpan{Text: fmt.Sprintf("%d/%d ", k.UsedArea, k.TotalArea), Color: ColTextMuted},
									ui.TextSpan{Text: fmt.Sprintf("%.1f%%", fillPct), Color: tierCol},
								).TextStyle(StyleMonoSmall()).NoWrap(true)
							})
						} else {
							ui.Key(c, "pct", func() {
								ui.Text(c, fmt.Sprintf("%.1f%%", fillPct), StyleMonoSmall()).Fg(tierCol).NoWrap(true)
							})
						}
						if k.BackingBytes > 0 {
							ui.Key(c, "bytes", func() {
								ui.Text(c, fmtBytes(uint64(k.BackingBytes)), StyleMonoSmall()).Fg(ColText).NoWrap(true)
							})
						}
					})
				})

			// Crisp 6px occupancy progress track.
			ui.Row(c).W(ui.Fill).H(ui.Px(6)).
				Radius(3).
				Bg(ColTrackBg).
				Clip(ui.ClipRounded).
				Body(func() {
					if fillRatio > 0 {
						ui.Key(c, "fill", func() {
							ui.Box(c).W(ui.Pct(max(fillRatio, 0.005))).H(ui.Fill).Bg(tierCol)
						})
					}
				})

			// Compact page residency grid canvas.
			gridH := float32(22)
			if k.Pages == 0 {
				gridH = 14
			}
			ui.Box(c).
				W(ui.Fill).
				H(ui.Px(gridH)).
				Bg(ColWell).
				Radius(3).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Access(ui.Access{
					Role:   input.RoleGroup,
					Label:  fmt.Sprintf("%s Atlas Page Grid", k.Kind),
					TestID: fmt.Sprintf("atlas-grid-%s", slug),
				}).
				Draw(func(p *paint.Painter, bounds geom.RectF) {
					drawAtlasOccupancyGrid(p, bounds, k, tierCol, fillRatio)
				})
		})
}

func drawAtlasOccupancyGrid(p *paint.Painter, bounds geom.RectF, k AtlasKindStats, tierCol ui.Color, fillRatio float32) {
	if p == nil || bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	w := float32(bounds.W)
	h := float32(bounds.H)
	pad := float32(3)
	innerW := max(w-pad*2, 8)
	innerH := max(h-pad*2, 6)

	pages := k.Pages
	if pages <= 0 {
		// Idle baseline track when zero pages are allocated.
		p.RoundedRect(geom.RectF{X: float64(pad), Y: float64(pad), W: float64(innerW), H: float64(innerH)}, [4]float32{2, 2, 2, 2}, ColTrackBg.Paint())
		return
	}

	cols := max(min(pages, max(int(innerW/18), 1)), 1)
	rows := (pages + cols - 1) / cols
	gap := float32(2)
	cellW := max((innerW-gap*float32(cols-1))/float32(cols), 4)
	cellH := max((innerH-gap*float32(rows-1))/float32(rows), 4)

	for idx := range pages {
		r := idx / cols
		col := idx % cols
		x := pad + float32(col)*(cellW+gap)
		y := pad + float32(r)*(cellH+gap)
		if y+cellH > pad+innerH+0.5 {
			break
		}
		rect := geom.RectF{X: float64(x), Y: float64(y), W: float64(cellW), H: float64(cellH)}
		isPinned := idx < k.PinnedPages
		isActive := idx < k.ActivePages || isPinned

		p.RoundedRect(rect, [4]float32{2, 2, 2, 2}, ColTrackBg.Paint())
		if isActive {
			fillW := min(max(cellW*max(fillRatio, 0.15), 2), cellW)
			fillRect := geom.RectF{X: float64(x), Y: float64(y), W: float64(fillW), H: float64(cellH)}
			alpha := float32(0.6)
			if isPinned {
				alpha = 0.88
			}
			p.RoundedRect(fillRect, [4]float32{2, 2, 2, 2}, tierCol.WithAlpha(alpha).Paint())
			if isPinned {
				p.StrokeRect(rect, 1, ColAmber.Paint())
			} else {
				p.StrokeRect(rect, 1, tierCol.WithAlpha(0.45).Paint())
			}
		} else {
			p.StrokeRect(rect, 1, ColHairline.Paint())
		}
	}
}

func normalizeAtlasTierKey(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "mask", "glyph alpha", "alpha", "glyph_alpha":
		return "mask"
	case "color", "glyph color", "glyph_color":
		return "color"
	case "shape":
		return "shape"
	case "image", "images":
		return "image"
	case "shadow", "shadow/blur", "blur":
		return "shadow"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func atlasTierDisplayName(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "mask":
		return "GLYPH ALPHA"
	case "color":
		return "GLYPH COLOR"
	default:
		return strings.ToUpper(strings.TrimSpace(kind))
	}
}

func atlasTierColor(kind string) ui.Color {
	switch normalizeAtlasTierKey(kind) {
	case "mask":
		return ColIce
	case "shape":
		return ColViolet
	case "color":
		return ColEmerald
	case "image":
		return ColOrange
	case "shadow":
		return ColBlue
	default:
		return ColBlue
	}
}

func fmtBytes(b uint64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
