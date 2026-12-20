package devtools

import (
	"fmt"
	"strings"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/kit/control"
	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

type memSlice struct {
	key   string
	label string
	bytes uint64
	color ui.Color
}

func renderAtlasSubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.Use[ui.ScrollState](c)
	atlas := snap.atlas
	tel := snap.xray.Telemetry
	if tel.ItemCount == 0 && snap.l1.Telemetry != nil {
		tel = *snap.l1.Telemetry
	}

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

	itemBytes := uint64(tel.ItemCount) * 80
	paramBytes := uint64(tel.ParamCount) * 64
	xfBytes := uint64(tel.TransformCount) * 112
	clipBytes := uint64(tel.ClipCount) * 48
	poolTotal := itemBytes + paramBytes + xfBytes + clipBytes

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
		{key: "pools", label: "UMA Pools", bytes: poolTotal, color: ColAmber},
	}
	if otherBytes > 0 {
		slices = append(slices, memSlice{key: "other", label: "Shadow/Other", bytes: otherBytes, color: ColBlue})
	}

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		panel := ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColPlate).
			Access(ui.Access{Role: input.RoleGroup, Label: "GPU Atlas Panel", TestID: "perf-atlas-panel"})
		if spotlight {
			panel = panel.Border(ui.StrokeSides(2, 0, 0, 0, ColIce))
		}
		panel.Body(func() {
			// Fixed equal-width 3-col KPI grid (zero live reflow across widths).
			ui.Row(c).W(ui.Fill).H(ui.Hug).Bg(ColChrome).PadXY(10, 8).Gap(6).Body(func() {
				DevMetricCell(c, "ATLAS BACKING", fmtBytes(reportedTotal), ColTextStrong)
				DevMetricCell(c, "ATLAS PAGES", fmt.Sprintf("%d (%d/%d)", totalPages, totalActive, totalPinned), ColIce)
				DevMetricCell(c, "UMA POOLS", fmtBytes(poolTotal), ColAmber)
			})
			HairlineH(c)

			// 2-col Memory Distribution legend + proportional stacked bar.
			ui.Col(c).W(ui.Fill).H(ui.Hug).PadXY(10, 8).Gap(6).Body(func() {
				for i := 0; i < len(slices); i += 2 {
					rowIdx := i / 2
					ui.Key(c, rowIdx, func() {
						ui.Row(c).W(ui.Fill).H(ui.Px(16)).Gap(8).Body(func() {
							for j := range 2 {
								idx := i + j
								ui.Key(c, j, func() {
									if idx >= len(slices) {
										ui.Spacer(c).W(ui.Flex(1))
										return
									}
									s := slices[idx]
									ui.Row(c).W(ui.Flex(1)).H(ui.Fill).Cross(ui.AlignCenter).Gap(4).Body(func() {
										ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(2).Bg(s.color)
										ui.Text(c, s.label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
										ui.Text(c, fmtBytes(s.bytes), StyleMonoSmall()).Fg(ColTextStrong).Truncate(ui.TruncateEnd)
									})
								})
							}
						})
					})
				}

				ui.Row(c).
					W(ui.Fill).
					H(ui.Px(8)).
					Radius(3).
					Bg(ColWell).
					Border(ui.Stroke(1, ColHairline)).
					Clip(ui.ClipRounded).
					Access(ui.Access{Role: input.RoleGroup, Label: "Atlas Memory Distribution", TestID: "atlas-memory-bar"}).
					Body(func() {
						hasAny := false
						for _, s := range slices {
							if s.bytes == 0 {
								continue
							}
							hasAny = true
							ui.Key(c, s.key, func() {
								ui.Box(c).W(ui.Flex(float32(s.bytes))).H(ui.Fill).Bg(s.color)
							})
						}
						if !hasAny {
							ui.Box(c).Fill().Bg(ColTrackBg)
						}
					})
			})
			HairlineH(c)

			SectionHeader(c, "ATLAS TIERS", func() {
				ui.Text(c, fmt.Sprintf("%d tiers · %d pages", len(atlas.Kinds), totalPages), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
			})
			HairlineH(c)

			if len(atlas.Kinds) == 0 {
				ui.Box(c).W(ui.Fill).PadXY(10, 10).Body(func() {
					ui.Text(c, "On-demand paged atlases + Slug curve buffers (0 idle tile bloat).", StyleMonoSmall()).Fg(ColTextDim)
				})
			} else {
				for i, k := range atlas.Kinds {
					kind := k
					ui.Key(c, i, func() {
						renderAtlasTierRow(c, kind)
						if i+1 < len(atlas.Kinds) {
							HairlineH(c)
						}
					})
				}
			}

			HairlineH(c)
			ui.Box(c).W(ui.Fill).H(ui.Hug).PadAll(10).Body(func() {
				DevCard(c, "GPU UMA POOLS & SCENE RESIDENCY", icon.Database, true, nil, func() {
					DevKVRow(c, "GPUScene Items", fmt.Sprintf("%d × 80 B = %s", tel.ItemCount, fmtBytes(itemBytes)), ColTextStrong)
					DevKVRow(c, "GPUScene Params", fmt.Sprintf("%d × 64 B = %s", tel.ParamCount, fmtBytes(paramBytes)), ColText)
					DevKVRow(c, "Transforms (3D/2D)", fmt.Sprintf("%d × 112 B = %s", tel.TransformCount, fmtBytes(xfBytes)), ColViolet)
					DevKVRow(c, "Clip Nodes", fmt.Sprintf("%d × 48 B = %s", tel.ClipCount, fmtBytes(clipBytes)), ColAmber)
					DevKVRow(c, "Scratch RenderTargets", fmtBytes(tel.ScratchRTBytes), ColEmerald)
					DevKVRow(c, "GlyphRuns · BufAgeHits", fmt.Sprintf("%d runs · %d hits", tel.GlyphRunCount, tel.BufferAgeHits), ColIce)
				})
			})
		})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "Atlas Memory Scroll",
		TestID:        "perf-atlas-scroll",
		RenderVBar:    devScrollVBar,
	}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
}

