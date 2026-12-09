package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func renderJankSubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.UseScrollState(c)
	frames := snap.janks.Frames
	selSeq := st.SelectedJankSeq.Get(c)

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			DevCard(c, fmt.Sprintf("JANK TRIAGE (THRESHOLD %.2f MS · %d FRAMES)", max(snap.janks.ThresholdMS, 16.6), len(frames)), icon.Flame, true, func() {
				if len(frames) > 0 {
					Chip(c, fmt.Sprintf("%d jank", len(frames)), ColCoral, ColCoralFill)
				} else {
					Chip(c, "0 misses", ColEmerald, ColEmeraldFill)
				}
			}, func() {
				if len(frames) == 0 {
					ui.Text(c, "No frames exceeded the frame budget threshold.", StyleBody()).Fg(ColEmerald)
					return
				}

				for i, jf := range frames {
					f := jf
					isSel := selSeq == f.Seq
					bg := ColWell
					if isSel {
						bg = ColCoralFill
					}
					ui.Key(c, f.Seq+uint64(i)*1000, func() {
						ui.Col(c).
							W(ui.Fill).
							H(ui.Hug).
							PadXY(8, 6).
							Gap(4).
							Radius(5).
							Bg(bg).
							Border(ui.Stroke(1, ColHairline)).
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								st.SelectedJankSeq.Set(f.Seq)
							}).
							Body(func() {
								ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
									ui.Row(c).Gap(6).Cross(ui.AlignCenter).Body(func() {
										Chip(c, fmt.Sprintf("Seq #%d", f.Seq), ColCoral, ColChrome)
										ui.Text(c, fmt.Sprintf("%.2f ms", float64(f.TotalNS)/1e6), StyleMetricValue()).Fg(ColCoral).NoWrap()
										if f.Cause != "" {
											ui.Text(c, f.Cause, StyleLabel()).Fg(ColTextStrong).Ellipsis()
										}
									})
									if f.CaptureID != 0 {
										DevButton(c, fmt.Sprintf("Scrub #%d", f.CaptureID), BtnSecondary, DevButtonOpts{
											Compact:   true,
											AriaLabel: "Inspect capture in scrubber",
										}, func() {
											st.JumpTo(TabPerf, "scrubber", fmt.Sprintf("Cap #%d", f.CaptureID), "Jank")
										})
									}
								})

								ui.Text(c, fmt.Sprintf("build=%.2fms · layout=%.2fms · compile=%.2fms · render=%.2fms · items=%d · wake=%s",
									float64(f.BuildNS)/1e6, float64(f.LayoutNS)/1e6, float64(f.CompileNS)/1e6, float64(f.RenderNS)/1e6,
									f.PrimCount, nonEmptyOr(f.WakeReason, "none")), StyleMonoSmall()).Fg(ColTextMuted)

								if f.Host != nil {
									ui.Text(c, fmt.Sprintf("Host A: queue=%.2fms decode=%.2fms render=%.2fms present=%.2fms draws=%d",
										float64(f.Host.HostQueueWaitNS)/1e6, float64(f.Host.HostDecodeNS)/1e6,
										float64(f.Host.HostRenderAppNS)/1e6, float64(f.Host.HostPresentNS)/1e6, f.Host.HostDraws), StyleMonoSmall()).Fg(ColAmber)
								}
								if len(f.DirtyScopes) > 0 {
									ui.Text(c, "Scopes: "+strings.Join(f.DirtyScopes, ", "), StyleMonoSmall()).Fg(ColViolet)
								}
							})
					})
				}
			})
		})
	}).Fill()
}
