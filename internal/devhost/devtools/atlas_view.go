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

// renderAtlasPanel renders Process A GPU atlas & image cache residency telemetry.
func renderAtlasPanel(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}

	st.mu.RLock()
	atlas := st.Atlas
	st.mu.RUnlock()

	var maskBytes, shapeBytes, colorBytes, otherBytes uint64
	var totalPages, totalActive, totalPinned int
	for _, k := range atlas.Kinds {
		if k.BackingBytes > 0 {
			switch strings.ToLower(strings.TrimSpace(k.Kind)) {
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
		{key: "mask", label: "Mask", bytes: maskBytes, color: ColIce},
		{key: "shape", label: "Shape", bytes: shapeBytes, color: ColViolet},
		{key: "color", label: "Color", bytes: colorBytes, color: ColEmerald},
		{key: "images", label: "Images", bytes: atlas.ImageBytes, color: ColOrange},
	}
	if otherBytes > 0 {
		slices = append(slices, memSlice{key: "other", label: "Other", bytes: otherBytes, color: ColBlue})
	}

	ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(10).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "GPU Atlas Panel",
			TestID: "perf-atlas-panel",
		}).
		Body(func() {
			// Card 1: Memory breakdown bar across Mask / Shape / Color / Images.
			ui.Col(c.KeyStr("mem-card")).W(ui.Fill).H(ui.Hug).
				Bg(ColPlate).
				Radius(6).
				Border(ui.Border{Width: 1, Color: ColBorder}).
				Clip(ui.ClipRect).
				Body(func() {
					SectionHeader(c, "GPU ATLAS & IMAGE MEMORY", func() {
						Chip(c, "Total "+fmtBytes(reportedTotal), ColText, ColActive)
					})
					HairlineH(c)
					ui.Col(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadAll(10)).Gap(8).Body(func() {
						ui.Wrap(c).W(ui.Fill).Gap(8).Body(func() {
							for _, s := range slices {
								s := s
								ui.Row(c.KeyStr(s.key)).H(ui.Hug).Align(ui.AlignStart, ui.AlignCenter).Gap(5).Body(func() {
									ui.Box(c).Size(ui.Px(8), ui.Px(8)).Radius(2).Bg(s.color)
									ui.Text(c, fmt.Sprintf("%s: %s", s.label, fmtBytes(s.bytes)), StyleMonoSmall()).
										Fg(ColTextMuted).NoWrap(true)
								})
							}
						})

						ui.Row(c.KeyStr("mem-bar")).W(ui.Fill).H(ui.Px(14)).
							Radius(4).
							Bg(ColWell).
							Border(ui.Border{Width: 1, Color: ColHairline}).
							Clip(ui.ClipRect).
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
									ui.Box(c.KeyStr(s.key)).
										W(ui.Flex(float32(s.bytes))).
										H(ui.Fill).
										Bg(s.color)
								}
								if !hasAny {
									ui.Box(c.KeyStr("empty")).W(ui.Fill).H(ui.Fill).Bg(ColTrackBg)
								}
							})
					})
				})

			// Card 2: Per-tier proportional Atlas Page Occupancy Grids.
			ui.Col(c.KeyStr("occ-card")).W(ui.Fill).H(ui.Hug).
				Bg(ColPlate).
				Radius(6).
				Border(ui.Border{Width: 1, Color: ColBorder}).
				Clip(ui.ClipRect).
				Body(func() {
					SectionHeader(c, "ATLAS PAGE OCCUPANCY GRID", func() {
						ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
							Chip(c, fmt.Sprintf("%d pages", totalPages), ColTextMuted, ColWell)
							Chip(c, fmt.Sprintf("%d active", totalActive), ColEmerald, ColEmeraldFill)
							Chip(c, fmt.Sprintf("%d pinned", totalPinned), ColAmber, ColAmberFill)
						})
					})
					HairlineH(c)
					ui.Col(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadAll(10)).Gap(8).Body(func() {
						if len(atlas.Kinds) == 0 {
							ui.Text(c, "No GPU atlas tier telemetry available yet.", StyleMuted()).Fg(ColTextDim)
						} else {
							for i, k := range atlas.Kinds {
								renderAtlasTierRow(c.KeyInt(i), k)
							}
						}
					})
				})

			// Card 3: Image Cache summary.
			ui.Col(c.KeyStr("img-card")).W(ui.Fill).H(ui.Hug).
				Bg(ColPlate).
				Radius(6).
				Border(ui.Border{Width: 1, Color: ColBorder}).
				Clip(ui.ClipRect).
				Body(func() {
					SectionHeader(c, "IMAGE CACHE RESIDENCY", func() {
						Chip(c, fmt.Sprintf("%d images", atlas.ImageCount), ColOrange, ColAmberFill)
					})
					HairlineH(c)
					ui.Row(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadAll(10)).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						ui.Text(c, fmt.Sprintf("Decoded GPU image textures: %d", atlas.ImageCount), StyleLabel()).
							Fg(ColText).NoWrap(true)
						ui.Text(c, "Resident: "+fmtBytes(atlas.ImageBytes), StyleMono()).
							Fg(ColOrange).NoWrap(true)
					})
				})
		})
}