func renderAtlasTierRow(c *ui.Ctx, k AtlasKindStats) {
	tierCol := atlasTierColor(k.Kind)
	fillRatio := float32(0)
	if k.TotalArea > 0 && k.UsedArea > 0 {
		fillRatio = min(float32(k.UsedArea)/float32(k.TotalArea), 1)
	}
	fillPct := fillRatio * 100
	slug := strings.ToLower(strings.TrimSpace(k.Kind))
	slug = strings.ReplaceAll(strings.ReplaceAll(slug, " ", "-"), "/", "-")

	ui.Col(c).
		W(ui.Fill).
		H(ui.Hug).
		Bg(ColPlate).
		Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()}).
		PadXY(10, 6).
		Gap(4).
		Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Px(20)).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				ui.Row(c).H(ui.Fill).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
					Chip(c, atlasTierDisplayName(k.Kind), tierCol, tierCol.WithAlpha(0.16))
					metaTxt := fmt.Sprintf("%d/%d act · %d pin", k.ActivePages, k.Pages, k.PinnedPages)
					metaCol := ColTextMuted
					if k.Pages == 0 {
						metaTxt = "Idle (0 pages)"
						metaCol = ColTextDim
					}
					ui.Text(c, metaTxt, StyleMonoSmall()).Fg(metaCol).Truncate(ui.TruncateEnd)
				})

				ui.Row(c).H(ui.Fill).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
					if k.TotalArea > 0 {
						ui.RichText(c,
							ui.TextSpan{Text: fmt.Sprintf("%d/%d ", k.UsedArea, k.TotalArea), Color: ColTextMuted},
							ui.TextSpan{Text: fmt.Sprintf("%.1f%%", fillPct), Color: tierCol},
						).TextStyle(StyleMonoSmall()).NoWrap()
					} else {
						ui.Text(c, fmt.Sprintf("%.1f%%", fillPct), StyleMonoSmall()).Fg(tierCol).NoWrap()
					}
					if k.BackingBytes > 0 {
						ui.Text(c, fmtBytes(uint64(k.BackingBytes)), StyleMonoSmall()).Fg(ColText).NoWrap()
					}
				})
			})

			control.Progress(c, float64(fillRatio), control.ProgressOpts{
				Min:   0,
				Max:   1,
				Label: k.Kind + " occupancy",
			}).W(ui.Fill).H(ui.Px(6)).Radius(3).Bg(ColTrackBg).Clip(ui.ClipRounded).Body(func() {
				if fillRatio > 0 {
					ui.Box(c).W(ui.Pct(max(fillRatio, 0.01))).H(ui.Fill).Bg(tierCol)
				}
			})

			gridH := float32(22)
			if k.Pages == 0 {
				gridH = 14
			}
			ui.Box(c).
				W(ui.Fill).
				H(ui.Px(gridH)).
				Bg(ColWell).
				Radius(3).
				Border(ui.Stroke(1, ColHairline)).
				Access(ui.Access{Role: input.RoleGroup, Label: fmt.Sprintf("%s Atlas Page Grid", k.Kind), TestID: fmt.Sprintf("atlas-grid-%s", slug)}).
				Draw(func(cv *ui.Canvas, bounds geom.RectF) {
					drawAtlasOccupancyCanvas(cv, bounds, k, tierCol, fillRatio)
				})
		})
}

