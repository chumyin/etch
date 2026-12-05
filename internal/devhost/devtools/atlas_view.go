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
		// Summary KPI strip wrapping smoothly at narrow widths.
		ui.Wrap(c.KeyStr("summary")).W(ui.Fill).H(ui.Hug).
			Bg(ColChrome).
			Pad(ui.PadXY(8, 6)).
			Gap(10).
			Align(ui.AlignStart, ui.AlignCenter).
			Body(func() {
				if spotlight {
					DevBadge(c.KeyStr("linked"), "LINKED", ColIce, ColIceFill, ColIce.WithAlpha(0.6))
				}
				renderAtlasMetric(c.KeyStr("backing"), "Total GPU Backing", fmtBytes(reportedTotal), ColText)
					renderAtlasMetric(c.KeyStr("pages"), "Atlas Pages", fmt.Sprintf("%d (%d act/%d pin)", totalPages, totalActive, totalPinned), ColIce)
					renderAtlasMetric(c.KeyStr("images"), "Cached Images", fmt.Sprintf("%d (%s)", atlas.ImageCount, fmtBytes(atlas.ImageBytes)), ColOrange)
				})
			HairlineH(c)

			// Memory breakdown bar & legend.
			ui.Col(c.KeyStr("mem")).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(8, 6)).Gap(5).Body(func() {
				ui.Wrap(c.KeyStr("legend")).W(ui.Fill).H(ui.Hug).Gap(8).Body(func() {
					for _, s := range slices {
						s := s
						ui.Row(c.KeyStr(s.key)).H(ui.Hug).Align(ui.AlignStart, ui.AlignCenter).Gap(4).Body(func() {
							ui.Box(c).Size(ui.Px(7), ui.Px(7)).Radius(2).Bg(s.color)
							ui.RichText(c,
								ui.TextSpan{Text: s.label + " ", Color: ColTextMuted},
								ui.TextSpan{Text: fmtBytes(s.bytes), Color: ColText},
							).TextStyle(StyleMonoSmall()).NoWrap(true)
						})
					}
				})

				ui.Row(c.KeyStr("mem-bar")).W(ui.Fill).H(ui.Px(8)).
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
			HairlineH(c)

			SectionHeader(c.KeyStr("tiers-hdr"), "ATLAS TIERS", func() {
				ui.Text(c, fmt.Sprintf("%d tiers · %d pages", len(atlas.Kinds), totalPages), StyleMonoSmall()).
					Fg(ColTextDim).NoWrap(true).Shrink(0)
			})
			HairlineH(c)

			if len(atlas.Kinds) == 0 {
				ui.Row(c.KeyStr("empty-tiers")).W(ui.Fill).H(ui.Hug).
					Pad(ui.PadXY(8, 10)).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						ui.Text(c, "Zero allocation / Idle — no GPU atlas pages allocated.", StyleMonoSmall()).
							Fg(ColTextDim).Shrink(1).MinW(ui.Px(0))
					})
				return
			}

			for i, k := range atlas.Kinds {
				renderAtlasTierRow(c.KeyInt(i), k)
				if i+1 < len(atlas.Kinds) {
					HairlineH(c.KeyStr("sep-" + k.Kind))
				}
			}
		})
}

func renderAtlasMetric(c *ui.Ctx, label, val string, valCol ui.Color) {
	ui.RichText(c,
		ui.TextSpan{Text: label + " ", Color: ColTextMuted},
		ui.TextSpan{Text: val, Color: valCol},
	).TextStyle(StyleMonoSmall()).NoWrap(true)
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
		Pad(ui.PadXY(8, 6)).
		Gap(4).
		Body(func() {
			// Header row wraps gracefully on 320px viewports.
			ui.Wrap(c.KeyStr("hdr")).W(ui.Fill).H(ui.Hug).Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.Row(c.KeyStr("left")).H(ui.Hug).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
						Chip(c, atlasTierDisplayName(k.Kind), tierCol, tierCol.WithAlpha(0.16))
						if k.Pages == 0 {
							ui.Text(c, "Zero allocation / Idle", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
						} else {
							ui.Text(c, fmt.Sprintf("%d/%d act · %d pin", k.ActivePages, k.Pages, k.PinnedPages), StyleMonoSmall()).
								Fg(ColTextMuted).NoWrap(true)
						}
					})

					ui.Row(c.KeyStr("right")).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
						if k.TotalArea > 0 {
							ui.RichText(c,
								ui.TextSpan{Text: fmt.Sprintf("%d/%d ", k.UsedArea, k.TotalArea), Color: ColTextMuted},
								ui.TextSpan{Text: fmt.Sprintf("%.1f%%", fillPct), Color: tierCol},
							).TextStyle(StyleMonoSmall()).NoWrap(true)
						} else {
							ui.Text(c, fmt.Sprintf("%.1f%%", fillPct), StyleMonoSmall()).Fg(tierCol).NoWrap(true)
						}
						if k.BackingBytes > 0 {
							ui.Text(c, fmtBytes(uint64(k.BackingBytes)), StyleMonoSmall()).Fg(ColText).NoWrap(true)
						}
					})
				})

			// Crisp 6px occupancy progress track.
			ui.Row(c.KeyStr("track")).W(ui.Fill).H(ui.Px(6)).
				Radius(3).
				Bg(ColTrackBg).
				Clip(ui.ClipRounded).
				Body(func() {
					if fillRatio > 0 {
						ui.Box(c.KeyStr("fill")).W(ui.Pct(max(fillRatio, 0.005))).H(ui.Fill).Bg(tierCol)
					}
				})

			// Compact page residency grid canvas.
			gridH := float32(22)
			if k.Pages == 0 {
				gridH = 14
			}
			ui.Box(c.KeyStr("grid")).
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