func renderAtlasTierRow(c *ui.Ctx, k AtlasKindStats) {
	tierCol := atlasTierColor(k.Kind)
	fillRatio := float32(0)
	if k.TotalArea > 0 && k.UsedArea > 0 {
		fillRatio = min(float32(k.UsedArea)/float32(k.TotalArea), 1)
	}
	fillPct := fillRatio * 100

	ui.Col(c).W(ui.Fill).H(ui.Hug).
		Bg(ColChrome).
		Radius(5).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Pad(ui.PadAll(8)).
		Gap(6).
		Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					Chip(c, strings.ToUpper(k.Kind), tierCol, tierCol.WithAlpha(0.16))
					ui.Text(c, fmt.Sprintf("%d/%d active · %d pinned", k.ActivePages, k.Pages, k.PinnedPages), StyleMonoSmall()).
						Fg(ColTextMuted).NoWrap(true)
				})
				ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
					Chip(c, fmt.Sprintf("%.1f%% fill", fillPct), tierCol, ColWell)
					if k.BackingBytes > 0 {
						Chip(c, fmtBytes(uint64(k.BackingBytes)), ColText, ColWell)
					}
				})
			})

			ui.Box(c.KeyStr("grid")).
				W(ui.Fill).
				H(ui.Px(58)).
				Bg(ColWell).
				Radius(4).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Access(ui.Access{
					Role:   input.RoleGroup,
					Label:  fmt.Sprintf("%s Atlas Page Grid", k.Kind),
					TestID: fmt.Sprintf("atlas-grid-%s", strings.ToLower(strings.TrimSpace(k.Kind))),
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
	pad := float32(6)
	barH := float32(5)
	gridH := max(h-pad*2-barH-6, 12)
	innerW := max(w-pad*2, 8)

	pages := k.Pages
	if pages > 0 {
		cols := max(min(pages, max(int(innerW/22), 1)), 1)
		rows := (pages + cols - 1) / cols
		gap := float32(3)
		cellW := max((innerW-gap*float32(cols-1))/float32(cols), 4)
		cellH := max((gridH-gap*float32(rows-1))/float32(rows), 4)
		cellH = min(cellH, 24)

		for idx := range pages {
			r := idx / cols
			col := idx % cols
			x := pad + float32(col)*(cellW+gap)
			y := pad + float32(r)*(cellH+gap)
			if y+cellH > pad+gridH {
				break
			}
			rect := geom.RectF{X: float64(x), Y: float64(y), W: float64(cellW), H: float64(cellH)}
			isPinned := idx < k.PinnedPages
			isActive := idx < k.ActivePages || isPinned

			if isActive {
				p.RoundedRect(rect, [4]float32{2, 2, 2, 2}, ColTrackBg.Paint())
				fillW := max(cellW*max(fillRatio, 0.15), 2)
				if fillW > cellW {
					fillW = cellW
				}
				fillRect := geom.RectF{X: float64(x), Y: float64(y), W: float64(fillW), H: float64(cellH)}
				alpha := float32(0.55)
				if isPinned {
					alpha = 0.85
				}
				p.RoundedRect(fillRect, [4]float32{2, 2, 2, 2}, tierCol.WithAlpha(alpha).Paint())
				if isPinned {
					p.StrokeRect(rect, 1.25, ColAmber.Paint())
					dot := geom.RectF{X: float64(x + cellW - 5), Y: float64(y + 2), W: 3, H: 3}
					p.FillRect(dot, ColAmber.Paint())
				} else {
					p.StrokeRect(rect, 1, tierCol.WithAlpha(0.45).Paint())
				}
			} else {
				p.RoundedRect(rect, [4]float32{2, 2, 2, 2}, ColTrackBg.Paint())
				p.StrokeRect(rect, 1, ColHairline.Paint())
			}
		}
	}

	// Bottom proportional occupancy fill bar.
	barY := h - pad - barH
	trackRect := geom.RectF{X: float64(pad), Y: float64(barY), W: float64(innerW), H: float64(barH)}
	p.RoundedRect(trackRect, [4]float32{2, 2, 2, 2}, ColTrackBg.Paint())
	if fillRatio > 0 {
		fw := max(innerW*fillRatio, 2)
		fillRect := geom.RectF{X: float64(pad), Y: float64(barY), W: float64(fw), H: float64(barH)}
		p.RoundedRect(fillRect, [4]float32{2, 2, 2, 2}, tierCol.Paint())
	}
}

func atlasTierColor(kind string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "mask":
		return ColIce
	case "shape":
		return ColViolet
	case "color":
		return ColEmerald
	case "images", "image":
		return ColOrange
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
