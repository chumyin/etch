package devtools

import (
	"fmt"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/ui"
)

func init() {
	renderAtlasSubViewFn = renderAtlasSubView
}

func renderAtlasSubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.UseScrollState(c)
	tel := snap.xray.Telemetry
	if tel.ItemCount == 0 && snap.l1.Telemetry != nil {
		tel = *snap.l1.Telemetry
	}
	itemBytes := uint64(tel.ItemCount) * 80
	paramBytes := uint64(tel.ParamCount) * 64
	xfBytes := uint64(tel.TransformCount) * 112
	clipBytes := uint64(tel.ClipCount) * 48
	poolTotal := itemBytes + paramBytes + xfBytes + clipBytes

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
				DevMetricCell(c, "POOL FOOTPRINT", fmt.Sprintf("%.1f KB", float64(poolTotal)/1024), ColIce)
				DevMetricCell(c, "SCRATCH RT", fmt.Sprintf("%d KB", tel.ScratchRTBytes/1024), ColViolet)
				DevMetricCell(c, "ATLAS BYTES", fmt.Sprintf("%d KB", snap.atlas.TotalBytes/1024), ColAmber)
				DevMetricCell(c, "BUF AGE HITS", fmt.Sprintf("%d", tel.BufferAgeHits), ColEmerald)
			})

			DevCard(c, "LAVENDER UMA POOLS & MEMORY RESIDENCY", icon.Database, true, nil, func() {
				DevKVRow(c, "GPUScene Items", fmt.Sprintf("%d × 80 B = %.1f KB", tel.ItemCount, float64(itemBytes)/1024), ColTextStrong)
				DevKVRow(c, "GPUScene Params", fmt.Sprintf("%d × 64 B = %.1f KB", tel.ParamCount, float64(paramBytes)/1024), ColText)
				DevKVRow(c, "Transforms (3D/2D)", fmt.Sprintf("%d × 112 B = %.1f KB", tel.TransformCount, float64(xfBytes)/1024), ColViolet)
				DevKVRow(c, "Clip Nodes", fmt.Sprintf("%d × 48 B = %.1f KB", tel.ClipCount, float64(clipBytes)/1024), ColAmber)
				DevKVRow(c, "GlyphRuns (Slug/Mask)", fmt.Sprintf("%d runs", tel.GlyphRunCount), ColEmerald)
			})

			DevCard(c, "PAGED ATLAS & EXTERNAL TEXTURES", icon.Grid, true, nil, func() {
				if len(snap.atlas.Kinds) == 0 {
					DevKVRow(c, "Mode", "On-demand paged atlases + Slug curve buffers (0 static tile bloat)", ColEmerald)
					return
				}
				for i, k := range snap.atlas.Kinds {
					ak := k
					ui.Key(c, i, func() {
						DevKVRow(c, ak.Kind, fmt.Sprintf("%d pages (%d pinned) · %.1f KB", ak.Pages, ak.PinnedPages, float64(ak.BackingBytes)/1024), ColIce)
					})
				}
			})
		})
	}).Fill()
	_ = st
}