func drawAtlasOccupancyCanvas(cv *ui.Canvas, bounds geom.RectF, k AtlasKindStats, tierCol ui.Color, fillRatio float32) {
	if cv == nil || bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	w := bounds.W
	h := bounds.H
	pad := 3.0
	innerW := max(w-pad*2, 8)
	innerH := max(h-pad*2, 6)

	if k.Pages <= 0 {
		cv.FillRoundedRect(geom.RectF{X: bounds.X + pad, Y: bounds.Y + pad, W: innerW, H: innerH}, [4]float32{2, 2, 2, 2}, ColTrackBg)
		return
	}

	cols := max(min(k.Pages, max(int(innerW/18), 1)), 1)
	rows := (k.Pages + cols - 1) / cols
	gap := 2.0
	cellW := max((innerW-gap*float64(cols-1))/float64(cols), 4)
	cellH := max((innerH-gap*float64(rows-1))/float64(rows), 4)

	for idx := range k.Pages {
		r := idx / cols
		col := idx % cols
		x := bounds.X + pad + float64(col)*(cellW+gap)
		y := bounds.Y + pad + float64(r)*(cellH+gap)
		if y+cellH > bounds.Y+pad+innerH+0.5 {
			break
		}
		rect := geom.RectF{X: x, Y: y, W: cellW, H: cellH}
		isPinned := idx < k.PinnedPages
		isActive := idx < k.ActivePages || isPinned

		cv.FillRoundedRect(rect, [4]float32{2, 2, 2, 2}, ColTrackBg)
		if isActive {
			fillW := min(max(cellW*float64(max(fillRatio, 0.15)), 2), cellW)
			fillRect := geom.RectF{X: x, Y: y, W: fillW, H: cellH}
			alpha := float32(0.60)
			if isPinned {
				alpha = 0.88
			}
			cv.FillRoundedRect(fillRect, [4]float32{2, 2, 2, 2}, tierCol.WithAlpha(alpha))
			if isPinned {
				cv.Border(rect, [4]float32{2, 2, 2, 2}, 1, ColAmber)
			} else {
				cv.Border(rect, [4]float32{2, 2, 2, 2}, 1, tierCol.WithAlpha(0.45))
			}
		} else {
			cv.Border(rect, [4]float32{2, 2, 2, 2}, 1, ColHairline)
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
